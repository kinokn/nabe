package tui

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/media"

	tea "github.com/charmbracelet/bubbletea"
)

type cleanupItem struct {
	path      string
	stamp     filesystem.Stamp
	scan      filesystem.DirectorySnapshot
	keep      bool
	attempted bool
	err       error
}

type cleanupDraft struct {
	items             []cleanupItem
	cursor, top, page int
	detail            bool
	scroll            int
	pending           []cleanupItem
	input             []rune
	running           <-chan cleanupFinished
	result            bool
}

type cleanupFinished struct {
	items []cleanupItem
	err   error
}

var errUnconfirmed = errors.New("file version no longer confirmed")

func (m *model) openCleanup() {
	if len(m.selected) == 0 {
		m.notify("cleanup.empty")
		return
	}
	d := &cleanupDraft{}
	for path, stamp := range m.selected {
		f := m.files[path]
		item := cleanupItem{path: path, stamp: stamp}
		if dir := m.directories[f.Directory]; dir != nil && f.Confirmed {
			item.scan = dir.DirectorySnapshot
		}
		d.items = append(d.items, item)
	}
	slices.SortFunc(d.items, func(a, b cleanupItem) int {
		if byDir := strings.Compare(filepath.Dir(a.path), filepath.Dir(b.path)); byDir != 0 {
			return byDir
		}
		return strings.Compare(a.path, b.path)
	})
	m.cleanup = d
}

func (m *model) cleanupAvailable(item cleanupItem) bool {
	f := m.files[item.path]
	return item.scan.Root != "" && item.scan.Root == f.Directory && f.Confirmed &&
		item.stamp.Identity != "" && f.Stamp == item.stamp &&
		m.selected[item.path] == item.stamp && media.KindOf(item.path) != ""
}

func (m *model) cleanupKey(msg tea.KeyMsg) tea.Cmd {
	d := m.cleanup
	key := msg.String()
	back := key == "esc" || key == "ctrl+c"
	switch {
	case d.pending != nil:
		switch msg.Type {
		case tea.KeyEsc, tea.KeyCtrlC:
			d.pending, d.input = nil, nil
		case tea.KeyEnter:
			if string(d.input) != "DELETE" {
				m.notify("cleanup.mismatch")
				return nil
			}
			return m.startCleanup()
		case tea.KeyBackspace, tea.KeyCtrlH:
			if len(d.input) > 0 {
				d.input = d.input[:len(d.input)-1]
			}
		case tea.KeyCtrlU:
			d.input = nil
		case tea.KeySpace:
			d.input = append(d.input, ' ')
		case tea.KeyRunes:
			d.input = append(d.input, msg.Runes...)
		}
		return nil
	case d.detail:
		if back {
			d.detail = false
		} else {
			page := m.height - 4
			d.scroll = moveCursor(key, d.scroll, len(m.cleanupDetails())-page+1, page)
		}
	case back || d.result && key == "e":
		m.cleanup = nil
		if d.result {
			var roots []string
			for _, item := range d.items {
				if !slices.Contains(roots, item.scan.Root) {
					roots = append(roots, item.scan.Root)
				}
			}
			return m.syncDirectories(roots, nil)
		}
	case msg.Type == tea.KeyEnter:
		d.detail, d.scroll = true, 0
	case !d.result && key == " ":
		item := &d.items[d.cursor]
		if m.cleanupAvailable(*item) {
			item.keep = !item.keep
		}
	case !d.result && msg.Type == tea.KeyDelete:
		for _, item := range d.items {
			if !item.keep && m.cleanupAvailable(item) {
				d.pending = append(d.pending, item)
			}
		}
	default:
		d.cursor = moveCursor(key, d.cursor, len(d.items), max(1, d.page))
	}
	return nil
}

func (m *model) startCleanup() tea.Cmd {
	d := m.cleanup
	items := d.pending
	d.pending, d.input = nil, nil
	// A scan may have withdrawn confirmation while the user was typing.
	// Never substitute a new version or add a newly confirmed file.
	for i, item := range items {
		if !m.cleanupAvailable(item) {
			items[i].err = errUnconfirmed
		}
	}
	temp := config.Layout(m.config.Base).Temp()
	done := make(chan cleanupFinished, 1)
	d.running = done
	go func() {
		defer close(done)
		lock, err := filesystem.LockBatch(temp)
		if err != nil {
			done <- cleanupFinished{err: err}
			return
		}
		for i := range items {
			item := &items[i]
			if item.err == nil {
				item.attempted, item.err = item.scan.DeleteFile(item.path, item.stamp)
			}
		}
		lock.Close()
		done <- cleanupFinished{items: items}
	}()
	return func() tea.Msg { return <-done }
}

func (m *model) finishCleanup(msg cleanupFinished) {
	d := m.cleanup
	d.running = nil
	if msg.err != nil {
		m.notify("cleanup.lock", msg.err)
		return
	}
	m.cleanup = &cleanupDraft{items: msg.items, result: true}
}
