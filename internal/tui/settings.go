package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"nabe/internal/config"
	"nabe/internal/filesystem"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	setAddDirectory = iota
	setLanguage
	setDependencies
	setSave
	settingsActions
)

type settingsDialog struct {
	draft  config.Settings
	cursor int
	saving bool
	err    error
}

type directoryPicker struct {
	path             string
	dirs             []string
	cursor           int
	editing, loading bool
	input            textinput.Model
	err              error
}

type foldersMsg struct {
	picker *directoryPicker
	path   string
	dirs   []string
	err    error
}

func readFolders(picker *directoryPicker, path string) tea.Cmd {
	return func() tea.Msg {
		result := foldersMsg{picker: picker, path: path}
		if err := filesystem.CheckPath(path); err != nil {
			result.err = err
			return result
		}
		entries, err := os.ReadDir(path)
		result.err = err
		for _, entry := range entries {
			if entry.IsDir() {
				result.dirs = append(result.dirs, filepath.Join(path, entry.Name()))
			}
		}
		return result
	}
}

type settingsSaved struct {
	next config.Settings
	err  error
}

func (m *model) openSettings() {
	m.settings = &settingsDialog{draft: m.config}
	m.settings.draft.WorkingDirs = slices.Clone(m.config.WorkingDirs)
}

func (m *model) openPicker() tea.Cmd {
	m.picker = &directoryPicker{}
	return m.browseTo(m.settings.draft.Base)
}

func (m *model) browseTo(path string) tea.Cmd {
	p := m.picker
	p.path, p.dirs, p.cursor, p.err, p.loading = path, nil, 0, nil, true
	return readFolders(p, path)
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
		switch entry.kind {
		case pickerFolder:
			return m.browseTo(entry.path)
		case pickerUse:
			if key != "enter" || p.err != nil || p.loading {
				return nil
			}
			s := m.settings
			s.draft.WorkingDirs = append(s.draft.WorkingDirs, entry.path)
			s.cursor, s.err = len(s.draft.WorkingDirs), nil
			m.picker = nil
		}
	default:
		p.cursor = moveCursor(key, p.cursor, len(m.pickerEntries()), m.dialogPage())
	}
	return nil
}

type pickerEntry struct {
	kind        int
	label, path string
}

const (
	pickerUse = iota
	pickerFolder
)

func (m *model) pickerEntries() []pickerEntry {
	p := m.picker
	entries := []pickerEntry{{pickerUse, m.text("picker.use"), p.path}}
	if parent := filepath.Dir(p.path); parent != p.path {
		entries = append(entries, pickerEntry{pickerFolder, m.text("picker.parent"), parent})
	}
	for _, path := range p.dirs {
		entries = append(entries, pickerEntry{pickerFolder, safe(filepath.Base(path)) + string(os.PathSeparator), path})
	}
	return entries
}

func (m *model) settingsKey(msg tea.KeyMsg) tea.Cmd {
	s, key := m.settings, msg.String()
	if s.saving {
		return nil
	}
	if key == "esc" || key == "q" || key == "ctrl+c" {
		m.settings = nil
		if key == "ctrl+c" {
			return tea.Quit
		}
		return nil
	}
	dirs := len(s.draft.WorkingDirs)
	switch key {
	case "a":
		return m.openPicker()
	case "delete", "backspace":
		if s.cursor < dirs {
			s.draft.WorkingDirs = slices.Delete(s.draft.WorkingDirs, s.cursor, s.cursor+1)
			s.err = nil
		}
	case "enter", " ", "left", "right", "h", "l":
		change := key == "enter" || key == " "
		switch s.cursor - dirs {
		case setAddDirectory:
			if change {
				return m.openPicker()
			}
		case setLanguage:
			if s.draft.Language == "en" {
				s.draft.Language = "zh"
			} else {
				s.draft.Language = "en"
			}
		case setDependencies:
			if change && m.dependencyManager != nil {
				if m.cancelDependencies != nil {
					s.err = fmt.Errorf("%s", m.text("status.checking_dependencies"))
				} else {
					paths, err := m.dependencyManager.SearchPaths()
					m.setup = &setupModel{paths: paths, err: err}
				}
			}
		case setSave:
			if change {
				return m.saveSettings()
			}
		}
	default:
		s.cursor = moveCursor(key, s.cursor, dirs+settingsActions, m.dialogPage())
	}
	return nil
}

func (m *model) saveSettings() tea.Cmd {
	s := m.settings
	before, next := m.config, s.draft
	s.saving, s.err = true, nil
	return func() tea.Msg {
		saved, err := config.Save(before, next)
		return settingsSaved{next: saved, err: err}
	}
}

func (m *model) onSettingsSaved(msg settingsSaved) tea.Cmd {
	if msg.err != nil {
		m.settings.saving, m.settings.err = false, msg.err
		return nil
	}
	if msg.next.Language != m.config.Language {
		m.setLanguage(msg.next.Language)
	}
	m.config, m.settings = msg.next, nil
	m.notify("status.settings_saved")
	return m.syncDirectories()
}

func (m *model) dialogPage() int { return max(1, m.treePage()-2) }

func (m *model) settingsLines(width int) []string {
	s := m.settings
	dirs := s.draft.WorkingDirs
	page := m.dialogPage()
	top := windowTop(0, s.cursor, page)
	var lines []string
	for i := top; i < min(len(dirs)+settingsActions, top+page); i++ {
		switch i - len(dirs) {
		case setAddDirectory:
			lines = append(lines, m.menuLine(i == s.cursor, m.text("settings.add_directory")))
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
		default:
			lines = append(lines, m.menuLine(i == s.cursor, tail(safe(dirs[i]), width-2)))
		}
	}
	lines = append(lines, m.text("settings.directory_keys"))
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
	page := m.dialogPage()
	top := windowTop(0, p.cursor, page)
	for i := top; i < min(len(entries), top+page); i++ {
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
