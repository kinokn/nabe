package tui

import (
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

type linkDialog struct {
	path    string
	stamp   filesystem.Stamp
	targets []string
	cursor  int
	search  textinput.Model
}

func (m *model) openLinks() {
	n := m.current()
	if n == nil || n.fileKey == "" {
		return
	}
	f := m.files[n.fileKey]
	if !f.Confirmed || !utf8.ValidString(f.Path) {
		m.notify("link.unavailable")
		return
	}
	m.status = ""
	d := &linkDialog{path: f.Path, stamp: f.Stamp, search: textinput.New()}
	d.search.Prompt = "/ "
	d.search.Width = max(1, m.width-8)
	d.search.Placeholder = m.text("search.placeholder")
	m.linking = d
	m.findTargets()
}

func (m *model) findTargets() {
	d := m.linking
	d.targets = nil
	query := strings.ToLower(d.search.Value())
	for path, f := range m.files {
		if media.KindOf(path) == media.Video && f.Confirmed && f.Stamp.Identity != d.stamp.Identity && utf8.ValidString(path) && strings.Contains(strings.ToLower(path), query) {
			d.targets = append(d.targets, path)
		}
	}
	slices.Sort(d.targets)
	d.cursor = 0
	if i := slices.Index(d.targets, m.config.Links[d.path]); i >= 0 {
		d.cursor = i
	}
}

func (m *model) updateLinkSearch(msg tea.Msg) tea.Cmd {
	d := m.linking
	before := d.search.Value()
	var cmd tea.Cmd
	d.search, cmd = d.search.Update(msg)
	if d.search.Value() != before {
		m.findTargets()
	}
	return cmd
}

func (m *model) linkKey(msg tea.KeyMsg) tea.Cmd {
	d, key := m.linking, msg.String()
	if d.search.Focused() {
		if key == "enter" || key == "esc" {
			d.search.Blur()
			return nil
		}
		return m.updateLinkSearch(msg)
	}
	switch key {
	case "esc", "ctrl+c":
		m.linking = nil
	case "/":
		return d.search.Focus()
	case "enter", "u", "r":
		f := m.files[d.path]
		if !f.Confirmed || f.Stamp != d.stamp {
			m.notify("link.unavailable")
			return nil
		}
		next := m.config
		next.Links = maps.Clone(next.Links)
		if next.Links == nil {
			next.Links = workspace.Overrides{}
		}
		switch key {
		case "enter":
			if len(d.targets) == 0 {
				return nil
			}
			target := d.targets[d.cursor]
			if !m.files[target].Confirmed || m.files[target].Stamp.Identity == f.Stamp.Identity {
				m.notify("link.unavailable")
				return nil
			}
			next.Links[d.path] = target
		case "u":
			next.Links[d.path] = ""
		case "r":
			delete(next.Links, d.path)
		}
		if maps.Equal(next.Links, m.config.Links) {
			m.linking = nil
			return nil
		}
		return m.save(next)
	default:
		d.cursor = moveCursor(key, d.cursor, len(d.targets), m.dialogPage())
	}
	return nil
}

func (m *model) linkLines(width int) (string, []string) {
	d := m.linking
	title := m.text("link.output")
	if media.KindOf(d.path) == media.XML {
		title = m.text("link.xml")
	}
	lines := []string{tail(safe(d.path), width), d.search.View()}
	page := m.dialogPage()
	top := windowTop(0, d.cursor, page)
	for i := top; i < min(len(d.targets), top+page); i++ {
		path := d.targets[i]
		mark := ""
		if path == m.config.Links[d.path] {
			mark = "* "
		}
		lines = append(lines, m.menuLine(i == d.cursor, mark+tail(safe(path), width-2-len(mark))))
	}
	if len(d.targets) == 0 {
		lines = append(lines, m.text("ui.no_files"))
	}
	return title, lines
}
