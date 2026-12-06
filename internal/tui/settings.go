package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	setSource = iota
	setOutput
	setCodec
	setQuality
	setDanmaku
	setLanguage
	setDependencies
	setSave
)

type settingsDialog struct {
	draft                               config.Settings
	cursor, top                         int
	directories, editingQuality, saving bool
	input                               textinput.Model
	err                                 error
}

type directoryPicker struct {
	path             string
	output           bool
	dirs             []string
	cursor, top      int
	editing, loading bool
	input            textinput.Model
	err              error
}

type settingsSaved struct {
	next config.Settings
	err  error
}

func (m *model) openSettings() {
	m.settings = &settingsDialog{draft: m.config}
}

func (m *model) openPicker(output bool) tea.Cmd {
	if m.fileBusy() {
		m.settings.err = fmt.Errorf("%s", m.text("settings.directories_busy"))
		return nil
	}
	draft := m.settings.draft
	path := draft.Source
	if output && draft.Output != "" {
		path = draft.Output
	}
	if path == "" {
		path = draft.Base
	}
	m.picker = &directoryPicker{output: output}
	return m.browseTo(path)
}

func (m *model) browseTo(path string) tea.Cmd {
	p := m.picker
	p.path, p.dirs, p.cursor, p.top, p.err, p.loading = path, nil, 0, 0, nil, true
	return readFolders(path)
}

func (m *model) pickerKey(msg tea.KeyMsg) tea.Cmd {
	p, key := m.picker, msg.String()
	if p.editing {
		switch key {
		case "esc":
			p.input.Blur()
			p.editing = false
		case "enter":
			value := p.input.Value()
			if value == "" {
				return nil
			}
			path, err := filepath.Abs(m.config.Layout().Path(value))
			if err != nil {
				p.err = err
				return nil
			}
			p.input.Blur()
			p.editing = false
			return m.browseTo(path)
		default:
			var cmd tea.Cmd
			p.input, cmd = p.input.Update(msg)
			return cmd
		}
		return nil
	}
	switch key {
	case "esc", "ctrl+c":
		m.picker = nil
	case "p":
		p.editing, p.err = true, nil
		p.input = textinput.New()
		p.input.Prompt = "> "
		p.input.Width = max(1, m.width-8)
		p.input.SetValue(p.path)
		p.input.CursorEnd()
		return p.input.Focus()
	case "h", "left", "backspace":
		if parent := filepath.Dir(p.path); parent != p.path {
			return m.browseTo(parent)
		}
	case "enter", "l", "right":
		entry := m.pickerEntries()[p.cursor]
		kind, path := entry.kind, entry.path
		switch kind {
		case pickerFolder:
			return m.browseTo(path)
		case pickerUse, pickerAlongside:
			// Right only navigates. Enter confirms the explicitly labeled entry.
			if key != "enter" {
				return nil
			}
			if kind == pickerUse && (p.err != nil || p.loading) {
				return nil
			}
			draft := &m.settings.draft
			if p.output {
				draft.Output = path
			} else {
				if draft.Output == draft.Source {
					draft.Output = ""
				}
				draft.Source = path
			}
			m.settings.err = nil
			m.picker = nil
		}
	default:
		p.cursor = moveCursor(key, p.cursor, len(m.pickerEntries()), m.pickerPage())
	}
	return nil
}

type pickerEntry struct {
	kind        int
	label, path string
}

const (
	pickerUse = iota
	pickerAlongside
	pickerFolder
)

func (m *model) pickerEntries() []pickerEntry {
	p := m.picker
	entries := []pickerEntry{{pickerUse, m.text("picker.use"), p.path}}
	if p.output {
		entries = append(entries, pickerEntry{pickerAlongside, m.text("paths.alongside"), ""})
	}
	if parent := filepath.Dir(p.path); parent != p.path {
		entries = append(entries, pickerEntry{pickerFolder, m.text("picker.parent"), parent})
	}
	for _, path := range p.dirs {
		entries = append(entries, pickerEntry{pickerFolder, safe(filepath.Base(path)) + string(os.PathSeparator), path})
	}
	return entries
}

func (m *model) settingsRows() []int {
	if m.settings.directories {
		return []int{setSource, setOutput, setSave}
	}
	return []int{setSource, setOutput, setCodec, setQuality, setDanmaku, setLanguage, setDependencies, setSave}
}

