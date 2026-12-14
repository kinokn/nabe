package tui

import (
	"context"
	"maps"
	"slices"

	"nabe/internal/deps"
	"nabe/internal/encoder"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"

	tea "github.com/charmbracelet/bubbletea"
)

type exportDraft struct {
	request export.Request
	links   workspace.Links
	choices export.Decisions
	preview *export.Preview
	entries map[string]export.Entry
	counts  exportCounts
	plan    *export.Plan
	ready   []encoder.Result
	pending *exportCheck

	registrationErr            error
	register, save             bool
	review, conflicts, xmlList bool
	videos, filtered, xml      exportList
	option                     int
	form                       *exportForm
	detail                     string
	line, detailTop            int
	batch                      bool
}

type exportCounts struct {
	created, kept, replaced, skipped, excluded, omitted, unused int
	applicable, replaceable                                     int
}

type exportList struct {
	paths             []string
	cursor, top, page int
}

func (l *exportList) current() string {
	if len(l.paths) == 0 {
		return ""
	}
	return l.paths[l.cursor]
}

// Paths are in input order. If a conflict disappears, stay on its successor
// (or the last row) and keep the cursor at the same screen position.
func (l *exportList) focus(path string) {
	i, _ := slices.BinarySearch(l.paths, path)
	i = max(0, min(i, len(l.paths)-1))
	l.top = max(0, l.top+i-l.cursor)
	l.cursor = i
}

func (d *exportDraft) list() *exportList {
	if d.xmlList {
		return &d.xml
	}
	if d.conflicts && !d.review {
		return &d.filtered
	}
	return &d.videos
}

// A result belongs only to the check which started it. The workspace can
// continue scanning while the user edits, cancels or leaves the draft.
type exportCheck struct {
	cancel context.CancelFunc
	final  bool
}
type exportResult struct {
	check                *exportCheck
	preview              export.Preview
	plan                 export.Plan
	registrationErr, err error
}

func (m *model) exportWorkspace() export.Workspace {
	return export.NewWorkspace(m.config.WorkingDirs, slices.Collect(maps.Values(m.files)), m.config.MediaSettings(), m.config.Links)
}

func (m *model) openExport() tea.Cmd {
	d := &exportDraft{
		links: m.links, choices: export.Decisions{},
		register: m.config.Export.AddToWorkspace, option: -1,
	}
	for _, path := range slices.Sorted(maps.Keys(m.selected)) {
		f := m.files[path]
		if !f.Confirmed || f.Stamp != m.selected[path] || m.matches[path] != workspace.Matched {
			m.notify("export.wait")
			return nil
		}
		if media.KindOf(path) == media.XML {
			d.xml.paths = append(d.xml.paths, path)
		} else {
			d.videos.paths = append(d.videos.paths, path)
		}
	}
	if len(d.videos.paths) == 0 {
		m.notify("export.empty")
		return nil
	}
	d.request = export.Request{
		Workspace: m.exportWorkspace(), Selected: maps.Clone(m.selected), Excluded: map[string]bool{},
		Filter: m.filter, Settings: m.config.MediaSettings(),
	}
	m.exporting = d
	return m.checkExport(false)
}

func externalDirectory(path string, roots []string) bool {
	if path == "" {
		return false
	}
	for _, root := range roots {
		if filesystem.Contains(root, path) {
			return false
		}
	}
	return true
}

