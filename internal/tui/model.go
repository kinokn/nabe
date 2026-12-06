package tui

import (
	"context"
	"path/filepath"
	"sort"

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

	"github.com/charmbracelet/bubbles/spinner"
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
	restored, redo                bool
	codec                         deps.VideoCodec
	duration, fps, speed, seconds float64
	output                        string
	outputSize                    int64
}

type model struct {
	directory                       string
	codec                           deps.VideoCodec
	cleanup                         bool
	cleanupSelected                 map[string]bool
	cleanupResults                  []cleanup.Result
	rootOverride, language, version string
	config                          config.Settings
	skin                            theme.Styles
	action                          *fileAction
	deleting                        bool
	width, height, focus, filter    int
	tree                            *node
	index                           map[string]*node
	rows                            []row
	cursor, top                     int
	expanded, selected              map[string]bool
	query                           string
	search                          textinput.Model
	searching                       bool
	detail                          detailMsg
	cancelDetail                    context.CancelFunc
	detailGeneration                uint64
	scanner                         *scanner.Index
	db                              *store.Store
	dependencyManager               *deps.Manager
	dependencies                    deps.Report
	setup                           *setupModel
	refreshMedia                    bool

	spinner       spinner.Model
	scanTarget    string
	scan          <-chan scanMsg
	rescanPending bool
	scanCount     int
	scanReady     bool
	scanRebuild   bool
	scanInvalid   bool
	cancelScan    context.CancelFunc
	status        string
	statusArgs    []any

	browsePath                           string
	startup, enteringRoot, resolvingRoot bool
	rootInput                            textinput.Model
	dirs                                 []string
	browseCursor, browseTop              int

	jobs                    map[string]*job
	jobOrder, batch         []string
	jobCursor, jobTop       int
	active, batchLog        string
	updates                 <-chan taskUpdate
	cancelBatch             context.CancelFunc
	confirm                 []encoder.Request
	exiting, stopping, help bool
	log                     logMsg
	logPath                 string
	logScroll               int
	historyPath             string
	history                 historyMsg
}

func newModel() *model {
	search := textinput.New()
	search.Prompt = "/ "
	search.Placeholder = i18n.Text("en", "search.placeholder")
	search.CharLimit = 180
	return &model{language: "en", version: "dev", codec: deps.AV1,
		width: 100, height: 28, skin: theme.Default().Styles(), expanded: make(map[string]bool),
		selected: make(map[string]bool), cleanupSelected: make(map[string]bool),
		jobs: make(map[string]*job), search: search, spinner: spinner.New()}
}

type mediaCheckMsg struct {
	path string
	err  error
}

func (m *model) Init() tea.Cmd {
	if m.setup != nil {
		return nil
	}
	return m.initMain()
}

func (m *model) initMain() tea.Cmd {
	c, path := m.config, m.browsePath
	first := readFolders(path)
	if m.rootOverride != "" {
		path = m.rootOverride
		first = m.resolveRoot(path, true)
	}
	return tea.Batch(first, func() tea.Msg {
		return mediaCheckMsg{path: path, err: scanner.CheckMedia(c, path)}
	})
}

func (m *model) startScan(path string) tea.Cmd {
	return m.scanPath(path, false)
}

func (m *model) scanPath(path string, rebuild bool) tea.Cmd {
	if m.scan != nil || m.scanner == nil || path == "" {
		return nil
	}
	m.scanReady, m.scanRebuild, m.scanInvalid = false, rebuild, false
	if m.detail.path != "" {
		m.detailGeneration++
		if m.cancelDetail != nil {
			m.cancelDetail()
		}
		m.detail = detailMsg{}
	}
	m.scanTarget, m.browsePath, m.startup = path, "", false
	m.scanCount = 0
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelScan = cancel
	results := make(chan scanMsg)
	m.scan = results
	go scanDirectory(ctx, m.scanner, m.config, path, rebuild, results)
	return tea.Batch(waitScan(results), m.spinner.Tick)
}

func (m *model) openBrowser(path string) tea.Cmd {
	m.browsePath, m.dirs, m.browseCursor, m.browseTop = path, nil, 0, 0
	return readFolders(path)
}

func (m *model) current() *node {
	if len(m.rows) == 0 {
		return nil
	}
	return m.rows[m.cursor].node
}

