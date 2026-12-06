package tui

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"

	"nabe/internal/cleanup"
	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/encoder"
	"nabe/internal/filesystem"
	"nabe/internal/i18n"
	"nabe/internal/recording"
	"nabe/internal/scanner"
	"nabe/internal/store"
	"nabe/internal/theme"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	treePanel = iota
	detailPanel
	queuePanel
)

type job struct {
	path, status, log             string
	duration, fps, speed, seconds float64
}

type encodingReview struct {
	requests []encoder.Request
	config   config.Settings
}

type fileDetail struct {
	file       recording.File
	info       encoder.Media
	cancel     context.CancelFunc
	generation uint64
}

func (d *fileDetail) reset() {
	if d.cancel != nil {
		d.cancel()
	}
	*d = fileDetail{generation: d.generation + 1}
}

type model struct {
	config                              config.Settings
	configPath, language, version       string
	skin                                theme.Styles
	scanner                             *scanner.Index
	db                                  *store.Store
	dependencyManager                   *deps.Manager
	dependencies                        deps.Report
	checkingDependencies, verifyOutputs bool
	cancelDependencies                  context.CancelFunc

	width, height, focus, filter            int
	tree                                    *node
	index                                   map[string]*node
	records, cached                         map[string]recording.Recording
	rows                                    []row
	cursor, top                             int
	expanded, searchCollapsed               map[string]bool
	cleanup                                 bool
	selected, redoSelected, cleanupSelected map[string]bool
	query                                   string
	queryBeforeSearch                       string
	search                                  textinput.Model
	searching                               bool
	details                                 [detailSlotCount]fileDetail
	detailScroll                            int

	scan          <-chan scanMsg
	cancelScan    context.CancelFunc
	scanRoots     store.Roots
	scanCount     int
	scanErr       error
	rescanPending bool
	status        string
	statusArgs    []any

	settings       *settingsDialog
	picker         *directoryPicker
	setup          *setupModel
	refreshMedia   bool
	confirm        *encodingReview
	action         *deleteReview
	deleting       bool
	cleanupResults []cleanup.Result

	jobs                               map[string]*job
	jobOrder, batch                    []string
	jobCursor, jobTop                  int
	active, batchLog                   string
	updates                            <-chan taskUpdate
	cancelBatch                        context.CancelFunc
	exiting, canceling, stopping, help bool
	log                                logMsg
	logPath                            string
	logScroll                          int
	historyPath                        string
	history                            historyMsg
	confirmScroll                      int
}

func newModel() *model {
	search := textinput.New()
	search.Prompt = "/ "
	search.Placeholder = i18n.Text("en", "search.placeholder")
	search.CharLimit = 180
	return &model{
		language: "en", version: "dev", width: 100, height: 28, skin: theme.Default().Styles(),
		expanded: make(map[string]bool), searchCollapsed: make(map[string]bool),
		selected: make(map[string]bool), redoSelected: make(map[string]bool), cleanupSelected: make(map[string]bool),
		jobs: make(map[string]*job), search: search,
	}
}

func (m *model) Init() tea.Cmd {
	if m.setup != nil {
		return nil
	}
	return m.initMain()
}

func (m *model) initMain() tea.Cmd {
	if m.config.Source == "" {
		m.openSettings()
		return m.openPicker(false)
	}
	return tea.Batch(m.startScan(false), m.checkDependencies())
}

func (m *model) roots() store.Roots {
	return store.Roots{Source: m.config.Source, Output: m.config.Output}
}

func (m *model) startScan(rebuild bool) tea.Cmd {
	if m.scan != nil || m.scanner == nil || m.config.Source == "" {
		return nil
	}
	m.scanRoots, m.scanCount, m.scanErr = m.roots(), 0, nil
	m.rescanPending = false
	// Until refreshed, the previous tree is a display snapshot.
	m.cached = make(map[string]recording.Recording, len(m.records))
	for path, r := range m.records {
		r.Source.Info, r.Danmaku.Info, r.Output.Info = nil, nil, nil
		m.cached[path] = r
	}
	m.records = make(map[string]recording.Recording, len(m.cached))
	for path, r := range m.cached {
		m.records[path] = r
	}
	m.rebuildTree()
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan scanMsg)
	m.scan, m.cancelScan = results, cancel
	go scanDirectory(ctx, m.scanner, m.config, rebuild, results)
	return tea.Batch(waitScan(results), m.syncDetail())
}

