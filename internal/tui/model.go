package tui

import (
	"context"
	"slices"
	"strings"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/i18n"
	"nabe/internal/media"
	"nabe/internal/scanner"
	"nabe/internal/theme"
	"nabe/internal/workspace"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type model struct {
	config                    config.Settings
	language                  string
	version                   string
	skin                      theme.Styles
	width, height             int
	scanner                   *scanner.Index
	directories               map[string]*directoryScan
	scans                     map[string]*scanSession
	tree                      *node
	files                     map[string]media.File
	links                     workspace.Links
	filter                    workspace.Filter
	matches                   map[string]workspace.MatchStatus
	selected                  map[string]filesystem.Stamp
	showAll                   bool
	editor                    *filterEditor
	linking                   *linkDialog
	saving                    bool
	rows                      []row
	cursor, top, detailScroll int
	expanded, searchCollapsed map[string]bool
	details, help             bool
	helpScroll                int
	search                    textinput.Model
	status                    string
	dependencyManager         *deps.Manager
	dependencies              deps.Report
	cancelDependencies        context.CancelFunc
	toolEvents                <-chan tea.Msg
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
		expanded: map[string]bool{"": true}, searchCollapsed: make(map[string]bool), search: search,
		files: make(map[string]media.File), selected: make(map[string]filesystem.Stamp),
		directories: make(map[string]*directoryScan), scans: make(map[string]*scanSession),
	}
}

func (m *model) Init() tea.Cmd {
	if m.setup != nil {
		return m.checkTools(nil, nil)
	}
	return tea.Batch(m.syncDirectories(), m.checkTools(nil, nil))
}