func (m *model) settingsKey(msg tea.KeyMsg) tea.Cmd {
	s, key := m.settings, msg.String()
	if s.saving {
		return nil
	}
	if s.editingQuality {
		switch key {
		case "esc":
			s.input.Blur()
			s.editingQuality, s.err = false, nil
		case "enter":
			quality, err := strconv.Atoi(s.input.Value())
			limit := config.MaxQuality(s.draft.Codec)
			if err != nil || quality < 1 || quality > limit {
				s.err = fmt.Errorf("%s", m.text("settings.invalid_quality", limit))
				return nil
			}
			s.draft.Quality = quality
			s.input.Blur()
			s.editingQuality, s.err = false, nil
		default:
			var cmd tea.Cmd
			s.input, cmd = s.input.Update(msg)
			return cmd
		}
		return nil
	}
	if key == "esc" || key == "q" || key == "ctrl+c" {
		m.settings = nil
		if m.config.Source == "" || key == "ctrl+c" {
			if m.fileBusy() {
				m.exiting = true
				return nil
			}
			return tea.Quit
		}
		return nil
	}
	switch key {
	case "enter", " ", "left", "right", "h", "l":
		change := key == "enter" || key == " "
		switch m.settingsRows()[s.cursor] {
		case setSource:
			if change {
				return m.openPicker(false)
			}
		case setOutput:
			if change {
				return m.openPicker(true)
			}
		case setCodec:
			codecs := deps.VideoCodecs()
			step := 1
			if key == "left" || key == "h" {
				step = len(codecs) - 1
			}
			for i, codec := range codecs {
				if codec == s.draft.Codec {
					s.draft.Codec = codecs[(i+step)%len(codecs)]
					break
				}
			}
			s.draft.Quality = min(s.draft.Quality, config.MaxQuality(s.draft.Codec))
		case setQuality:
			if change {
				s.editingQuality = true
				s.input = textinput.New()
				s.input.Prompt = "> "
				s.input.CharLimit = 2
				s.input.SetValue(strconv.Itoa(s.draft.Quality))
				s.input.CursorEnd()
				return s.input.Focus()
			}
			step := 1
			if key == "left" || key == "h" {
				step = -1
			}
			s.draft.Quality = max(1, min(s.draft.Quality+step, config.MaxQuality(s.draft.Codec)))
		case setDanmaku:
			s.draft.Danmaku = !s.draft.Danmaku
		case setLanguage:
			if s.draft.Language == "en" {
				s.draft.Language = "zh"
			} else {
				s.draft.Language = "en"
			}
		case setDependencies:
			if change && m.dependencyManager != nil {
				if m.checkingDependencies {
					s.err = fmt.Errorf("%s", m.text("status.checking_dependencies"))
				} else {
					m.setup = m.newSetup(setupSettings, nil)
				}
			}
		case setSave:
			if change {
				return m.saveSettings()
			}
		}
	default:
		s.cursor = moveCursor(key, s.cursor, len(m.settingsRows()), m.settingsPage())
	}
	return nil
}

func (m *model) saveSettings() tea.Cmd {
	s := m.settings
	before, next := m.config, s.draft
	if next.Source == "" {
		s.err = fmt.Errorf("%s", m.text("settings.source_required"))
		return nil
	}
	if next.Output == "" {
		next.Output = next.Source
	}
	rootsChanged := before.Source != next.Source || before.Output != next.Output
	if rootsChanged && m.fileBusy() {
		s.err = fmt.Errorf("%s", m.text("settings.directories_busy"))
		return nil
	}
	s.saving, s.err = true, nil
	path := m.configPath
	return func() tea.Msg {
		if rootsChanged {
			lock, err := filesystem.LockBatch(before.Layout().Temp())
			if err != nil {
				return settingsSaved{err: err}
			}
			defer lock.Close()
			if err := scanner.CheckMedia(next); err != nil {
				return settingsSaved{err: err}
			}
		}
		err := config.Save(path, before, next)
		return settingsSaved{next: next, err: err}
	}
}

