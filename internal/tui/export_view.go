package tui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"nabe/internal/export"

	"github.com/charmbracelet/x/ansi"
)

func checkBox(checked bool) string {
	if checked {
		return "[x] "
	}
	return "[ ] "
}

func (m *model) exportKeys() string {
	d := m.exporting
	switch {
	case d.pending != nil:
		if !d.pending.final {
			return m.text("export.leave")
		}
		return m.text("export.cancel")
	case d.form != nil:
		if m.exportTyping() {
			return m.text("export.typing")
		}
		return m.text("export.form_keys")
	case d.detail != "":
		if d.review || d.xmlList || d.request.Excluded[d.detail] {
			return m.text("footer.back")
		}
		return m.text("export.item_keys")
	case d.batch:
		return m.text("export.batch_keys")
	case d.xmlList:
		return m.text("export.xml_keys")
	case d.option >= 0:
		return m.text("export.options_keys")
	case d.review:
		keys := m.text("export.review_keys")
		if d.plan == nil {
			keys = m.text("export.rebuild") + " · " + keys
		}
		return keys
	default:
		return m.text("export.keys")
	}
}

func (m *model) reviewOptions() []string {
	d := m.exporting
	var options []string
	if m.config.Settings != d.request.Settings {
		options = append(options, "export.save")
	}
	if d.registrationErr == nil && externalDirectory(d.request.Export.Directory, m.config.WorkingDirs) {
		options = append(options, "export.register")
	}
	return options
}

func (m *model) xmlProblem(e export.Entry) string {
	if e.XMLProblem == export.ErrAmbiguousXML {
		return m.text("export.choose")
	}
	return m.text("export.invalid_xml") + " · " + e.XMLProblem.Error()
}

func usedXML(e export.Entry) string {
	if e.Problem != nil || e.XMLProblem != nil || e.Decision == export.Skip || e.XML.Stamp.Size == 0 {
		return ""
	}
	return e.XML.Path
}

func (m *model) decision(path string) string {
	d := m.exporting
	e := d.entries[path]
	switch {
	case d.request.Excluded[path]:
		return m.text("export.excluded")
	case errors.Is(e.Problem, export.ErrProbe):
		return m.text("probe.failed")
	case e.Problem == export.ErrOverwriteChanged:
		return m.text("export.skip")
	case e.XMLProblem == export.ErrAmbiguousXML && (e.Decision != export.Skip || e.Problem != nil):
		return m.text("export.choose")
	case e.Problem != nil || e.XMLProblem != nil && e.Decision != export.Skip:
		return m.text("export.error")
	}
	label := m.text("export." + string(e.Decision))
	if usedXML(e) != "" {
		label += " · XML"
	}
	return label
}

func (m *model) exportNote(path string) string {
	d := m.exporting
	e := d.entries[path]
	switch {
	case d.request.Excluded[path]:
		return m.text("export.excluded")
	case e.Problem == export.ErrOverwriteChanged:
		return m.text("export.changed")
	case e.XMLProblem != nil:
		return m.xmlProblem(e)
	case e.Problem != nil:
		return m.text("export.error") + " · " + safe(e.Problem.Error())
	case e.Decision == export.Skip && len(e.Conflicts) > 0:
		return m.text("export." + string(e.Conflicts[0]))
	case e.XML.Path != "":
		if e.XML.Stamp.Size == 0 {
			return m.text("export.zero")
		}
		return "XML   " + safe(filepath.Base(e.XML.Path))
	}
	return m.text("export.plain")
}

func (m *model) exportPage() int {
	if m.exporting.xmlList {
		return max(1, m.height-6)
	}
	page := m.height - 10
	if m.exporting.review {
		page -= 3
	}
	if m.width < 96 && m.height >= 18 {
		page /= 2
	}
	return max(1, page)
}