func (m *model) project(anchor string) {
	expanded := m.expanded
	if m.query != "" {
		expanded = make(map[string]bool)
		for path, n := range m.index {
			if n.file == nil {
				expanded[path] = true
			}
		}
	}
	m.rows = treeRows(m.tree, expanded, m.filter, m.query)
	m.cursor = min(m.cursor, max(0, len(m.rows)-1))
	for path := anchor; path != "" && path != "."; path = filepath.Dir(path) {
		found := false
		for i, row := range m.rows {
			if row.node.path == path {
				m.cursor = i
				found = true
				break
			}
		}
		if found || filepath.Dir(path) == path {
			break
		}
	}
}

func (m *model) anchor() string {
	if n := m.current(); n != nil {
		return n.path
	}
	return ""
}

func (m *model) syncDetail() tea.Cmd {
	n := m.current()
	path := ""
	var stamp filesystem.Stamp
	if m.scanner != nil && n != nil && n.file != nil && n.file.Source.Present() && (m.wide() || m.focus == detailPanel) {
		path, stamp = n.path, n.file.Source.Stamp
	}
	if m.detail.path == path && m.detail.fingerprint == stamp && m.detail.online == m.scanReady {
		return nil
	}
	if m.cancelDetail != nil {
		m.cancelDetail()
	}
	m.detailGeneration++
	m.detail = detailMsg{path: path, fingerprint: stamp, online: m.scanReady, generation: m.detailGeneration}
	if path == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelDetail = cancel
	return readDetail(ctx, m.scanner, m.config, n.file.Source, m.scanReady, m.detailGeneration)
}

func (m *model) applyTree(msg scanMsg) {
	anchor := m.anchor()
	if m.directory != m.scanTarget {
		m.expanded[m.scanTarget] = true
		m.cursor, m.top = 0, 0
	}
	m.directory = m.scanTarget
	m.tree, m.index = msg.tree, msg.index
	for path := range m.selected {
		n := m.index[path]
		if n == nil || n.file == nil || !n.file.Selectable() {
			delete(m.selected, path)
		}
	}
	for path := range m.cleanupSelected {
		if n := m.index[path]; n == nil || n.file == nil {
			delete(m.cleanupSelected, path)
		}
	}
	m.project(anchor)
}

func (m *model) finishScan(msg scanMsg) tea.Cmd {
	m.cancelScan()
	m.scan = nil
	// A scan that overlapped a publication may have an older view of the output.
	if m.rescanPending || m.scanInvalid {
		m.rescanPending = false
		return m.refreshAfterBatch()
	}
	if msg.err != nil {
		if m.tree != nil && len(m.tree.children) > 0 {
			m.notify("status.scan_cached", msg.err)
		} else {
			m.notify("status.scan_failed", msg.err)
		}
		m.rescanPending = false
		return m.syncDetail()
	}
	m.applyTree(msg)
	m.scanReady = true
	if msg.cacheErr != nil {
		m.notify("status.cache_failed", msg.cacheErr)
	} else if m.scanRebuild {
		m.notify("status.cache_rebuilt")
	} else if m.status == "status.scan_cached" || m.status == "status.scan_failed" || m.status == "status.cache_failed" {
		m.notify("")
	}
	return m.syncDetail()
}

func (m *model) refreshAfterBatch() tea.Cmd {
	browsePath := m.browsePath
	cmd := m.startScan(m.directory)
	m.browsePath = browsePath
	return cmd
}

