package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"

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
	draft       config.Settings
	cursor, top int
	saving      bool
	err         error
}

type directoryPicker struct {
	path             string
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
	m.settings.draft.WorkingDirs = slices.Clone(m.config.WorkingDirs)
}

func (m *model) openPicker() tea.Cmd {
	m.picker = &directoryPicker{}
	return m.browseTo(m.settings.draft.Base)
}

func (m *model) browseTo(path string) tea.Cmd {
	p := m.picker
	p.path, p.dirs, p.cursor, p.top, p.err, p.loading = path, nil, 0, 0, nil, true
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
		kind, path := entry.kind, entry.path
		switch kind {
		case pickerFolder:
			return m.browseTo(path)
		case pickerUse:
			if key != "enter" || p.err != nil || p.loading {
				return nil
			}
			s := m.settings
			s.draft.WorkingDirs = append(s.draft.WorkingDirs, path)
			s.cursor, s.err = len(s.draft.WorkingDirs), nil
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
		s.cursor = moveCursor(key, s.cursor, dirs+settingsActions, m.settingsPage())
	}
	return nil
}

func (m *model) saveSettings() tea.Cmd {
	s := m.settings
	before, next := m.config, s.draft
	directoryChanged := !slices.Equal(before.WorkingDirs, next.WorkingDirs)
	s.saving, s.err = true, nil
	path := m.configPath
	return func() tea.Msg {
		if directoryChanged {
			lock, err := filesystem.LockBatch(before.Layout().Temp())
			if err != nil {
				return settingsSaved{err: err}
			}
			defer lock.Close()
			for _, dir := range next.WorkingDirs {
				if !slices.Contains(before.WorkingDirs, dir) {
					if err := scanner.CheckDirectory(dir); err != nil {
						return settingsSaved{err: fmt.Errorf("%s: %w", dir, err)}
					}
				}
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
	if msg.next.Language != m.config.Language {
		m.setLanguage(msg.next.Language)
	}
	m.config, m.settings = msg.next, nil
	m.notify("status.settings_saved")
	return m.syncDirectories()
}

func (m *model) pickerPage() int   { return max(1, m.modalPage()-2) }
func (m *model) settingsPage() int { return max(1, m.modalPage()-2) }

func (m *model) settingsLines(width int) []string {
	s := m.settings
	dirs := s.draft.WorkingDirs
	top := windowTop(s.top, s.cursor, m.settingsPage())
	var lines []string
	for i := top; i < min(len(dirs)+settingsActions, top+m.settingsPage()); i++ {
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
