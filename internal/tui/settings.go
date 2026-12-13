package tui

import (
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
	dirs     []string
	language string
	cursor   int
	err      error
}

type directoryPicker struct {
	path    string
	dirs    []string
	cursor  int
	loading bool
	input   textinput.Model
	err     error
}

type foldersMsg struct {
	picker *directoryPicker
	dirs   []string
	err    error
}

// A new picker identifies this read even when the user returns to the
// same path before an earlier read completes.
func (m *model) browseTo(path string) tea.Cmd {
	picker := &directoryPicker{path: path, loading: true}
	m.picker = picker
	if parent := filepath.Dir(path); parent != path {
		picker.dirs = []string{parent}
	}
	return func() tea.Msg {
		result := foldersMsg{picker: picker}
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
	m.settings = &settingsDialog{dirs: slices.Clone(m.config.WorkingDirs), language: m.config.Language}
}

func (m *model) pickerKey(msg tea.KeyMsg) tea.Cmd {
	p, key := m.picker, msg.String()
	if p.input.Focused() {
		switch key {
		case "esc":
			p.input.Blur()
		case "enter":
			value := p.input.Value()
			if value == "" {
				return nil
			}
			path, err := filepath.Abs(config.Layout(m.config.Base).Path(value))
			if err != nil {
				p.err = err
				return nil
			}
			p.input.Blur()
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
		if p.cursor > 0 {
			return m.browseTo(p.dirs[p.cursor-1])
		}
		if key == "enter" && p.err == nil && !p.loading {
			if m.settings == nil {
				next := m.config
				next.WorkingDirs = append(slices.Clone(next.WorkingDirs), p.path)
				m.picker = nil
				return m.save(next)
			}
			s := m.settings
			s.dirs = append(s.dirs, p.path)
			s.cursor, s.err = len(s.dirs), nil
			m.picker = nil
		}
	default:
		p.cursor = moveCursor(key, p.cursor, len(p.dirs)+1, m.dialogPage())
	}
	return nil
}

func (m *model) settingsKey(msg tea.KeyMsg) tea.Cmd {
	s, key := m.settings, msg.String()

	if key == "esc" || key == "q" || key == "ctrl+c" {
		m.settings = nil
		if key == "ctrl+c" {
			return tea.Quit
		}
		return nil
	}
	dirs := len(s.dirs)
	switch key {
	case "a":
		return m.browseTo(m.config.Base)
	case "delete", "backspace":
		if s.cursor < dirs {
			s.dirs = slices.Delete(s.dirs, s.cursor, s.cursor+1)
			s.err = nil
		}
	case "enter", " ", "left", "right", "h", "l":
		change := key == "enter" || key == " "
		switch s.cursor - dirs {
		case setAddDirectory:
			if change {
				return m.browseTo(m.config.Base)
			}
		case setLanguage:
			if s.language == "en" {
				s.language = "zh"
			} else {
				s.language = "en"
			}
		case setDependencies:
			if change && m.dependencyManager != nil && m.cancelDependencies == nil {
				m.setup = &setupModel{}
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
	if s.language == m.config.Language && slices.Equal(s.dirs, m.config.WorkingDirs) {
		m.settings = nil
		return nil
	}
	next := m.config
	next.WorkingDirs, next.Language = s.dirs, s.language
	return m.save(next)
}

func (m *model) save(next config.Settings) tea.Cmd {
	before := m.config
	m.saving = true
	return func() tea.Msg {
		saved, err := config.Save(before, next)
		return settingsSaved{next: saved, err: err}
	}
}

func (m *model) onSettingsSaved(msg settingsSaved) tea.Cmd {
	m.saving = false
	if msg.err != nil {
		if m.settings != nil {
			m.settings.err = msg.err
		} else {
			m.status = msg.err.Error()
		}
		return nil
	}
	if msg.next.Language != m.config.Language {
		m.setLanguage(msg.next.Language)
	}
	dirsChanged := !slices.Equal(msg.next.WorkingDirs, m.config.WorkingDirs)
	linksChanged, filterChanged := m.linking != nil, m.editor != nil
	m.config, m.settings, m.editor, m.linking = msg.next, nil, nil, nil
	m.notify("status.settings_saved")
	if dirsChanged {
		return m.syncDirectories()
	}
	if linksChanged {
		m.rebuildTree()
	} else if filterChanged {
		m.applyFilter()
	}
	return nil
}

func (m *model) dialogPage() int { return max(1, m.treePage()-2) }

func (m *model) settingsLines(width int) []string {
	s := m.settings
	dirs := s.dirs
	page := m.dialogPage()
	top := windowTop(0, s.cursor, page)
	var lines []string
	for i := top; i < min(len(dirs)+settingsActions, top+page); i++ {
		switch i - len(dirs) {
		case setAddDirectory:
			lines = append(lines, m.menuLine(i == s.cursor, m.text("settings.add_directory")))
		case setLanguage:
			language := "English"
			if s.language == "zh" {
				language = "简体中文"
			}
			lines = append(lines, m.menuLine(i == s.cursor, columns(m.text("settings.language"), language, width-2)))
		case setDependencies:
			label := m.text("setup.title")
			if m.cancelDependencies != nil {
				label = m.text("status.checking_dependencies")
			}
			lines = append(lines, m.menuLine(i == s.cursor, label))
		case setSave:
			lines = append(lines, m.menuLine(i == s.cursor, m.text("settings.save")))
		default:
			lines = append(lines, m.menuLine(i == s.cursor, tail(safe(dirs[i]), width-2)))
		}
	}
	if s.err != nil {
		lines = append(lines, clip(safe(s.err.Error()), width))
	}

	return lines
}

func (m *model) pickerLines(width int) []string {
	p := m.picker
	lines := []string{m.skin.Muted.Render(tail(safe(p.path), width))}
	if p.input.Focused() {
		return append(lines, p.input.View())
	}
	page := m.dialogPage()
	top := windowTop(0, p.cursor, page)
	for i := top; i < min(len(p.dirs)+1, top+page); i++ {
		label := m.text("picker.use")
		if i > 0 {
			path := p.dirs[i-1]
			if path == filepath.Dir(p.path) {
				label = m.text("picker.parent")
			} else {
				label = safe(filepath.Base(path)) + string(os.PathSeparator)
			}
		}
		lines = append(lines, m.menuLine(i == p.cursor, label))
	}
	if p.loading {
		lines = append(lines, m.text("picker.loading"))
	}
	if p.err != nil {
		lines = append(lines, clip(safe(p.err.Error()), width))
	}
	return lines
}
