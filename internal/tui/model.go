package tui

import (
	"context"
	"path/filepath"
	"strings"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/fileindex"
	"nabe/internal/i18n"
	"nabe/internal/scanner"
	"nabe/internal/theme"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type model struct {
	config                    config.Settings
	configPath, language      string
	version                   string
	skin                      theme.Styles
	width, height             int
	scanner                   *scanner.Index
	scan                      *scanSession
	scanTail                  <-chan struct{}
	rescan                    bool
	files                     map[string]fileindex.File
	tree                      *node
	rows                      []row
	cursor, top, detailScroll int
	expanded, searchCollapsed map[string]bool
	details, searching, help  bool
	search                    textinput.Model
	query, status             string
	dependencyManager         *deps.Manager
	dependencies              deps.Report
	checkingDependencies      bool
	cancelDependencies        context.CancelFunc
	setup                     *setupModel
	settings                  *settingsDialog
	picker                    *directoryPicker
}

func newModel() *model {
	search := textinput.New()
	search.Prompt = "/ "
	search.CharLimit = 180
	return &model{
		language: "en", version: "dev", width: 100, height: 28, skin: theme.Default().Styles(),
		expanded: make(map[string]bool), searchCollapsed: make(map[string]bool), search: search,
		files: make(map[string]fileindex.File),
	}
}

func (m *model) Init() tea.Cmd {
	if m.setup != nil {
		return nil
	}
	return tea.Batch(m.initMain(), m.checkDependencies())
}

func (m *model) initMain() tea.Cmd {
	if m.config.WorkingDir == "" {
		m.openSettings()
		return m.openPicker()
	}
	m.expanded[m.config.WorkingDir] = true
	m.rebuildTree()
	return m.startScan()
}

func (m *model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case scanMsg:
		cmd = m.onScan(msg)
	case dependenciesChecked:
		cmd = m.onDependenciesChecked(msg)
	case foldersMsg:
		if m.picker == msg.picker && m.picker.path == msg.path {
			m.picker.dirs, m.picker.err, m.picker.loading = msg.dirs, msg.err, false
		}
	case settingsSaved:
		cmd = m.onSettingsSaved(msg)
	case setupDone:
		cmd = m.onSetupDone(msg)
	case deps.Progress:
		m.setup.progress = msg
		cmd = waitSetup(m.setup.events)
	case tea.KeyMsg:
		cmd = m.key(msg)
	default:
		switch {
		case m.setup != nil && m.setup.page == setupEdit:
			m.setup.input, cmd = m.setup.input.Update(msg)
		case m.picker != nil && m.picker.editing:
			m.picker.input, cmd = m.picker.input.Update(msg)
		case m.searching:
			m.search, cmd = m.search.Update(msg)
		}
	}
	m.top = windowTop(m.top, m.cursor, m.treePage())
	return m, cmd
}

func (m *model) onScan(msg scanMsg) tea.Cmd {
	if m.scan != msg.session {
		return nil
	}
	if msg.snapshot != nil {
		clear(m.files)
		for key, f := range msg.snapshot {
			m.files[key] = f
		}
	}
	for _, f := range msg.changes {
		m.files[f.RelativePath] = f
	}
	m.rebuildTree()
	if !msg.done {
		return waitScan(m.scan)
	}
	m.cancelScan()
	if msg.err != nil {
		m.notify("status.scan_failed", msg.err)
	}
	if m.rescan {
		m.rescan = false
		return m.startScan()
	}
	return nil
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	switch {
	case m.setup != nil:
		return m.setupKey(msg)
	case m.picker != nil:
		return m.pickerKey(msg)
	case m.settings != nil:
		return m.settingsKey(msg)
	case key == "ctrl+c":
		return tea.Quit
	case m.help:
		if key == "esc" || key == "?" || key == "q" {
			m.help = false
		}
		return nil
	case m.searching:
		switch key {
		case "enter", "esc":
			m.search.Blur()
			m.searching = false
			if key == "esc" {
				m.setQuery("")
			}
		default:
			var cmd tea.Cmd
			m.search, cmd = m.search.Update(msg)
			m.setQuery(m.search.Value())
			return cmd
		}
		return nil
	}
	switch key {
	case "q":
		return tea.Quit
	case "esc":
		switch {
		case m.query != "":
			m.setQuery("")
		case m.details:
			m.details = false
		case m.scan != nil:
			m.cancelScan()
			m.rescan = false
			m.notify("status.scan_cancelled")
		}
	case "r":
		m.rescan = false
		return m.startScan()
	case "?":
		m.help = true
	case "/":
		m.searching = true
		return m.search.Focus()
	case "s":
		m.openSettings()
	case "d":
		m.openSettings()
		return m.openPicker()
	case "tab":
		m.details = !m.details
	case "1", "2", " ", "e", "delete":
		m.notify("status.operations_disabled")
	case "left", "h", "right", "l", "enter":
		m.treeKey(key)
	default:
		if m.details {
			m.detailScroll = moveCursor(key, m.detailScroll, len(m.detailLines(m.detailWidth())), m.treePage())
		} else {
			before := m.cursor
			m.cursor = moveCursor(key, m.cursor, len(m.rows), m.treePage())
			if m.cursor != before {
				m.detailScroll = 0
			}
		}
	}
	return nil
}

func (m *model) treeKey(key string) {
	n := m.current()
	if n == nil {
		return
	}
	if n.file != nil {
		if key == "enter" || key == "right" || key == "l" {
			m.details = true
		} else if m.details {
			m.details = false
		} else {
			m.selectPath(n.parent.path)
		}
		return
	}
	open := m.expanded[n.path]
	if m.query != "" {
		open = !m.searchCollapsed[n.path]
	}
	if (key == "left" || key == "h") && !open {
		if n.parent != nil {
			m.selectPath(n.parent.path)
		}
		return
	}
	next := key == "right" || key == "l" || (key == "enter" && !open)
	if m.query != "" {
		m.searchCollapsed[n.path] = !next
	} else {
		m.expanded[n.path] = next
	}
	m.refreshRows()
}

func (m *model) current() *node {
	if m.cursor < len(m.rows) {
		return m.rows[m.cursor].node
	}
	return nil
}

func (m *model) selectPath(path string) {
	for i, row := range m.rows {
		if row.node.path == path {
			if m.cursor != i {
				m.detailScroll = 0
			}
			m.cursor = i
			return
		}
	}
}

func (m *model) rebuildTree() {
	m.tree = makeTree(m.config.WorkingDir, m.files)
	m.refreshRows()
}

func (m *model) refreshRows() {
	current := m.current()
	m.rows = treeRows(m.tree, m.expanded, m.searchCollapsed, m.query)
	m.cursor = max(0, min(m.cursor, len(m.rows)-1))
	if current != nil {
		m.selectPath(current.path)
	}
}

func (m *model) setQuery(query string) {
	if query == "" {
		m.search.SetValue("")
	}
	query = strings.TrimSpace(query)
	if m.query == query {
		return
	}
	m.query = query
	clear(m.searchCollapsed)
	m.refreshRows()
}

func (m *model) text(key string, args ...any) string { return i18n.Text(m.language, key, args...) }

func (m *model) notify(key string, args ...any) { m.status = m.text(key, args...) }

func (m *model) setLanguage(language string) {
	m.language = language
	m.search.Placeholder = m.text("search.placeholder")
}

func (m *model) currentName(path string) string {
	if path == m.config.WorkingDir {
		return m.text("paths.working_dir")
	}
	return safe(filepath.Base(path))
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