func (m *model) checkExport(final bool) tea.Cmd {
	d := m.exporting
	probe := m.dependencies[deps.FFprobe]
	if final && !probe.Ready {
		m.notify("export.probe")
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	check := &exportCheck{cancel, final}
	d.pending = check
	d.plan = nil
	d.ready = nil
	d.option = -1
	r := d.request
	preview := d.preview
	// Esc releases the UI immediately. A cancelled worker can still be reading.
	r.Excluded = maps.Clone(r.Excluded)
	var choices export.Decisions
	roots := m.config.WorkingDirs
	if final {
		// Never use draft naming settings to rebuild the official associations.
		r.Workspace = m.exportWorkspace()
	} else {
		choices = maps.Clone(d.choices)
		d.preview = nil
	}
	return func() tea.Msg {
		defer cancel()
		msg := exportResult{check: check}
		if final {
			msg.plan, msg.err = r.Finalize(ctx, *preview, probe.Path)
		} else {
			msg.preview, msg.err = r.Preview(ctx, choices)
		}
		if dir := r.Export.Directory; msg.err == nil && externalDirectory(dir, roots) {
			msg.registrationErr = filesystem.CheckDistinctDirectories(append(slices.Clone(roots), dir))
		}
		return msg
	}
}

func (m *model) onExport(msg exportResult) {
	d := m.exporting
	if d == nil || d.pending != msg.check {
		return
	}
	d.pending = nil
	if msg.err != nil {
		m.status = msg.err.Error()
		return
	}
	d.registrationErr = msg.registrationErr
	if msg.check.final {
		if current := d.list().current(); current != "" {
			d.videos.focus(current)
		}
		d.review = true
		d.plan = &msg.plan
		d.preview = nil
		review := msg.plan.Review()
		d.ready = encoder.PendingResults(review.Tasks)
		d.setEntries(append(review.Tasks, review.Skipped...))
		return
	}

	focus := m.focusedItem()
	previous := d.filtered.current()
	d.preview = &msg.preview
	d.setEntries(msg.preview.Entries())
	for input, c := range d.choices {
		if c.Decision == "" || d.request.Excluded[input.Path] {
			continue
		}
		e := d.entries[input.Path]
		if c.Decision != e.Decision || e.Problem != nil {
			c.Decision = ""
			c.Target = filesystem.OutputPath{}
			d.choices[input] = c
		}
		if e.Problem == export.ErrOverwriteChanged {
			m.notify("export.changed")
		}
	}
	if previous == "" {
		previous = d.videos.current()
	}
	d.filtered.focus(previous)
	m.focusItem(focus)
}

// Count once per accepted result. Moving the cursor only renders visible rows.
func (d *exportDraft) setEntries(entries []export.Entry) {
	d.entries = make(map[string]export.Entry, len(entries))
	if d.preview != nil {
		d.filtered.paths = d.filtered.paths[:0]
	}
	used := make(map[string]bool)
	counts := exportCounts{excluded: len(d.videos.paths) - len(entries)}
	for _, e := range entries {
		d.entries[e.Input.Path] = e
		if d.preview != nil && len(e.Conflicts) > 0 {
			d.filtered.paths = append(d.filtered.paths, e.Input.Path)
			if e.Problem == nil {
				counts.applicable++
			}
			if e.CanReplace() {
				counts.replaceable++
			}
		}
		switch {
		case e.Problem != nil || e.XMLProblem != nil || e.Decision == export.Skip:
			counts.skipped++
			continue
		case e.Decision == export.Create:
			counts.created++
		case e.Decision == export.KeepBoth:
			counts.kept++
		case e.Decision == export.Replace:
			counts.replaced++
		}
		for _, stream := range e.Streams {
			if stream.Action == "omit" {
				counts.omitted++
			}
		}
		if xml := usedXML(e); xml != "" {
			used[xml] = true
		}
	}
	for _, path := range d.xml.paths {
		if !d.request.Excluded[path] && !used[path] {
			counts.unused++
		}
	}
	d.counts = counts
}

func (m *model) exportKey(msg tea.KeyMsg) tea.Cmd {
	d, key := m.exporting, msg.String()
	back := key == "esc" || key == "ctrl+c"
	switch {
	case d.pending != nil:
		if back {
			d.pending.cancel()
			d.pending = nil
		}
		return nil
	case d.preview == nil && d.plan == nil:
		if key == "r" {
			return m.checkExport(false)
		}
		if back {
			m.exporting = nil
		}
		return nil
	case d.form != nil:
		return m.exportFormKey(msg)
	case d.batch:
		return m.batchKey(key)
	case d.detail != "":
		return m.itemKey(key)
	case back:
		switch {
		case d.option >= 0:
			d.option = -1
		case d.xmlList:
			d.xmlList = false
		case d.review:
			d.review = false
			if d.conflicts {
				d.filtered.focus(d.videos.current())
			}
			if d.preview != nil {
				return nil
			}
			return m.checkExport(false)
		default:
			m.exporting = nil
		}
		return nil
	}
	if d.option >= 0 {
		m.optionKey(key)
		return nil
	}
	list := d.list()
	path := list.current()
	switch key {
	case "x":
		if len(d.xml.paths) > 0 {
			d.xmlList = !d.xmlList
		} else {
			m.notify("export.no_xml")
		}
	case "enter":
		d.detail = path
		d.line, d.detailTop = 0, 0
		if path != "" && !d.review && !d.xmlList {
			for i, line := range m.itemLines() {
				if line.field != "" {
					d.line = i
					break
				}
			}
		}
	case " ":
		if path == "" {
			return nil
		}
		if d.request.Excluded[path] {
			delete(d.request.Excluded, path)
		} else {
			d.request.Excluded[path] = true
			// A check mark restored later must never restore overwrite approval.
			id := export.Selection{Path: path, Stamp: d.request.Selected[path]}
			if c, ok := d.choices[id]; ok && c.Decision == export.Replace {
				c.Decision = ""
				c.Target = filesystem.OutputPath{}
				d.choices[id] = c
			}
		}
		return m.checkExport(false)
	}
	if !d.xmlList {
		switch key {
		case "f5":
			if msg.Type == tea.KeyF5 && d.review && len(d.ready) > 0 {
				if d.save {
					next := m.config
					next.Encoding, next.Export.Options = d.request.Encoding, d.request.Export
					next.Export.AddToWorkspace = d.register
					return m.save(next)
				}
				return m.startProcessing()
			}
		case "e":
			if d.preview != nil {
				return m.checkExport(true)
			}
		case "tab":
			if d.review {
				d.option = 0
			}
		}
		if !d.review {
			switch key {
			case "v":
				d.conflicts = !d.conflicts
				if d.conflicts {
					d.filtered.focus(path)
				}
			case "g", "o":
				d.form = &exportForm{
					output: key == "o", draft: d.request.Settings,
					register: d.register, beside: d.request.Export.Directory == "",
				}
				return nil
			case "b":
				if d.counts.applicable == 0 {
					m.notify("export.no_conflicts")
					return nil
				}
				d.batch = true
				d.line = 0
			case "r":
				return m.checkExport(false)
			}
		}
	}
	list.cursor = moveCursor(key, list.cursor, len(list.paths), max(1, list.page))
	if list == &d.filtered && list.current() != path {
		d.videos.focus(list.current())
	}
	return nil
}

func (m *model) optionKey(key string) {
	d := m.exporting
	options := m.reviewOptions()
	switch key {
	case "tab":
		d.option = -1
	case " ", "enter":
		if d.option >= len(options) {
			return
		}
		if options[d.option] == "export.save" {
			d.save = !d.save
		} else {
			d.register = !d.register
			if !m.defaultsChanged() {
				d.save = false
			}
			d.option = len(m.reviewOptions()) - 1
		}
	default:
		d.option = moveCursor(key, d.option, len(m.optionLines()), max(1, m.height-5))
	}
}
