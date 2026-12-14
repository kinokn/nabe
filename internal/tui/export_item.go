package tui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"nabe/internal/export"
	"nabe/internal/media"

	tea "github.com/charmbracelet/bubbletea"
)

var conflictActions = []export.Decision{export.Skip, export.KeepBoth, export.Replace}

func (m *model) batchKey(key string) tea.Cmd {
	d := m.exporting
	switch key {
	case "esc", "ctrl+c":
		d.batch = false
	case "enter":
		action := conflictActions[d.line]
		for _, e := range d.entries {
			if len(e.Conflicts) == 0 || e.Problem != nil || action == export.Replace && !e.CanReplace() {
				continue
			}
			c := d.choices[e.Input]
			c.Decision, c.Target = action, e.Output
			d.choices[e.Input] = c
		}
		d.batch = false
		return m.checkExport(false)
	default:
		n := len(conflictActions)
		if d.counts.replaceable == 0 {
			n--
		}
		d.line = moveCursor(key, d.line, n, 1)
	}
	return nil
}

func (m *model) batchView() string {
	d := m.exporting
	counts := [...]int{d.counts.applicable, d.counts.applicable, d.counts.replaceable}
	var lines []string
	for i, action := range conflictActions {
		if counts[i] == 0 {
			continue
		}
		lines = append(lines, m.menuLine(i == d.line, columns(m.text("export."+string(action)), m.text("export.applies", counts[i]), m.width-4)))
	}
	if counts[0] > counts[2] {
		lines = append(lines, "", m.text("export.cannot", counts[0]-counts[2]))
	}
	hint := ""
	if d.line == 2 {
		hint = m.text("export.overwrites", counts[2])
	}
	return m.frame([]string{m.title(m.text("export.batch"), "")}, lines, m.dialogFooter(hint, m.keys(m.exportKeys())))
}

type itemLine struct {
	text, field, value string
	index              int
}

func (m *model) itemLines() []itemLine {
	d := m.exporting
	path := d.detail
	e := d.entries[path]
	c := d.choices[e.Input]
	w := m.width - 4
	var lines []itemLine
	add := func(text string) {
		for _, part := range wrap(safe(text), w) {
			lines = append(lines, itemLine{text: part})
		}
	}
	add(path)
	if media.KindOf(path) == media.XML {
		add(FormatSize(d.request.Selected[path].Size))
		if d.request.Excluded[path] {
			add(m.text("export.excluded"))
		}
		add(m.text("detail.videos"))
		for _, video := range d.links.Videos[path] {
			label := video
			if usedXML(d.entries[video]) == path {
				label += " · " + m.text("export.used")
			}
			add(label)
		}
		if len(d.links.Videos[path]) == 0 {
			add(m.text("export.unlinked"))
		}
		return lines
	}
	if d.request.Excluded[path] {
		add(m.text("export.excluded"))
		return lines
	}
	if e.Output.Path != "" {
		if d.plan != nil && e.Decision == export.Skip {
			add(m.text("export.skipped_target") + " " + e.Output.Path)
		} else {
			add("→ " + e.Output.Path)
		}
	}
	edit := !d.review
	if e.Problem == export.ErrAmbiguousXML {
		add(m.text("export.skipped_xml"))
	} else if e.Problem == export.ErrOverwriteChanged {
		add(m.text("export.changed"))
	} else if e.Problem != nil {
		add(m.text("export.error") + " · " + e.Problem.Error())
	}
	if len(e.Conflicts) > 0 {
		for _, reason := range e.Conflicts {
			add(m.text("export." + string(reason)))
		}
		if e.Output.Exists && e.Output.Stamp.Identity != "" {
			stamp := e.Output.Stamp
			add(FormatSize(stamp.Size) + " · " + time.Unix(0, stamp.MTime).Format("2006-01-02 15:04"))
		}
		if edit && !e.CanReplace() {
			add(m.text("export.no_replace"))
		}
	}
	action := m.text("export." + string(e.Decision))
	if edit && len(e.Conflicts) > 0 && e.Problem == nil {
		lines = append(lines, itemLine{text: m.text("export.action") + "   ‹ " + action + " ›", field: "action"})
	} else {
		add(m.text("export.action") + "   " + action)
	}
	if e.Estimated != "" {
		add(m.text("export.estimate") + " " + e.Estimated)
	}
	if edit {
		selectable := false
		section := m.text("filter.danmaku")
		if e.XMLProblem != nil {
			section += " · " + m.xmlProblem(e)
		}
		add(section)
		for _, xml := range d.links.XML[path] {
			stamp, ok := d.request.Selected[xml]
			if !ok || d.request.Excluded[xml] {
				continue
			}
			if stamp.Identity == e.Input.Stamp.Identity {
				add(m.text("export.invalid_xml") + " " + xml)
				continue
			}
			selectable = true
			relation := m.text("link.auto")
			if _, manual := m.config.Links.For(media.File{Path: xml, Stamp: stamp}); manual {
				relation = m.text("link.manual")
			}
			mark := "( ) "
			if xml == e.XML.Path {
				mark = "(●) "
				if c.XML != nil {
					relation = m.text("export.selected_xml") + " · " + relation
				}
			}
			if stamp.Size == 0 {
				relation += " · " + m.text("export.zero")
			}
			lines = append(lines, itemLine{text: mark + relation, field: "xml", value: xml})
			add("    " + xml)
			if len(d.links.Videos[xml]) > 1 {
				for _, owner := range d.links.Videos[xml] {
					add("    ↳ " + owner)
				}
			}
		}
		mark := "( ) "
		if e.XML.Path == "" && e.XMLProblem == nil {
			mark = "(●) "
		}
		if selectable || e.XMLProblem != nil {
			lines = append(lines, itemLine{text: mark + m.text("export.plain"), field: "xml"})
		} else {
			add(m.text("export.plain"))
		}
	} else if d.plan != nil && e.Decision == export.Skip {
		if e.XML.Path != "" {
			add(m.text("export.unused_one") + " XML   " + e.XML.Path)
		}
		return lines
	} else if e.XMLProblem != nil {
		add(m.xmlProblem(e))
	} else if e.XML.Path != "" {
		add("XML   " + e.XML.Path)
		if e.XML.Stamp.Size == 0 {
			add(m.text("export.zero"))
		}
	} else if e.Decision != export.Skip {
		add(m.text("export.plain"))
	}
	streams := e.Streams
	if d.plan == nil {
		f := m.files[path]
		if f.Stamp == e.Input.Stamp && f.Media != nil {
			for _, stream := range f.Media.Streams {
				streams = append(streams, media.Mapping{Stream: stream, Action: d.request.StreamAction(stream, c.Omit)})
			}
		} else {
			add(m.text("export.no_streams"))
		}
	}
	if len(streams) > 0 {
		add(m.text("export.streams"))
	}
	for _, s := range streams {
		kind := s.Type
		if kind == "video" && !s.IsVideo() {
			kind = "cover"
		}
		label := m.text("stream." + kind)
		if label == "stream."+kind {
			label = kind
		}
		action := m.text("export." + s.Action)
		if s.IsVideo() {
			action = codecName(s.Action)
		}
		text := fmt.Sprintf("#%d %s · %s → %s", s.Index, label, codecName(s.Codec), action)
		line := itemLine{text: safe(text)}
		if edit && !s.IsVideo() && s.Type != "audio" {
			line.field = "stream"
			line.index = s.Index
			line.text = checkBox(s.Action != "omit") + line.text
		}
		lines = append(lines, line)
		if tags := strings.TrimSpace(s.Tags.Language + " " + s.Tags.Title + " " + s.Tags.Filename); tags != "" {
			add("    " + tags)
		}
	}
	return lines
}