func (m *model) batchSelection() []string {
	paths := make([]string, 0, len(m.selected))
	for path := range m.selected {
		if task := m.jobs[path]; task == nil || (task.status != "queued" && task.status != "running") {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	return m.availablePaths(paths)
}

func (m *model) encodeRequests(paths []string) []encoder.Request {
	requests := make([]encoder.Request, 0, len(paths))
	for _, path := range paths {
		requests = append(requests, encodingRequest(m.index[path].file, false, m.codec))
	}
	return requests
}

func encodingRequest(r *recording.Recording, redo bool, codec deps.VideoCodec) encoder.Request {
	request := encoder.Request{Path: r.Path, SourceInfo: r.Source.Info, DanmakuInfo: r.Danmaku.Info, Codec: codec}
	if redo {
		request.Output = r.Output.File
	}
	return request
}

func (m *model) launch(requests []encoder.Request) tea.Cmd {
	m.confirm = nil
	if len(requests) == 0 || !m.canEncode(requests) {
		return nil
	}
	m.batch = make([]string, 0, len(requests))
	m.batchLog = ""
	for _, request := range requests {
		path := request.Path
		m.batch = append(m.batch, path)
		if m.jobs[path] == nil {
			m.jobOrder = append(m.jobOrder, path)
		}
		m.jobs[path] = &job{path: path, status: "queued", codec: request.Codec, redo: request.Output.Present()}
	}
	m.focus = queuePanel
	for index, path := range m.jobOrder {
		if path == requests[0].Path {
			m.jobCursor = index
			break
		}
	}
	updates := make(chan taskUpdate, 16)
	ctx, cancel := context.WithCancel(context.Background())
	m.updates, m.cancelBatch = updates, cancel
	c, db := m.config, m.db
	go func() {
		defer close(updates)
		result := encoder.RunBatch(ctx, c, db, requests, func(event encoder.Event) {
			updates <- taskUpdate{Event: event}
		})
		updates <- taskUpdate{result: &result}
	}()
	return waitTask(updates)
}

func (m *model) applyTask(msg taskUpdate) tea.Cmd {
	j := m.jobs[msg.Path]
	if msg.result != nil {
		m.cancelBatch()
		for _, path := range m.batch {
			task := m.jobs[path]
			if task.status == "queued" || task.status == "running" {
				task.status = "failed"
				if task.log == "" {
					task.log = m.batchLog
				}
			}
		}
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
		case msg.result.Err == encoder.ErrTaskFailures:
			m.notify("status.batch_failed")
		default:
			m.notify("status.batch_error", msg.result.Err)
		}
		if m.scan != nil {
			m.rescanPending = true
			return nil
		}
		m.rescanPending = false
		return m.refreshAfterBatch()
	}
	switch msg.Kind {
	case encoder.BatchLog:
		m.batchLog = msg.Log
	case encoder.TaskStarted:
		m.active = msg.Path
		if task := m.jobs[msg.Path]; task != nil {
			task.status, task.log = "running", msg.Log
		}
	case encoder.TaskDuration:
		if j != nil {
			j.duration = msg.Duration
		}
	case encoder.TaskProgress:
		if j != nil {
			j.fps, j.speed, j.seconds = msg.FPS, msg.Speed, msg.Seconds
		}
	case encoder.TaskFinished:
		if j != nil {
			j.status, j.output, j.outputSize = msg.Status, msg.Output, msg.OutputSize
			if msg.Output != "" {
				if m.scan != nil {
					m.scanInvalid = true
				}
				if canonical, err := m.config.OutputPath(j.path); err == nil && msg.Output == canonical {
					m.index[j.path].publish(msg.Output, msg.OutputSize)
				}
				m.project(m.anchor())
			}
			if j.status == "done" || j.status == "skipped" {
				delete(m.selected, j.path)
			}
		}
		m.active = ""
	}
	return tea.Batch(waitTask(m.updates), m.syncDetail())
}

func (m *model) cancelBackground() {
	if m.cancelScan != nil {
		m.cancelScan()
	}
	if m.cancelDetail != nil {
		m.cancelDetail()
	}
}

func (m *model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	defer m.updateScroll()
	switch msg := message.(type) {
	case deps.Progress:
		m.setup.progress = msg
		return m, waitSetup(m.setup.events)
	case setupDone:
		return m, m.onSetupDone(msg)
	case tea.WindowSizeMsg:
		if msg.Width > 0 && msg.Height > 0 {
			m.width, m.height = msg.Width, msg.Height
			m.rootInput.Width = max(1, m.width-7)
			if m.setup != nil {
				m.setup.input.Width = max(1, min(m.width, 112)-12)
			}
		}
		if m.setup != nil {
			return m, nil
		}
		return m, m.syncDetail()
	case rootMsg:
		m.resolvingRoot = false
		if msg.err != nil {
			m.notify("status.directory_failed", msg.err)
			if msg.direct {
				m.startup = true
				return m, m.openBrowser(m.config.Source)
			}
			return m, nil
		}
		m.enteringRoot = false
		if msg.direct {
			return m, m.startScan(msg.path)
		}
		return m, m.openBrowser(msg.path)
	case targetsMsg:
		if m.action == msg.action {
			m.action.loading, m.action.targets = false, msg.targets
			if msg.err != nil {
				m.notify("status.file_error", msg.err)
			}
		}
	case deletedMsg:
		m.deleting = false
		count := 0
		for _, result := range msg.results {
			if result.Removed {
				count++
			}
		}
		m.cleanupResults, m.logScroll = msg.results, 0
		clear(m.cleanupSelected)
		if msg.err != nil {
			m.notify("status.delete_error", count, msg.err)
		} else {
			m.notify("status.deleted", count)
		}
		return m, m.refreshAfterBatch()
	case spinner.TickMsg:
		if m.scan != nil {
			var cmd tea.Cmd
			m.spinner, cmd = m.spinner.Update(msg)
			return m, cmd
		}
	case mediaCheckMsg:
		if msg.err != nil && (msg.path == m.browsePath || msg.path == m.scanTarget || m.resolvingRoot) &&
			m.status != "status.scan_cached" && m.status != "status.scan_failed" {
			m.notify("status.directory_failed", msg.err)
		}
	case foldersMsg:
		if msg.path == m.browsePath {
			m.dirs = msg.dirs
			if msg.err != nil {
				m.notify("status.directory_failed", msg.err)
			}
		}
	case scanMsg:
		if msg.done {
			return m, m.finishScan(msg)
		}
		m.scanCount = msg.count
		if msg.tree != nil {
			m.restoreJobs(msg.history)
			if m.directory != m.scanTarget || m.tree == nil {
				m.applyTree(msg)
			}
			if msg.cacheErr != nil {
				m.notify("status.cache_failed", msg.cacheErr)
			}
		}
		return m, tea.Batch(waitScan(m.scan), m.syncDetail())
	case detailMsg:
		if msg.generation == m.detailGeneration && msg.err != context.Canceled {
			m.detail = msg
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
			m.logScroll = max(0, len(msg.lines)-m.modalPage())
		}
	case tea.KeyMsg:
		if m.setup != nil {
			return m, m.setupKey(msg)
		}
		cmd := m.handleKey(msg)
		if m.setup != nil {
			return m, cmd
		}
		return m, tea.Batch(cmd, m.syncDetail())
	}
	if m.setup != nil && m.setup.page == setupEdit {
		var cmd tea.Cmd
		m.setup.input, cmd = m.setup.input.Update(message)
		return m, cmd
	}
	if m.searching {
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(message)
		return m, cmd
	}
	return m, nil
}

func (m *model) handleKey(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	if m.stopping || m.deleting {
		return nil
	}
	if m.exiting {
		m.exiting = false
		if key == "enter" || key == "y" {
			m.stopping = true
			m.cancelBatch()
		}
		return nil
	}
	if key == "ctrl+c" || (key == "q" && !m.searching && !m.enteringRoot && (m.action == nil || !m.action.confirm)) {
		if m.updates != nil {
			m.exiting = true
			return nil
		}
		m.cancelBackground()
		return tea.Quit
	}
	if m.cleanupResults != nil {
		if key == "esc" || key == "enter" {
			m.cleanupResults = nil
			return nil
		}
		count := len(m.cleanupResultLines(m.width))
		m.logScroll = moveCursor(key, m.logScroll, max(1, count-m.modalPage()+1), m.modalPage())
		return nil
	}
	if m.help || m.logPath != "" || m.historyPath != "" {
		if key == "D" && m.dependencyManager != nil {
			m.setup = m.newSetup(setupSettings, nil)
			return nil
		}
		if key == "esc" || key == "?" {
			m.help, m.logPath, m.historyPath = false, "", ""
			return nil
		}
		count := len(m.log.lines)
		if m.help {
			count = len(m.helpLines())
		} else if m.historyPath != "" {
			count = len(m.historyLines(m.width - 4))
		}
		m.logScroll = moveCursor(key, m.logScroll, max(1, count-m.modalPage()+1), m.modalPage())
		return nil
	}
	if m.confirm != nil {
		if key == "enter" || key == "y" {
			return m.launch(m.confirm)
		}
		if key == "esc" {
			m.confirm = nil
		}
		return nil
	}
	if m.action != nil {
		return m.actionKey(msg)
	}
	if m.enteringRoot {
		if m.resolvingRoot {
			return nil
		}
		switch key {
		case "esc":
			m.enteringRoot = false
		case "enter":
			if m.rootInput.Value() != "" {
				return m.resolveRoot(m.rootInput.Value(), false)
			}
		default:
			var cmd tea.Cmd
			m.rootInput, cmd = m.rootInput.Update(msg)
			return cmd
		}
		return nil
	}
	if m.searching {
		if key == "esc" || key == "enter" {
			m.search.Blur()
			m.searching = false
			if key == "enter" {
				return nil
			}
			m.search.SetValue("")
		} else {
			var cmd tea.Cmd
			m.search, cmd = m.search.Update(msg)
			m.updateQuery()
			return cmd
		}
		m.updateQuery()
		return nil
	}
	if key == "L" {
		if m.language == "en" {
			m.setLanguage("zh")
		} else {
			m.setLanguage("en")
		}
		return nil
	}
	if key == "?" {
		m.help, m.logScroll = true, 0
		return nil
	}
	if key == "D" && m.dependencyManager != nil {
		m.setup = m.newSetup(setupSettings, nil)
		return nil
	}
	if m.browsePath != "" {
		return m.browseKey(key)
	}
	switch key {
	case "m":
		m.cleanup = !m.cleanup
		m.focus = treePanel
		return nil
	case "c":
		if !m.cleanup {
			codecs := deps.VideoCodecs()
			for i, codec := range codecs {
				if codec == m.codec {
					m.codec = codecs[(i+1)%len(codecs)]
					break
				}
			}
		}
		return nil
	case "tab":
		m.focus = (m.focus + 1) % 3
		return nil
	case "shift+tab":
		m.focus = (m.focus + 2) % 3
		return nil
	case "/":
		m.focus, m.searching = treePanel, true
		return m.search.Focus()
	case "esc":
		m.search.SetValue("")
		m.updateQuery()
		return nil
	case "d":
		if m.config.Source != "" {
			path := m.directory
			if path == "" {
				path = m.config.Source
			}
			return m.openBrowser(path)
		}
	case "H":
		return m.showHistory()
	case "B":
		if m.directory != "" && m.updates == nil && m.scan == nil {
			return m.scanPath(m.directory, true)
		}
	case "r":
		if m.directory != "" {
			if m.updates != nil {
				m.rescanPending = true
				m.notify("status.wait")
				return nil
			}
			m.notify("")
			return m.startScan(m.directory)
		}
	case "1", "2", "3":
		m.filter = int(key[0] - '1')
		m.project(m.anchor())
		m.focus = treePanel
		return nil
	}
	if m.focus == queuePanel {
		return m.queueKey(key)
	}
	if key == "enter" && m.cleanup {
		return m.openCleanup()
	}
	if m.focus == treePanel || key == "enter" {
		m.treeKey(key)
	}
	return nil
}

func (m *model) updateQuery() {
	if query := m.search.Value(); query != m.query {
		m.query = query
		m.project(m.anchor())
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
	case "home":
		cursor = 0
	case "end":
		cursor = count - 1
	}
	return max(0, min(cursor, count-1))
}

func (m *model) browseKey(key string) tea.Cmd {
	hasParent := m.browsePath != m.config.Source
	extra := 1
	if hasParent {
		extra++
	}
	switch key {
	case "p":
		if m.startup {
			m.enteringRoot = true
			m.rootInput = textinput.New()
			m.rootInput.Prompt = "> "
			m.rootInput.Width = max(1, m.width-7)
			m.rootInput.SetValue(m.browsePath)
			m.rootInput.CursorEnd()
			return m.rootInput.Focus()
		}
	case "esc":
		if m.startup {
			return m.startScan(m.config.Source)
		}
		m.browsePath = ""
	case "h", "left", "backspace":
		if hasParent {
			return m.openBrowser(filepath.Dir(m.browsePath))
		}
	case "l", "right", "enter":
		switch {
		case m.browseCursor == 0:
			if m.scan == nil {
				return m.startScan(m.browsePath)
			}
		case hasParent && m.browseCursor == 1:
			return m.openBrowser(filepath.Dir(m.browsePath))
		case m.browseCursor >= extra && m.browseCursor-extra < len(m.dirs):
			return m.openBrowser(m.dirs[m.browseCursor-extra])
		}
	default:
		m.browseCursor = moveCursor(key, m.browseCursor, extra+len(m.dirs), m.modalPage())
	}
	return nil
}

func (m *model) treeKey(key string) {
	n := m.current()
	if n == nil {
		return
	}
	switch key {
	case "h", "left":
		if m.expanded[n.path] && m.query == "" {
			delete(m.expanded, n.path)
			m.project(n.path)
		} else if n.parent != nil {
			m.project(n.parent.path)
		}
	case "l", "right":
		if n.file == nil {
			m.expanded[n.path] = true
			m.project(n.path)
		}
	case " ":
		if m.cleanup {
			if n.file != nil {
				if m.cleanupSelected[n.path] {
					delete(m.cleanupSelected, n.path)
				} else {
					m.cleanupSelected[n.path] = true
				}
			}
			return
		}
		paths := m.availablePaths(n.pending)
		all := m.mark(paths) == "[x]"
		for _, path := range paths {
			if all {
				delete(m.selected, path)
			} else {
				m.selected[path] = true
			}
		}
	case "enter":
		ready := m.updates == nil && m.scanReady
		if paths := m.batchSelection(); ready && len(paths) > 0 {
			m.confirmEncoding(m.encodeRequests(paths))
		} else if paths := m.availablePaths(n.pending); ready && n.file != nil && len(paths) > 0 {
			m.confirmEncoding(m.encodeRequests(paths))
		} else if ready && n.file != nil && n.file.CanRedo() {
			m.confirmEncoding([]encoder.Request{encodingRequest(n.file, true, m.codec)})
		}
	default:
		m.cursor = moveCursor(key, m.cursor, len(m.rows), m.treePage())
	}
}

func (m *model) mark(paths []string) string {
	count := 0
	for _, path := range paths {
		if m.selected[path] {
			count++
		}
	}
	switch {
	case len(paths) == 0:
		return "   "
	case count == 0:
		return "[ ]"
	case count == len(paths):
		return "[x]"
	default:
		return "[-]"
	}
}

func (m *model) updateScroll() {
	m.top = windowTop(m.top, m.cursor, m.treePage())
	m.jobTop = windowTop(m.jobTop, m.jobCursor, m.queuePage())
	m.browseTop = windowTop(m.browseTop, m.browseCursor, m.modalPage())
}

func (m *model) queueKey(key string) tea.Cmd {
	if len(m.jobOrder) == 0 {
		return nil
	}
	path := m.jobOrder[m.jobCursor]
	task := m.jobs[path]
	switch key {
	case "enter", "e":
		if task.log != "" {
			m.logPath = task.log
			m.log = logMsg{}
			return readLog(task.log)
		}
	case "R":
		if !m.cleanup && (task.status == "failed" || task.status == "interrupted") && m.updates == nil && m.scanReady {
			n := m.index[path]
			if n != nil && n.file != nil && ((task.redo && n.file.CanRedo()) || (!task.redo && n.file.Selectable())) {
				m.confirmEncoding([]encoder.Request{encodingRequest(n.file, task.redo, task.codec)})
			}
		}
	default:
		m.jobCursor = moveCursor(key, m.jobCursor, len(m.jobOrder), m.queuePage())
	}
	return nil
}

type rootMsg struct {
	path   string
	direct bool
	err    error
}

func (m *model) resolveRoot(path string, direct bool) tea.Cmd {
	m.resolvingRoot = true
	paths := m.config.Paths()
	return func() tea.Msg {
		dir, err := paths.ScanDirectory(path)
		if err == nil && !direct {
			if err = filesystem.CheckPath(dir); err == nil {
				err = filesystem.DirectoryAccess(dir, true)
			}
		}
		return rootMsg{path: dir, direct: direct, err: err}
	}
}

func (m *model) text(key string, args ...any) string {
	return i18n.Text(m.language, key, args...)
}

func (m *model) notify(key string, args ...any) {
	m.status, m.statusArgs = key, args
}

func (m *model) setLanguage(language string) {
	if language == "zh" {
		m.language = "zh"
	} else {
		m.language = "en"
	}
	m.search.Placeholder = m.text("search.placeholder")
}