func (m *model) onScan(msg scanMsg) tea.Cmd {
	sameRoots := m.scanRoots == m.roots()
	if !msg.done && (!sameRoots || m.rescanPending) {
		return waitScan(m.scan)
	}
	if msg.done {
		m.cancelScan()
		m.scan, m.cancelScan = nil, nil
		if !sameRoots || m.rescanPending {
			return m.startScan(false)
		}
	}
	m.scanCount = msg.count
	switch {
	case msg.err != nil:
		m.scanErr = msg.err
		if len(m.cached) != 0 {
			m.records = m.cached
		}
		for path, r := range m.records {
			r.Source.Info, r.Danmaku.Info, r.Output.Info = nil, nil, nil
			m.records[path] = r
		}
		m.notify("status.scan_failed", msg.err)
	case msg.cached:
		for _, r := range msg.records {
			m.cached[r.Path], m.records[r.Path] = r, r
		}
		m.restoreJobs(msg.history)
	case msg.done:
		m.records = make(map[string]recording.Recording, len(msg.records))
	}
	if !msg.cached && msg.err == nil {
		for _, r := range msg.records {
			m.records[r.Path] = r
			for _, companion := range []string{r.Danmaku.Path, r.Output.Path} {
				if r.Source.Present() && companion != "" {
					if previous := m.records[companion]; previous.OutputOnly() && previous.Output.Info == nil ||
						previous.DanmakuOnly() && r.Danmaku.State != recording.DanmakuConflict && previous.Danmaku.Info == nil {
						delete(m.records, companion)
					}
				}
			}
		}
	}
	if msg.cacheErr != nil {
		m.notify("status.cache_failed", msg.cacheErr)
	}
	m.rebuildTree()
	if msg.done {
		if msg.err == nil {
			m.pruneSelections()
		}
		m.cached = nil
		if m.verifyOutputs {
			m.verifyOutputs = false
			if msg.err == nil {
				return m.startScan(false)
			}
		}
		return m.syncDetail()
	}
	return tea.Batch(waitScan(m.scan), m.syncDetail())
}

func (m *model) current() *node {
	if len(m.rows) == 0 {
		return nil
	}
	return m.rows[m.cursor].node
}

func (m *model) rebuildTree() {
	anchor := m.current()
	m.tree, m.index = makeTree(m.config, m.records)
	if _, exists := m.expanded[m.tree.key]; !exists {
		m.expanded[m.tree.key] = true
	}
	m.project(anchor)
}

func (m *model) project(anchor *node) {
	m.rows = treeRows(m.tree, m.expanded, m.searchCollapsed, m.cleanup, m.filter, m.query)
	m.cursor = min(m.cursor, max(0, len(m.rows)-1))
	for n := anchor; n != nil; n = n.parent {
		for i, row := range m.rows {
			if row.node.key == n.key {
				m.cursor = i
				return
			}
		}
	}
}

func (m *model) syncDetail() tea.Cmd {
	n := m.current()
	var source, output recording.File
	if m.scanner != nil && n != nil && n.record != nil && (m.wide() || m.focus == detailPanel) {
		source, output = n.record.Source, n.record.Output.File
	}
	return tea.Batch(m.syncFileDetail(sourceDetail, source), m.syncFileDetail(outputDetail, output))
}

