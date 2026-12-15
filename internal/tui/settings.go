package tui

import (
	"os"
	"path/filepath"
	"slices"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/media"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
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
		resizeInput(&p.input, m.width-2)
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
			if m.exporting != nil {
				f := m.exporting.form
				f.draft.Export.Directory = p.path
				m.picker = nil
				return nil
			}
			if m.settings == nil {
				next := m.config
				next.WorkingDirs = append(slices.Clone(next.WorkingDirs), p.path)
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
			m.notify("settings.failed", msg.err.Error())
		}
		return nil
	}
	if m.exporting != nil {
		// Registration needs the saved version. Rebuild the workspace on return.
		m.config = msg.next
		return m.startProcessing()
	}
	if msg.next.Language != m.config.Language {
		m.setLanguage(msg.next.Language)
	}
	dirsChanged := !slices.Equal(msg.next.WorkingDirs, m.config.WorkingDirs)
	link, filterChanged := m.linking, m.editor != nil
	m.picker = nil
	m.config, m.settings, m.editor, m.linking = msg.next, nil, nil, nil
	m.notify("status.settings_saved")
	if dirsChanged {
		return m.syncDirectories(nil, nil)
	}
	if link != nil {
		m.rebuildTree()
		m.revealLink(link.path)
		override, manual := m.config.Links[link.path]
		switch {
		case !manual:
			m.notify("link.restored")
		case override.Target == "":
			m.notify("link.detached")
		default:
			key := "link.source_set"
			if media.KindOf(link.path) == media.XML {
				key = "link.video_set"
			}
			m.notify(key, filepath.Base(link.path), filepath.Base(override.Target))
		}
	} else if filterChanged {
		m.applyFilter()
	}
	return nil
}

func (m *model) dialogPage() int { return max(1, m.height-8) }

func (m *model) settingsLines(width, page int) []string {
	s := m.settings
	dirs := s.dirs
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

	return lines
}

func (m *model) pickerLines(width, page int) []string {
	p := m.picker
	var lines []string
	if p.input.Focused() {
		return append(lines, p.input.View())
	}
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
		lines = append(lines, m.menuLine(i == p.cursor, fit(label, width-2)))
	}
	return lines
}

func (m *model) settingsView() string {
	width := m.width - 2
	if p := m.picker; p != nil {
		label := m.text("detail.path") + ": "
		title := m.text("picker.title")
		if m.exporting != nil {
			title = m.text("export.directory")
		}
		head := []string{m.title(title, ""), label + middle(safe(p.path), width-ansi.StringWidth(label))}
		hint := m.text("picker.hint")
		if p.input.Focused() {
			hint = m.text("picker.path_hint")
		}
		status := ""
		if p.loading {
			status = m.text("picker.loading")
		}
		if p.err != nil {
			status = m.text("picker.failed", safe(p.err.Error()))
		}
		foot := m.dialogFooter(status, m.keys(hint))
		return m.frame(head, m.pickerLines(width, m.height-len(foot)-4), foot)
	}
	head := []string{m.title(m.text("settings.title"), "")}
	status := ""
	if m.settings.err != nil {
		status = m.text("settings.failed", safe(m.settings.err.Error()))
	}
	foot := m.dialogFooter(status, m.keys(m.text("settings.directory_keys")))
	return m.frame(head, m.settingsLines(width, m.height-len(foot)-3), foot)
}
