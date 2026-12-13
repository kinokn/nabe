package tui

import (
	"context"
	"maps"
	"slices"

	"nabe/internal/deps"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"

	tea "github.com/charmbracelet/bubbletea"
)

type exportDraft struct {
	request                          export.Request
	links                            workspace.Links
	choices                          export.Decisions
	videos, xml                      []string
	preview                          export.Preview
	entries                          map[string]export.Entry
	plan                             *export.Plan
	pending                          *exportCheck
	registrationErr                  error
	review, save, conflicts, xmlList bool
	cursor, xmlCursor, top, option   int
	form                             *exportForm
	detail                           string
	line                             int
	batch                            bool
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
	return export.NewWorkspace(m.config.WorkingDirs, slices.Collect(maps.Values(m.files)), m.config.Settings, m.config.Links)
}

func (m *model) openExport() tea.Cmd {
	d := &exportDraft{links: m.links, choices: export.Decisions{}, option: -1}
	for _, path := range slices.Sorted(maps.Keys(m.selected)) {
		f := m.files[path]
		if !f.Confirmed || f.Stamp != m.selected[path] || m.matches[path] != workspace.Matched {
			m.notify("export.wait")
			return nil
		}
		if media.KindOf(path) == media.XML {
			d.xml = append(d.xml, path)
		} else {
			d.videos = append(d.videos, path)
		}
	}
	if len(d.videos) == 0 {
		m.notify("export.empty")
		return nil
	}
	d.request = export.Request{
		Workspace: m.exportWorkspace(), Selected: maps.Clone(m.selected), Excluded: map[string]bool{},
		Filter: m.filter, Settings: m.config.Settings,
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
	d.option = -1
	r := d.request
	preview := d.preview
	choices := d.choices
	roots := m.config.WorkingDirs
	if final {
		// Never use draft naming settings to rebuild the official associations.
		r.Excluded = maps.Clone(r.Excluded)
		r.Workspace = m.exportWorkspace()
	} else {
		d.entries = nil
		d.preview = export.Preview{}
	}
	return func() tea.Msg {
		defer cancel()
		msg := exportResult{check: check}
		if final {
			msg.plan, msg.err = r.Finalize(ctx, preview, probe.Path)
		} else {
			msg.preview, msg.err = r.Preview(ctx, choices)
		}
		if dir := r.Export.Directory; externalDirectory(dir, roots) {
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
	current := d.current()
	d.entries = make(map[string]export.Entry, len(d.videos))
	if msg.check.final {
		if d.conflicts {
			d.cursor = max(0, slices.Index(d.videos, current))
		}
		d.review = true
		d.conflicts = false
		d.plan = &msg.plan
		review := msg.plan.Review()
		for _, e := range review.Tasks {
			d.entries[e.Input.Path] = e
		}
		for _, e := range review.Skipped {
			d.entries[e.Input.Path] = e
		}
	} else {
		d.preview = msg.preview
		for _, e := range d.preview.Entries() {
			c := d.choices[e.Input]
			if c.Decision != "" && (c.Decision != e.Decision || e.Problem != nil) {
				c.Decision = ""
				c.Target = filesystem.OutputPath{}
				d.choices[e.Input] = c
			}
			if e.Problem == export.ErrOverwriteChanged {
				m.notify("export.changed")
			}
			d.entries[e.Input.Path] = e
		}
	}
	d.cursor = min(d.cursor, max(0, len(d.videoRows())-1))
}

func (d *exportDraft) videoRows() []string {
	if !d.conflicts {
		return d.videos
	}
	var rows []string
	for _, path := range d.videos {
		if len(d.entries[path].Conflicts) > 0 {
			rows = append(rows, path)
		}
	}
	return rows
}

func (d *exportDraft) current() string {
	if d.xmlList {
		return d.xml[d.xmlCursor]
	}
	rows := d.videoRows()
	if d.cursor >= len(rows) {
		return ""
	}
	return rows[d.cursor]
}

func (m *model) exportKey(msg tea.KeyMsg) tea.Cmd {
	d, key := m.exporting, msg.String()
	back := key == "esc" || key == "ctrl+c"
	switch {
	case d.pending != nil:
		if back {
			d.pending.cancel()
			if !d.pending.final {
				m.exporting = nil
			} else {
				d.pending = nil
			}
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
			return m.checkExport(false)
		default:
			m.exporting = nil
		}
		return nil
	}
	if d.option >= 0 {
		options := m.reviewOptions()
		switch key {
		case "tab":
			d.option = -1
		case " ", "enter":
			if d.option >= len(options) {
				return nil
			}
			if options[d.option] == "export.save" {
				d.save = !d.save
			} else {
				d.request.Export.AddToWorkspace = !d.request.Export.AddToWorkspace
				if d.request.Settings == m.config.Settings {
					d.save = false
				}
				// Registration is a post-batch preference, independent of media decisions.
				d.option = -1
				if d.plan == nil {
					return m.checkExport(false)
				}
			}
		default:
			d.option = moveCursor(key, d.option, len(m.optionLines()), max(1, m.height-5))
		}
		return nil
	}
	path := d.current()
	switch key {
	case "x":
		if len(d.xml) > 0 {
			d.xmlList = !d.xmlList
		} else {
			m.notify("export.no_xml")
		}
	case "enter":
		d.detail = path
		d.line = 0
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
	default:
		if d.xmlList {
			d.xmlCursor = moveCursor(key, d.xmlCursor, len(d.xml), m.exportPage())
			return nil
		}
		switch key {
		case "e":
			if d.entries != nil && d.plan == nil {
				return m.checkExport(true)
			}
		case "tab":
			if d.review {
				d.option = 0
			}
		case "v":
			if !d.review {
				d.conflicts = !d.conflicts
				d.cursor = max(0, slices.Index(d.videoRows(), path))
			}
		case "g", "o":
			if !d.review {
				d.form = &exportForm{output: key == "o", draft: d.request.Settings, beside: d.request.Export.Directory == ""}
			}
		case "b":
			if !d.review {
				if d.batchCounts()[0] == 0 {
					m.notify("export.no_conflicts")
					return nil
				}
				d.batch = true
				d.line = 0
			}
		case "r":
			if !d.review {
				return m.checkExport(false)
			}
		default:
			d.cursor = moveCursor(key, d.cursor, len(d.videoRows()), m.exportPage())
		}
	}
	return nil
}