func (m *model) focusedItem() itemLine {
	d := m.exporting
	if d == nil || d.detail == "" || d.review || d.xmlList {
		return itemLine{}
	}
	lines := m.itemLines()
	return lines[min(d.line, len(lines)-1)]
}

// A wrapped path, warning or estimate can change the line number of a control.
func (m *model) focusItem(focus itemLine) {
	if focus.field == "" {
		return
	}
	d := m.exporting
	for i, line := range m.itemLines() {
		if line.field == focus.field && line.value == focus.value && line.index == focus.index {
			d.detailTop = max(0, d.detailTop+i-d.line)
			d.line = i
			return
		}
	}
}

func (m *model) itemKey(key string) tea.Cmd {
	d := m.exporting
	if key == "esc" || key == "ctrl+c" {
		d.detail = ""
		return nil
	}
	lines := m.itemLines()
	d.line = min(d.line, len(lines)-1)
	if key == "tab" {
		for offset := 1; offset <= len(lines); offset++ {
			i := (d.line + offset) % len(lines)
			if lines[i].field != "" {
				d.line = i
				break
			}
		}
		return nil
	}
	if key != " " && key != "enter" && key != "left" && key != "right" && key != "h" && key != "l" {
		d.line = moveCursor(key, d.line, len(lines), max(1, m.height-6))
		return nil
	}
	line := lines[d.line]
	e := d.entries[d.detail]
	c := d.choices[e.Input]
	switch line.field {
	case "action":
		n := len(conflictActions)
		if !e.CanReplace() {
			n--
		}
		step := 1
		if key == "left" || key == "h" {
			step = -1
		}
		c.Decision = conflictActions[(slices.Index(conflictActions, e.Decision)+n+step)%n]
		c.Target = e.Output
	case "xml":
		if key != "enter" && key != " " {
			return nil
		}
		xml := export.Selection{}
		if line.value != "" {
			xml = export.Selection{Path: line.value, Stamp: d.request.Selected[line.value]}
		}
		c.XML = &xml
	case "stream":
		if key != "enter" && key != " " {
			return nil
		}
		// Previous checks may still hold the old slice after cancellation.
		c.Omit = slices.Clone(c.Omit)
		if i := slices.Index(c.Omit, line.index); i >= 0 {
			c.Omit = slices.Delete(c.Omit, i, i+1)
		} else {
			c.Omit = append(c.Omit, line.index)
		}
	default:
		return nil
	}
	d.choices[e.Input] = c
	return m.checkExport(false)
}

func (m *model) itemView() string {
	d := m.exporting
	lines := m.itemLines()
	cursor := min(d.line, len(lines)-1)
	title := "export.item"
	if d.review {
		title = "export.review_item"
	}
	if d.xmlList {
		title = "export.xml"
	}
	foot := m.keys(m.exportKeys())
	page := max(1, m.height-3-len(foot))
	d.detailTop = min(windowTop(d.detailTop, cursor, page), max(0, len(lines)-page))
	var body []string
	for i := d.detailTop; i < min(len(lines), d.detailTop+page); i++ {
		line := lines[i]
		label := line.text
		if line.field != "" && cursor != i {
			label = m.skin.Accent.Render(label)
		}
		body = append(body, m.menuLine(cursor == i, label))
	}
	return m.frame([]string{m.title(m.text(title), fmt.Sprintf("%d/%d", cursor+1, len(lines)))}, body, foot)
}