func (m *model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.search.Width = max(1, m.width-3)
		if m.editor != nil {
			m.editor.input.Width = max(1, m.width-8-filterLabelWidth(m.width-4))
		}
		if m.linking != nil {
			m.linking.search.Width = max(1, m.width-8)
		}
	case scanMsg:
		cmd = m.onScan(msg)
	case foldersMsg:
		if m.picker == msg.picker {
			m.picker.dirs = append(m.picker.dirs, msg.dirs...)
			m.picker.err, m.picker.loading = msg.err, false
		}
	case settingsSaved:
		cmd = m.onSettingsSaved(msg)
	case toolsChecked:
		cmd = m.onToolsChecked(msg)
	case deps.Progress:
		m.setup.progress = msg
		cmd = waitTool(m.toolEvents)
	case tea.KeyMsg:
		cmd = m.key(msg)
	default:
		switch {
		case m.setup != nil && m.setup.page == setupEdit:
			m.setup.input, cmd = m.setup.input.Update(msg)
		case m.picker != nil && m.picker.input.Focused():
			m.picker.input, cmd = m.picker.input.Update(msg)
		case m.editor != nil && m.editor.input.Focused():
			cmd = m.updateFilterInput(msg)
		case m.linking != nil && m.linking.search.Focused():
			cmd = m.updateLinkSearch(msg)
		case m.search.Focused():
			cmd = m.updateSearch(msg)
		}
	}
	m.top = windowTop(m.top, m.cursor, m.treePage())
	return m, cmd
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	key := msg.String()
	m.status = ""
	switch {
	case m.saving:
		return nil
	case m.setup != nil:
		return m.setupKey(msg)
	case m.editor != nil:
		return m.filterKey(msg)
	case m.linking != nil:
		return m.linkKey(msg)
	case m.picker != nil:
		return m.pickerKey(msg)
	case m.settings != nil:
		return m.settingsKey(msg)
	case key == "ctrl+c":
		return tea.Quit
	case m.help:
		m.helpScroll = moveCursor(key, m.helpScroll, len(m.helpLines(m.width-4))-m.treePage()+1, m.treePage())
		if key == "esc" || key == "?" || key == "q" {
			m.help = false
		}
		return nil
	case m.search.Focused() && key != "esc":
		if key == "enter" {
			m.search.Blur()
			return nil
		}
		return m.updateSearch(msg)
	}
	switch key {
	case "q":
		return tea.Quit
	case "esc":
		switch {
		case m.search.Focused() || m.query() != "":
			m.search.Blur()
			m.search.Reset()
			clear(m.searchCollapsed)
			m.refreshRows()
		case m.details:
			m.details = false
		case m.scanning():
			m.cancelScans()
			m.notify("status.scan_cancelled")
		}
	case "r":
		return m.refreshAll()
	case "?":
		m.help = true
		m.helpScroll = 0
	case "/":
		return m.search.Focus()
	case "s":
		m.openSettings()
	case "f":
		m.editor = &filterEditor{draft: m.config.Filter}
	case "v":
		m.showAll = !m.showAll
		m.refreshRows()
	case " ":
		m.toggleSelection()
	case "a":
		m.openLinks()
	case "x":
		if n := m.current(); !m.details && n != nil && n.dir != nil {
			next := m.config
			next.WorkingDirs = slices.DeleteFunc(slices.Clone(next.WorkingDirs), func(path string) bool { return path == n.path })
			return m.save(next)
		}
	case "d":
		return m.browseTo(m.config.Base)
	case "tab":
		m.details = !m.details
	case "e", "c":
		m.notify("status.operations_disabled")
	case "left", "h", "right", "l", "enter":
		if key == "enter" && len(m.config.WorkingDirs) == 0 {
			return m.browseTo(m.config.Base)
		}
		if m.details && (key == "left" || key == "h" || key == "enter") {
			m.details = false
		} else if !m.details {
			m.treeKey(key)
		}
	default:
		if m.details {
			m.detailScroll = moveCursor(key, m.detailScroll, len(m.detailLines(m.detailWidth()))-m.treePage()+1, m.treePage())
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

func (m *model) isOpen(path string) bool {
	if m.query() != "" {
		return !m.searchCollapsed[path]
	}
	return m.expanded[path]
}

func (m *model) treeKey(key string) {
	n := m.current()
	if n == nil {
		return
	}
	if n.fileKey != "" {
		if key == "enter" || key == "right" || key == "l" {
			m.details = true
		} else {
			m.selectPath(n.parent.path)
		}
		return
	}
	open := m.isOpen(n.path)
	if (key == "left" || key == "h") && !open {
		if n.parent != nil {
			m.selectPath(n.parent.path)
		}
		return
	}
	next := key == "right" || key == "l" || (key == "enter" && !open)
	if m.query() != "" {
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

func (m *model) selectPath(path string) bool {
	for i, row := range m.rows {
		if row.node.path == path {
			if m.cursor != i {
				m.detailScroll = 0
			}
			m.cursor = i
			return true
		}
	}
	return false
}

func (m *model) refreshRows() {
	current := m.current()
	detailScroll := m.detailScroll
	m.rows = m.treeRows()
	m.cursor = max(0, min(m.cursor, len(m.rows)-1))
	if current != nil {
		for candidate := current; candidate != nil; candidate = candidate.parent {
			if m.selectPath(candidate.path) {
				break
			}
		}
		if selected := m.current(); selected != nil && selected.path == current.path {
			m.detailScroll = detailScroll
		} else {
			m.detailScroll = 0
		}
	}
}

func (m *model) query() string { return strings.TrimSpace(m.search.Value()) }

func (m *model) updateSearch(msg tea.Msg) tea.Cmd {
	before := m.query()
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(msg)
	if before != m.query() {
		clear(m.searchCollapsed)
		m.refreshRows()
	}
	return cmd
}

func (m *model) text(key string, args ...any) string { return i18n.Text(m.language, key, args...) }

func (m *model) notify(key string, args ...any) { m.status = m.text(key, args...) }

func (m *model) setLanguage(language string) {
	m.language = language
	m.search.Placeholder = m.text("search.placeholder")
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