func (m *model) syncFileDetail(slot detailSlot, file recording.File) tea.Cmd {
	detail := &m.details[slot]
	if detail.file.Path == file.Path && detail.file.Stamp == file.Stamp && filesystem.SameVersion(detail.file.Info, file.Info) {
		return nil
	}
	detail.reset()
	detail.file = file
	if !file.Present() {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	detail.cancel = cancel
	return readDetail(ctx, m.scanner, m.config, file, slot, detail.generation)
}

func (m *model) resetDetails() {
	for slot := range m.details {
		m.details[slot].reset()
	}
}

func (m *model) pruneSelections() {
	for path := range m.selected {
		n := m.index[path]
		if n == nil || !m.canEncode(n.record, m.redoSelected[path]) {
			delete(m.selected, path)
			delete(m.redoSelected, path)
		}
	}
	files := make(map[string]bool, len(m.cleanupSelected))
	for _, n := range m.index {
		for _, file := range n.children {
			if m.cleanupSelected[file.path] && m.canSelectFile(file) {
				files[file.path] = true
			}
		}
	}
	m.cleanupSelected = files
}

func (m *model) modeSelection() map[string]bool {
	if m.cleanup {
		return m.cleanupSelected
	}
	return m.selected
}

func (m *model) treeOpen(n *node) bool {
	if m.query != "" {
		return !m.searchCollapsed[n.key]
	}
	return m.expanded[n.key]
}

func (m *model) setTreeOpen(n *node, open bool) {
	if m.query != "" {
		m.searchCollapsed[n.key] = !open
	} else {
		m.expanded[n.key] = open
	}
}

func (m *model) treeKey(key string) {
	n := m.current()
	if n == nil {
		return
	}
	branch := n.record == nil || m.cleanup && n.file == nil
	switch key {
	case "h", "left":
		if branch && m.treeOpen(n) {
			m.setTreeOpen(n, false)
			m.project(n)
		} else if n.parent != nil {
			m.project(n.parent)
		}
	case "l", "right":
		if branch {
			m.setTreeOpen(n, true)
			m.project(n)
		}
	case " ":
		selection := m.modeSelection()
		var paths []string
		all := true
		m.choices(n, func(path string) {
			paths = append(paths, path)
			all = all && selection[path]
		})
		for _, path := range paths {
			if all {
				delete(selection, path)
				if !m.cleanup {
					delete(m.redoSelected, path)
				}
			} else {
				selection[path] = true
			}
		}
	case "e":
		if !m.cleanup && n.record != nil && m.canEncode(n.record, true) {
			if m.redoSelected[n.path] {
				delete(m.redoSelected, n.path)
				delete(m.selected, n.path)
			} else {
				m.redoSelected[n.path], m.selected[n.path] = true, true
			}
		}
	default:
		m.cursor = moveCursor(key, m.cursor, len(m.rows), m.treePage())
	}
}

func (m *model) selectFiltered() {
	terms := searchTerms(m.query)
	for path, n := range m.index {
		if !matches(n.record, m.filter, terms) {
			continue
		}
		if m.cleanup {
			for _, file := range n.children {
				if m.canSelectFile(file) {
					m.cleanupSelected[file.path] = true
				}
			}
		} else if m.canEncode(n.record, false) {
			m.selected[path] = true
		}
	}
}

func (m *model) reviewEncoding() {
	if len(m.selected) == 0 {
		m.notify("status.no_selection")
		return
	}
	if m.fileBusy() {
		m.notify("status.wait")
		return
	}
	if m.checkingDependencies {
		m.notify("status.checking_dependencies")
		return
	}
	paths := make([]string, 0, len(m.selected))
	for path := range m.selected {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	requests := make([]encoder.Request, 0, len(paths))
	for _, path := range paths {
		n := m.index[path]
		if n == nil || !m.canEncode(n.record, m.redoSelected[path]) {
			m.notify("status.unchecked_selection")
			return
		}
		r := n.record
		if name := m.encodeBlocker(r); name != "" {
			m.notify("status.dependencies_encode", name)
			return
		}
		request := encoder.Request{Path: path, SourceInfo: r.Source.Info, DanmakuInfo: r.Danmaku.Info, Mounts: r.Mounts}
		if m.redoSelected[path] {
			request.Output = r.Output.File
		}
		requests = append(requests, request)
	}
	m.confirm, m.confirmScroll = &encodingReview{requests: requests, config: m.config}, 0
}

func (m *model) launch() tea.Cmd {
	review := m.confirm
	m.confirm = nil
	if m.fileBusy() || m.scanErr != nil {
		m.notify("status.wait")
		return nil
	}
	m.batch = make([]string, 0, len(review.requests))
	m.batchLog = ""
	queued := make(map[string]bool, len(review.requests))
	for _, request := range review.requests {
		path := request.Path
		m.batch = append(m.batch, path)
		queued[path] = true
		m.jobs[path] = &job{path: path, status: "queued"}
	}
	m.jobOrder = slices.DeleteFunc(m.jobOrder, func(path string) bool { return queued[path] })
	m.jobOrder = append(m.jobOrder, m.batch...)
	m.sortJobs("")
	updates := make(chan taskUpdate, 16)
	ctx, cancel := context.WithCancel(context.Background())
	m.updates, m.cancelBatch = updates, cancel
	db := m.db
	go func() {
		defer close(updates)
		result := encoder.RunBatch(ctx, review.config, db, review.requests, func(event encoder.Event) {
			updates <- taskUpdate{Event: event}
		})
		updates <- taskUpdate{result: &result}
	}()
	return waitTask(updates)
}

func (m *model) applyTask(msg taskUpdate) tea.Cmd {
	var anchor string
	if m.focus == queuePanel && len(m.jobOrder) != 0 {
		anchor = m.jobOrder[m.jobCursor]
	}
	if msg.result != nil {
		m.cancelBatch()
		for _, path := range m.batch {
			task := m.jobs[path]
			if task.status == "queued" || task.status == "running" {
				task.status = "failed"
				if errors.Is(msg.result.Err, context.Canceled) {
					task.status = "interrupted"
				}
				if task.log == "" {
					task.log = m.batchLog
				}
			}
		}
		m.sortJobs(anchor)
		m.active, m.updates = "", nil
		if m.stopping {
			m.cancelBackground()
			return tea.Quit
		}
		switch {
		case msg.result.HistoryErr != nil:
			m.notify("status.history_failed", msg.result.HistoryErr)
		case msg.result.Err == nil:
			m.notify("status.batch_done")
		case errors.Is(msg.result.Err, context.Canceled):
			m.notify("status.batch_canceled")
		case errors.Is(msg.result.Err, encoder.ErrTaskFailures):
			m.notify("status.batch_failed")
		default:
			m.notify("status.batch_error", msg.result.Err)
		}
		return m.refreshAfterOperation()
	}
	j := m.jobs[msg.Path]
	switch msg.Kind {
	case encoder.BatchLog:
		m.batchLog = msg.Log
	case encoder.TaskStarted:
		m.active = msg.Path
		j.status, j.log = "running", msg.Log
		m.sortJobs(anchor)
	case encoder.TaskDuration:
		j.duration = msg.Duration
	case encoder.TaskProgress:
		j.fps, j.speed, j.seconds = msg.FPS, msg.Speed, msg.Seconds
	case encoder.TaskFinished:
		j.status = msg.Status
		m.sortJobs(anchor)
		if j.status == "done" || j.status == "skipped" {
			delete(m.selected, j.path)
			delete(m.redoSelected, j.path)
		}
		m.active = ""
	}
	return waitTask(m.updates)
}

func (m *model) refreshAfterOperation() tea.Cmd {
	if m.scan != nil {
		m.rescanPending = true
		m.cancelScan()
		return nil
	}
	return m.startScan(false)
}

func (m *model) cancelBackground() {
	if m.cancelDependencies != nil {
		m.cancelDependencies()
	}
	if m.cancelScan != nil {
		m.cancelScan()
	}
	m.resetDetails()
}

func (m *model) fileBusy() bool { return m.updates != nil || m.deleting }

func (m *model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	defer m.updateScroll()
	switch msg := message.(type) {
	case deps.Progress:
		m.setup.progress = msg
		return m, waitSetup(m.setup.events)
	case dependenciesChecked:
		return m, m.onDependenciesChecked(msg)
	case setupDone:
		return m, m.onSetupDone(msg)
	case tea.WindowSizeMsg:
		if msg.Width > 0 && msg.Height > 0 {
			m.width, m.height = msg.Width, msg.Height
			m.search.Width = max(1, m.width-8)
			if m.picker != nil {
				m.picker.input.Width = max(1, m.width-8)
			}
			if m.setup != nil {
				m.setup.input.Width = max(1, min(m.width, 112)-12)
			}
		}
		return m, m.syncDetail()
	case foldersMsg:
		if m.picker != nil && msg.path == m.picker.path {
			m.picker.dirs, m.picker.err, m.picker.loading = msg.dirs, msg.err, false
		}
	case settingsSaved:
		return m, m.onSettingsSaved(msg)
	case targetsMsg:
		if m.action == msg.action {
			m.action.loading, m.action.targets, m.action.err = false, msg.targets, msg.err
		}
	case deletedMsg:
		return m, m.onDeleted(msg)
	case scanMsg:
		return m, m.onScan(msg)
	case detailMsg:
		detail := &m.details[msg.slot]
		if msg.generation == detail.generation {
			if detail.cancel != nil {
				detail.cancel()
				detail.cancel = nil
			}
			if msg.err == nil {
				detail.info = msg.info
			}
		}
	case historyMsg:
		if msg.path == m.historyPath {
			m.history = msg
		}
	case taskUpdate:
		return m, m.applyTask(msg)
	case logMsg:
		if msg.path == m.logPath {
			m.log = msg
			m.logScroll = max(0, len(msg.lines)-m.modalPage()+1)
		}
	case tea.KeyMsg:
		anchor := m.current()
		cmd := m.handleKey(msg)
		if m.current() != anchor {
			m.detailScroll = 0
		}
		return m, tea.Batch(cmd, m.syncDetail())
	default:
		var cmd tea.Cmd
		switch {
		case m.setup != nil && m.setup.page == setupEdit:
			m.setup.input, cmd = m.setup.input.Update(message)
		case m.picker != nil && m.picker.editing:
			m.picker.input, cmd = m.picker.input.Update(message)
		case m.searching:
			m.search, cmd = m.search.Update(message)
		}
		return m, cmd
	}
	return m, nil
}

func (m *model) handleKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	switch {
	case m.setup != nil:
		return m.setupKey(msg)
	case m.stopping:
		return nil
	case m.exiting || m.canceling:
		quit := m.exiting
		m.exiting, m.canceling = false, false
		if (key == "enter" || key == "y") && m.updates != nil {
			m.stopping = quit
			m.cancelBatch()
		}
		return nil
	case m.picker != nil:
		return m.pickerKey(msg)
	case m.settings != nil:
		return m.settingsKey(msg)
	case m.searching:
		switch key {
		case "esc":
			m.search.SetValue(m.queryBeforeSearch)
			fallthrough
		case "enter":
			m.search.Blur()
			m.searching = false
			m.updateQuery()
			return nil
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		m.updateQuery()
		return cmd
	case key == "q" || key == "ctrl+c":
		if m.deleting {
			return nil
		}
		if m.updates != nil {
			m.exiting = true
			return nil
		}
		m.cancelBackground()
		return tea.Quit
	case m.action != nil:
		return m.deleteKey(key)
	case m.confirm != nil:
		switch key {
		case "esc":
			m.confirm = nil
		case "enter", "y":
			return m.launch()
		default:
			m.confirmScroll = moveCursor(key, m.confirmScroll, len(m.encodingLines(m.width-4)), m.modalPage())
		}
		return nil
	case m.cleanupResults != nil || m.help || m.logPath != "" || m.historyPath != "":
		if key == "r" && m.logPath != "" {
			return readLog(m.logPath)
		}
		if key == "esc" || key == "?" || (key == "enter" && m.cleanupResults != nil) {
			m.cleanupResults, m.help, m.logPath, m.historyPath = nil, false, "", ""
			return nil
		}
		m.logScroll = moveCursor(key, m.logScroll, m.overlayLineCount(), m.modalPage())
		return nil
	}
	return m.mainKey(key)
}

func (m *model) mainKey(key string) tea.Cmd {
	switch key {
	case "1", "2":
		m.cleanup = key == "2"
		m.focus = treePanel
		m.project(m.current())
	case "tab":
		m.focus = (m.focus + 1) % 3
	case "shift+tab":
		m.focus = (m.focus + 2) % 3
	case "/":
		m.focus, m.searching = treePanel, true
		m.queryBeforeSearch = m.query
		return m.search.Focus()
	case "esc":
		m.search.SetValue("")
		m.updateQuery()
	case "f":
		m.filter = (m.filter + 1) % 3
		m.focus = treePanel
		m.project(m.current())
	case "a":
		m.selectFiltered()
	case "u":
		clear(m.modeSelection())
		if !m.cleanup {
			clear(m.redoSelected)
		}
	case "enter":
		if m.cleanup {
			return m.openCleanup()
		}
		m.reviewEncoding()
	case "r":
		if m.scan != nil || m.deleting {
			m.notify("status.wait")
			return nil
		}
		m.notify("")
		return m.startScan(true)
	case "d", "s":
		m.openSettings()
		if key == "d" {
			m.settings.directories = true
		}
	case "?":
		m.help, m.logScroll = true, 0
	case "x":
		if m.updates != nil {
			m.canceling = true
		}
	case "H":
		return m.showHistory()
	default:
		switch m.focus {
		case treePanel:
			m.treeKey(key)
		case detailPanel:
			m.detailScroll = moveCursor(key, m.detailScroll, len(m.detailLines(m.detailWidth())), m.treePage())
		case queuePanel:
			return m.queueKey(key)
		}
	}
	return nil
}

func (m *model) updateQuery() {
	if query := m.search.Value(); query != m.query {
		clear(m.searchCollapsed)
		m.query = query
		m.project(m.current())
	}
}

func moveCursor(key string, cursor, count, page int) int {
	switch key {
	case "j", "down":
		cursor++
	case "k", "up":
		cursor--
	case "pgdown":
		cursor += page
	case "pgup":
		cursor -= page
	case "g", "home":
		cursor = 0
	case "G", "end":
		cursor = count - 1
	}
	return max(0, min(cursor, count-1))
}

func (m *model) updateScroll() {
	m.top = windowTop(m.top, m.cursor, m.treePage())
	m.jobTop = windowTop(m.jobTop, m.jobCursor, m.queuePage())
	if m.picker != nil {
		m.picker.top = windowTop(m.picker.top, m.picker.cursor, m.pickerPage())
	}
	if m.settings != nil {
		m.settings.top = windowTop(m.settings.top, m.settings.cursor, m.settingsPage())
	}
}

func (m *model) queueKey(key string) tea.Cmd {
	if len(m.jobOrder) == 0 {
		return nil
	}
	task := m.jobs[m.jobOrder[m.jobCursor]]
	if (key == "l" || key == "right") && task.log != "" {
		m.logPath, m.log, m.logScroll = task.log, logMsg{}, 0
		return readLog(task.log)
	}
	m.jobCursor = moveCursor(key, m.jobCursor, len(m.jobOrder), m.queuePage())
	return nil
}

func (m *model) encodeBlocker(r *recording.Recording) string {
	if m.dependencyManager == nil {
		return ""
	}
	for _, name := range []string{deps.FFmpeg, deps.FFprobe} {
		if !m.dependencies[name].Ready {
			return name
		}
	}
	if m.config.Danmaku && r.Danmaku.State == recording.DanmakuPresent && !m.dependencies[deps.Danmaku].Ready {
		return deps.Danmaku
	}
	return ""
}

func (m *model) text(key string, args ...any) string { return i18n.Text(m.language, key, args...) }

func (m *model) notify(key string, args ...any) { m.status, m.statusArgs = key, args }

func (m *model) setLanguage(language string) {
	m.language = language
	m.search.Placeholder = m.text("search.placeholder")
}

func searchTerms(query string) []string { return strings.Fields(strings.ToLower(query)) }
