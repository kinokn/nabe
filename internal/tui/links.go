package tui

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type linkTarget struct {
	path, identity string
}

type linkDialog struct {
	path    string
	stamp   filesystem.Stamp
	targets []linkTarget
	cursor  int
	search  textinput.Model
	inspect bool
	scroll  int
}

func linkable(f media.File) bool {
	return f.Confirmed && f.Stamp.Identity != "" && utf8.ValidString(f.Path)
}

func (m *model) openLinks() {
	n := m.current()
	if n == nil || n.fileKey == "" {
		return
	}
	f := m.files[n.fileKey]
	if !linkable(f) {
		m.notify("link.unavailable")
		return
	}
	m.status = ""
	d := &linkDialog{path: f.Path, stamp: f.Stamp, search: textinput.New()}
	d.search.Prompt = "/ "
	resizeInput(&d.search, m.width-2)
	d.search.Placeholder = m.text("search.placeholder")
	m.linking = d
	m.findTargets()
}

func (m *model) findTargets() {
	d := m.linking
	d.targets = nil
	query := strings.ToLower(d.search.Value())
	for path, f := range m.files {
		if media.KindOf(path) == media.Video && linkable(f) && f.Stamp.Identity != d.stamp.Identity && strings.Contains(strings.ToLower(path), query) {
			d.targets = append(d.targets, linkTarget{path, f.Stamp.LinkID()})
		}
	}
	slices.SortFunc(d.targets, func(a, b linkTarget) int { return strings.Compare(a.path, b.path) })
	d.cursor = 0
	if link, ok := m.config.Links.For(m.files[d.path]); ok {
		if i := slices.Index(d.targets, linkTarget{link.Target, link.TargetIdentity}); i >= 0 {
			d.cursor = i
		}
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
	if d.inspect {
		if key == "tab" || key == "esc" {
			d.inspect = false
			return nil
		}
		page := max(1, m.height-4)
		d.scroll = moveCursor(key, d.scroll, len(m.linkPaths())-page+1, page)
		return nil
	}
	switch key {
	case "tab":
		d.inspect = true
		d.scroll = 0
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
			if file := m.files[target.path]; !file.Confirmed || file.Stamp.LinkID() != target.identity {
				m.notify("link.unavailable")
				return nil
			}
			next.Links[d.path] = workspace.Override{Identity: f.Stamp.LinkID(), Target: target.path, TargetIdentity: target.identity}
		case "u":
			next.Links[d.path] = workspace.Override{Identity: f.Stamp.LinkID()}
		case "r":
			delete(next.Links, d.path)
		}
		if maps.Equal(next.Links, m.config.Links) {
			m.linking = nil
			return nil
		}
		return m.save(next)
	default:
		d.cursor = moveCursor(key, d.cursor, len(d.targets), max(1, m.height-9))
	}
	return nil
}

func (m *model) currentLinks() (string, []string) {
	path := m.linking.path
	if link, ok := m.config.Links.For(m.files[path]); ok {
		if link.Target == "" {
			return "link.detached", nil
		}
		target := m.files[link.Target]
		if !link.Matches(target) || !target.Confirmed {
			return "link.inactive", []string{link.Target}
		}
		return "link.manual", []string{link.Target}
	}
	if media.KindOf(path) == media.XML {
		return "link.auto", m.links.Videos[path]
	}
	return "link.auto", m.links.Inputs[path]
}

func (m *model) linkPaths() []string {
	d := m.linking
	state, paths := m.currentLinks()
	lines := []string{m.heading(m.text("link.file"), true)}
	lines = append(lines, wrap(safe(d.path), m.width-2)...)
	lines = append(lines, "", m.heading(m.text("link.current")+m.text(state), true))
	for _, path := range paths {
		lines = append(lines, wrap(safe(path), m.width-2)...)
	}
	if len(d.targets) > 0 {
		lines = append(lines, "", m.heading(m.text("link.target"), true))
		lines = append(lines, wrap(safe(d.targets[d.cursor].path), m.width-2)...)
	}
	return lines
}

func (m *model) linkView() string {
	d := m.linking
	width := m.width - 2
	head := []string{m.title(m.text("link.title"), "")}
	if d.inspect {
		lines := m.linkPaths()
		top := min(d.scroll, max(0, len(lines)-(m.height-4)))
		return m.frame(head, lines[top:], m.keys(m.text("footer.back")))
	}
	direction := m.text("link.output")
	if media.KindOf(d.path) == media.XML {
		direction = m.text("link.xml")
	}
	file := m.text("link.file")
	state, paths := m.currentLinks()
	current := m.text("link.current") + m.text(state)
	if len(paths) == 0 && state == "link.auto" {
		current += " · —"
	}
	if len(paths) > 0 {
		if len(paths) > 1 {
			current += fmt.Sprintf(" (+%d)", len(paths)-1)
		}
		current += " · " + middle(safe(paths[0]), width-ansi.StringWidth(current)-3)
	}
	head = append(head, m.heading(direction, true), file+middle(safe(d.path), width-ansi.StringWidth(file)), current)
	keys := m.keys(m.text("link.keys"))
	if d.search.Focused() {
		keys = m.keys(m.text("search.keys"))
	}
	foot := m.dialogFooter("", keys)
	lines := []string{d.search.View()}
	page := m.height - len(head) - len(foot) - 3
	top := windowTop(0, d.cursor, page)
	for i := top; i < min(len(d.targets), top+page); i++ {
		target := d.targets[i]
		f := m.files[target.path]
		label := m.listPath(target.path)
		meta := formatSize(f.Stamp.Size, true)
		if f.Media != nil && f.Media.Video().Codec != "" {
			meta = codecName(f.Media.Video().Codec) + " · " + meta
		}
		if !f.Confirmed || f.Stamp.LinkID() != target.identity {
			meta = m.text("detail.unconfirmed")
			label = middle(label, width-4-ansi.StringWidth(meta))
		} else if ansi.StringWidth(label+meta)+4 > width {
			meta = ""
		}
		line := columns(middle(label, width-2), meta, width-2)
		lines = append(lines, m.menuLine(i == d.cursor && !d.search.Focused(), line))
	}
	if len(d.targets) == 0 {
		lines = append(lines, m.text("ui.no_files"))
	}
	return m.frame(head, lines, foot)
}

// A manual cross-directory assignment creates a reference in the target
// group. Reveal that row even when its ancestors were previously collapsed.
func (m *model) revealLink(path string) {
	target := m.config.Links[path].Target
	remote := target != "" && filepath.Dir(path) != filepath.Dir(target)
	var find func(*node) *node
	find = func(n *node) *node {
		if n.fileKey == path && (n.path != path) == remote {
			return n
		}
		for _, child := range n.children {
			if row := find(child); row != nil {
				return row
			}
		}
		return nil
	}
	row := find(m.tree)
	if row == nil || !row.matched && !m.showAll {
		return
	}
	for parent := row.parent; parent != nil; parent = parent.parent {
		if m.query() != "" {
			delete(m.searchCollapsed, parent.path)
		} else {
			m.expanded[parent.path] = true
		}
	}
	m.refreshRows()
	m.selectPath(row.path)
}