func (m *model) exportView() string {
	d := m.exporting
	if d.pending != nil {
		hint := "export.updating"
		if d.pending.final {
			hint = "export.finalizing"
		}
		return m.frame([]string{m.title(m.text("export.title"), "")}, []string{m.text(hint)}, m.keys(m.exportKeys()))
	}
	switch {
	case d.form != nil:
		return m.exportFormView()
	case d.detail != "":
		return m.itemView()
	case d.batch:
		return m.batchView()
	case d.xmlList:
		return m.xmlView()
	case d.option >= 0:
		return m.optionsView()
	}
	w := m.width - 2
	title := "export.title"
	if d.review {
		title = "export.review"
	} else if d.conflicts {
		title = "export.conflicts"
	}
	head := []string{m.title(m.text(title), m.text("export.count", len(d.videos), len(d.xml)))}
	compact := m.height < 18
	if !compact {
		head = append(head, fit(m.text("export.encoding"), 10)+m.encodingSummary(d.request.Settings))
		label := fit(m.text("export.output"), 10)
		if m.width < 80 {
			head[1] = m.encodingSummary(d.request.Settings)
			label = ""
		}
		head = append(head, label+middle(m.outputSummary(d.request.Settings), w-ansi.StringWidth(label)))
	}
	var created, kept, replaced, skipped, excluded, omitted int
	used := map[string]bool{}
	for _, p := range d.videos {
		e := d.entries[p]
		switch {
		case d.request.Excluded[p]:
			excluded++
		case e.Problem != nil || e.XMLProblem != nil || e.Decision == export.Skip:
			skipped++
		case e.Decision == export.Create:
			created++
		case e.Decision == export.KeepBoth:
			kept++
		case e.Decision == export.Replace:
			replaced++
		}
		for _, stream := range e.Streams {
			if stream.Action == "omit" {
				omitted++
			}
		}
		if xml := usedXML(e); xml != "" {
			used[xml] = true
		}
	}
	unused := len(d.xml) - len(used)
	for _, p := range d.xml {
		if d.request.Excluded[p] {
			unused--
		}
	}
	ready := created + kept + replaced
	summary := m.text("export.summary", ready, skipped, excluded)
	if unused > 0 {
		summary += " · " + m.text("export.unused", unused)
	}
	if ansi.StringWidth(summary) > w {
		summary = m.text("export.short", ready, skipped, excluded, unused)
	}
	var foot []string
	path := d.current()
	if d.review {
		if d.plan == nil {
			head = append(head, m.skin.Accent.Render(m.text("export.dirty")))
		} else {
			head = append(head, summary)
			breakdown := m.text("export.breakdown", created, kept, replaced)
			if omitted > 0 {
				warning := m.text("export.omitted", omitted)
				if ansi.StringWidth(breakdown+warning)+3 <= w {
					breakdown += " · " + warning
				} else {
					foot = append(foot, tone(warning, m.skin.Colors.Warning))
				}
			}
			if replaced > 0 || omitted > 0 {
				breakdown = tone(breakdown, m.skin.Colors.Warning)
			}
			head = append(head, breakdown)
		}
		if !compact {
			if diff := m.settingChanges(); len(diff) > 0 {
				foot = append(foot, m.text("export.changes")+" "+strings.Join(diff, " · "))
			}
			for _, key := range m.reviewOptions() {
				value := d.save
				if key == "export.register" {
					value = d.request.Export.AddToWorkspace
				}
				foot = append(foot, checkBox(value)+m.text(key))
			}
		}
	} else {
		foot = append(foot, summary)
	}
	if d.registrationErr != nil {
		foot = append(foot, m.text("export.unregistered"))
	}
	note := ""
	switch {
	case m.status != "":
		note = safe(m.status)
	case d.review && d.plan != nil:
		note = m.text("export.off")
		if ready == 0 {
			note = m.text("export.none")
		}
	case path != "" && !compact:
		note = m.exportNote(path)
	}
	if note != "" {
		foot = append(foot, m.skin.Secondary.Render(note))
	}
	foot = append(foot, m.keys(m.exportKeys())...)
	rows := d.videoRows()
	var lines []string
	if len(rows) == 0 {
		lines = append(lines, m.text("export.no_conflicts"))
	}
	two := m.width < 96 && !compact
	labelWidth := (w - 25) / 2
	if m.width >= 96 {
		lines = append(lines, m.heading("      "+fit(m.text("export.input"), labelWidth)+fit(m.text("export.output"), w-labelWidth-26)+m.text("export.action"), true))
	}
	page := max(1, m.height-len(head)-len(lines)-len(foot)-2)
	if two {
		page = max(1, page/2)
	}
	d.top = min(windowTop(d.top, d.cursor, page), max(0, len(rows)-page))
	for i := d.top; i < min(len(rows), d.top+page); i++ {
		p := rows[i]
		e := d.entries[p]
		selected := !d.request.Excluded[p]
		input := safe(filepath.Base(p))
		output := "—"
		if e.Estimated != "" {
			output = safe(filepath.Base(e.Estimated))
		} else if e.Output.Path != "" && (!d.review || e.Decision != export.Skip) {
			output = safe(filepath.Base(e.Output.Path))
		}
		label := m.decision(p)
		if i != d.cursor && selected && (e.Decision == export.Replace || e.Decision == export.Skip || e.Problem != nil || e.XMLProblem != nil) {
			label = tone(label, m.skin.Colors.Warning)
		}
		var row string
		if m.width >= 96 {
			row = checkBox(selected) + fit(middle(input, labelWidth-2), labelWidth) + fit(middle(output, w-labelWidth-28), w-labelWidth-26) + label
		} else {
			row = checkBox(selected) + columns(middle(input, w-8-ansi.StringWidth(label)), label, w-6)
		}
		if !selected && i != d.cursor {
			row = m.skin.Muted.Render(row)
		}
		lines = append(lines, m.menuLine(i == d.cursor, row))
		if two {
			lines = append(lines, m.skin.Secondary.Render("      → "+middle(output, w-8)))
		}
	}
	return m.frame(head, lines, foot)
}