func (m *model) onSettingsSaved(msg settingsSaved) tea.Cmd {
	if msg.err != nil {
		m.settings.saving, m.settings.err = false, msg.err
		return nil
	}
	oldRoots := m.roots()
	msg.next.ResolvedTools = m.config.ResolvedTools
	languageChanged := msg.next.Language != m.config.Language
	m.config, m.settings = msg.next, nil
	if languageChanged {
		m.setLanguage(msg.next.Language)
	}
	m.notify("status.settings_saved")
	if oldRoots == m.roots() {
		m.pruneSelections()
		return nil
	}
	m.records, m.tree, m.index, m.rows = nil, nil, nil, nil
	m.cursor, m.top, m.detailScroll = 0, 0, 0
	clear(m.expanded)
	clear(m.searchCollapsed)
	clear(m.selected)
	clear(m.redoSelected)
	clear(m.cleanupSelected)
	clear(m.jobs)
	m.jobOrder, m.jobCursor, m.jobTop = nil, 0, 0
	m.search.SetValue("")
	m.query, m.filter = "", 0
	return m.refreshAfterOperation()
}

func (m *model) pickerPage() int   { return max(1, m.modalPage()-2) }
func (m *model) settingsPage() int { return max(1, m.modalPage()-2) }

func (m *model) settingsLines(width int) []string {
	s := m.settings
	if s.editingQuality {
		lines := []string{m.text("settings.quality_range", config.MaxQuality(s.draft.Codec)), s.input.View()}
		if s.err != nil {
			lines = append(lines, safe(s.err.Error()))
		}
		return lines
	}
	rows := m.settingsRows()
	top := windowTop(s.top, s.cursor, m.settingsPage())
	var lines []string
	for i := top; i < min(len(rows), top+m.settingsPage()); i++ {
		switch rows[i] {
		case setSource:
			lines = append(lines, m.menuLine(i == s.cursor, columns(m.text("paths.source"), safe(s.draft.Source), width-2)))
		case setOutput:
			lines = append(lines, m.menuLine(i == s.cursor, columns(m.text("paths.output"), m.outputLabel(s.draft), width-2)))
		case setCodec:
			lines = append(lines, m.menuLine(i == s.cursor, columns(m.text("settings.codec"), m.text("codec."+string(s.draft.Codec)), width-2)))
		case setQuality:
			lines = append(lines, m.menuLine(i == s.cursor, columns(m.text("settings.quality"), strconv.Itoa(s.draft.Quality), width-2)))
		case setDanmaku:
			lines = append(lines, m.menuLine(i == s.cursor, columns(m.text("settings.danmaku"), m.danmakuLabel(s.draft), width-2)))
		case setLanguage:
			language := "English"
			if s.draft.Language == "zh" {
				language = "简体中文"
			}
			lines = append(lines, m.menuLine(i == s.cursor, columns(m.text("settings.language"), language, width-2)))
		case setDependencies:
			lines = append(lines, m.menuLine(i == s.cursor, m.text("setup.title")))
		case setSave:
			lines = append(lines, m.menuLine(i == s.cursor, m.text("settings.save")))
		}
	}
	if s.err != nil {
		lines = append(lines, clip(safe(s.err.Error()), width))
	}
	if s.saving {
		lines = append(lines, m.text("settings.saving"))
	}
	return lines
}

func (m *model) pickerLines(width int) []string {
	p := m.picker
	lines := []string{m.skin.Muted.Render(tail(safe(p.path), width))}
	if p.editing {
		return append(lines, p.input.View(), m.text("picker.path_hint"))
	}
	entries := m.pickerEntries()
	top := windowTop(p.top, p.cursor, m.pickerPage())
	for i := top; i < min(len(entries), top+m.pickerPage()); i++ {
		lines = append(lines, m.menuLine(i == p.cursor, entries[i].label))
	}
	if p.loading {
		lines = append(lines, m.text("picker.loading"))
	}
	if p.err != nil {
		lines = append(lines, clip(safe(p.err.Error()), width))
	}
	if !p.loading && p.err == nil {
		lines = append(lines, m.text("picker.hint"))
	}
	return lines
}

func (m *model) outputLabel(c config.Settings) string {
	if c.Output == "" || c.Paths().InPlace() {
		return m.text("paths.alongside")
	}
	return safe(c.Output)
}

func (m *model) danmakuLabel(c config.Settings) string {
	if c.Danmaku {
		return m.text("settings.on")
	}
	return m.text("settings.off")
}