func (m *model) optionLines() []string {
	d := m.exporting
	w := m.width - 2
	var body []string
	for _, key := range m.reviewOptions() {
		checked := d.save
		if key == "export.register" {
			checked = d.request.Export.AddToWorkspace
		}
		body = append(body, checkBox(checked)+m.text(key))
	}
	for _, line := range append([]string{m.encodingSummary(d.request.Settings), m.outputSummary(d.request.Settings)}, m.settingChanges()...) {
		body = append(body, wrap(line, w-2)...)
	}
	if d.registrationErr != nil {
		body = append(body, wrap(m.text("export.unregistered")+" · "+safe(d.registrationErr.Error()), w-2)...)
	}
	return body
}

func (m *model) optionsView() string {
	lines := m.optionLines()
	d := m.exporting
	foot := m.keys(m.exportKeys())
	page := max(1, m.height-3-len(foot))
	cursor := min(d.option, len(lines)-1)
	top := windowTop(0, cursor, page)
	var body []string
	for i := top; i < min(len(lines), top+page); i++ {
		body = append(body, m.menuLine(i == cursor, lines[i]))
	}
	return m.frame([]string{m.title(m.text("export.options"), "")}, body, foot)
}

func (m *model) xmlView() string {
	d := m.exporting
	w := m.width - 2
	head := []string{m.title(m.text("export.xml"), fmt.Sprint(len(d.xml)))}
	foot := append([]string{middle(safe(d.current()), w)}, m.keys(m.exportKeys())...)
	page := max(1, m.height-len(foot)-3)
	top := min(windowTop(0, d.xmlCursor, page), max(0, len(d.xml)-page))
	var body []string
	for i := top; i < min(len(d.xml), top+page); i++ {
		path := d.xml[i]
		checked := !d.request.Excluded[path]
		label := m.text("export.unused_one")
		var used []string
		for _, video := range d.links.Videos[path] {
			e := d.entries[video]
			if usedXML(e) == path {
				used = append(used, filepath.Base(video))
			} else if e.XMLProblem == export.ErrAmbiguousXML {
				label = m.text("export.choose")
			}
		}
		switch {
		case !checked:
			label = m.text("export.excluded")
		case len(used) > 0:
			label = m.text("export.used") + " · " + safe(strings.Join(used, ", "))
		case d.request.Selected[path].Size == 0:
			label = m.text("export.zero")
		case len(d.links.Videos[path]) == 0:
			label = m.text("export.unlinked")
		}
		label = middle(label, w/2)
		row := checkBox(checked) + columns(middle(safe(filepath.Base(path)), w-8-ansi.StringWidth(label)), label, w-6)
		if !checked && i != d.xmlCursor {
			row = m.skin.Muted.Render(row)
		}
		body = append(body, m.menuLine(i == d.xmlCursor, row))
	}
	return m.frame(head, body, foot)
}
