package tui

import (
	"fmt"
	"slices"
	"strings"

	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/x/ansi"
)

func (m *model) filterValue(field int, r workspace.Rules, value string) string {
	if value == "" {
		return m.text("filter.any")
	}
	switch field {
	case output, danmaku:
		return m.text("filter." + value)
	case extensions:
		var omitted []string
		for _, ext := range media.Extensions {
			if !containsValue(r.Extensions, ext) {
				omitted = append(omitted, ext)
			}
		}
		if len(omitted) == 0 {
			return ""
		}
		if len(omitted) < len(r.Extensions) {
			return m.text("filter.all_files") + " −" + strings.Join(omitted, ", −")
		}
		return strings.Join(r.Extensions, ", ")
	case codec:
		names := make([]string, len(r.Codec))
		for i, v := range r.Codec {
			names[i] = codecName(v)
		}
		return strings.Join(names, ", ")
	}
	return safe(value)
}

func (m *model) filterSummary() []string {
	r := m.config.Filter
	var parts []string
	for i, value := range fieldValues(r) {
		if value == "" {
			continue
		}
		label := m.filterValue(i, r, value)
		if label == "" {
			continue
		}
		if i != extensions {
			label = m.text("filter."+filterFields[i]) + " " + label
		}
		parts = append(parts, label)
	}
	if len(parts) == 0 {
		parts = append(parts, m.text("filter.all_files"))
	}
	toggle := m.text("filter.showAll")
	if m.showAll {
		toggle = m.text("filter.hide")
	}
	action := tone("[v] ", m.skin.Colors.Focus) + m.skin.Secondary.Render(toggle)
	width := m.width - 2
	prefix := m.skin.Secondary.Render(m.text("filter.title") + ": ")
	room := width - ansi.StringWidth(prefix+action) - 2
	// Prefer intact conditions. Only the first one may need shortening.
	n := 1
	for n < len(parts) && ansi.StringWidth(strings.Join(parts[:n+1], " · ")) <= room {
		n++
	}
	first := clip(strings.Join(parts[:n], " · "), room)
	lines := []string{columns(prefix+first, action, width)}
	rest := parts[n:]
	if len(rest) == 0 {
		return lines
	}
	second := strings.Join(rest, " · ")
	for n := len(rest) - 1; n >= 0 && ansi.StringWidth(second) > width; n-- {
		second = strings.Join(append(rest[:n:n], m.text("filter.more", len(rest)-n)), " · ")
	}
	return append(lines, second)
}

func (m *model) filterKeys() []string {
	e := m.editor
	switch {
	case e.input.Focused():
		return m.keys(m.text("filter.typing"))
	case e.choices != nil:
		return m.keys(m.text("filter.multiple"))
	case e.preview:
		return m.keys(m.text("filter.preview_keys"))
	}
	keys := m.text("filter.keys")
	if e.cursor == codec {
		keys = m.text("filter.custom") + " · " + keys
	}
	return m.keys(keys)
}

func (m *model) filterHint() string {
	e := m.editor
	switch {
	case e.choices != nil:
		if len(e.choices.selected) == 0 {
			return m.text("filter.any_hint")
		}
		return m.text("filter.last")
	case e.preview:
		return m.text("filter.preview_hint")
	case e.cursor == include || e.cursor == exclude:
		return m.text("filter.globs")
	case e.cursor == modified:
		return m.text("filter.date")
	case e.cursor == extensions:
		return m.text("filter.extension_hint")
	case e.cursor == codec:
		if e.input.Focused() {
			return m.text("filter.codec_input")
		}
		return m.text("filter.codec_hint")
	case e.cursor == output || e.cursor == danmaku:
		return m.text("filter.presence")
	default:
		return m.text("filter.range", m.text("filter."+filterFields[e.cursor]))
	}
}

const labelWidth = 17

func (m *model) filterInputWidth() int {
	left, _ := m.paneWidths()
	return left - labelWidth - 3
}

func (m *model) ruleLines(r workspace.Rules, width, page int) []string {
	e := m.editor
	lines := []string{m.heading(m.text("filter.rules"), !e.preview)}
	values := fieldValues(r)
	top := windowTop(0, e.cursor, page)
	for i := top; i < min(len(values), top+page); i++ {
		label := fit(m.text("filter."+filterFields[i]), labelWidth)
		value := m.filterValue(i, r, values[i])
		if value == "" {
			value = m.text("filter.all")
		}
		if i == e.cursor && e.input.Focused() {
			value = e.input.View()
		}
		line := label + " " + fit(value, width-labelWidth-3)
		lines = append(lines, m.menuLine(i == e.cursor && !e.preview, line))
	}
	return lines
}

func (m *model) choiceColumns() int {
	left, _ := m.paneWidths()
	if m.editor.cursor == codec {
		return max(1, left/17)
	}
	return max(1, left/14)
}

func (m *model) choiceLines(width, page int) []string {
	e := m.editor
	c := e.choices
	summary := m.text("filter.selected", len(c.selected))
	if len(c.selected) == 0 {
		summary = m.text("filter.unlimited")
	}
	lines := []string{columns(m.heading(m.text("filter."+filterFields[e.cursor]), true), summary, width)}
	cols := m.choiceColumns()
	cell := width / cols
	top := windowTop(0, c.cursor/cols, page)
	for i := top * cols; i < min(len(c.items), (top+page)*cols); i += cols {
		var line string
		for j := i; j < min(i+cols, len(c.items)); j++ {
			item := c.items[j]
			box := "[ ] "
			if containsValue(c.selected, item) {
				box = "[x] "
			}
			if e.cursor == codec {
				item = codecName(item)
			}
			line += m.menuLine(j == c.cursor, fit(box+item, cell-2))
		}
		lines = append(lines, line)
	}
	return lines
}

func (m *model) filterPage() int {
	_, f, _ := m.editor.rules()
	foot := m.dialogFooter(m.filterHint(), m.filterKeys())
	height := m.height - 4 - len(foot)
	if f.NeedsMedia() {
		height--
	}
	return max(1, height)
}

func (m *model) filterView() string {
	e := m.editor
	r, f, err := e.rules()
	var paths []string
	var waiting, unknown int
	if err == nil {
		for path, file := range m.files {
			switch f.Match(file, m.links).Status {
			case workspace.Matched:
				paths = append(paths, path)
			case workspace.Waiting:
				waiting++
			case workspace.Undetermined:
				unknown++
			}
		}
		slices.Sort(paths)
	}
	width := m.width - 2
	count := fmt.Sprint(len(paths))
	if err != nil {
		count = "—"
	}
	summary := m.text("filter.draft", count, len(m.files))
	if ansi.StringWidth(summary)+ansi.StringWidth("Nabe / "+m.text("filter.title")+"  ") > width {
		summary = fmt.Sprintf("%s/%d", count, len(m.files))
	}
	head := []string{m.title(m.text("filter.title"), summary)}
	if f.NeedsMedia() {
		head = append(head, m.skin.Secondary.Render(m.probeCounts(waiting, unknown, width)))
	}
	hint := m.filterHint()
	if err != nil {
		hint = m.text("filter.invalid", hint)
		if e.cursor == include || e.cursor == exclude {
			hint = m.text("filter.invalid_glob")
		}
		hint = tone(hint, m.skin.Colors.Warning)
	}
	foot := m.dialogFooter(hint, m.filterKeys())
	page := m.height - len(head) - len(foot) - 3
	left, right := m.paneWidths()
	var rules []string
	if e.choices != nil {
		rules = m.choiceLines(left, page)
	} else {
		rules = m.ruleLines(r, left, page)
	}
	top := min(e.scroll, max(0, len(paths)-page))
	title := m.heading(m.text("filter.preview"), e.preview)
	if len(paths) > page {
		title = columns(title, fmt.Sprintf("%d/%d", top+page, len(paths)), right)
	}
	preview := []string{title}
	for _, path := range paths[top:min(len(paths), top+page)] {
		label := m.listPath(path)
		if !m.files[path].Confirmed {
			label = m.text("detail.unconfirmed") + " · " + label
		}
		preview = append(preview, middle(label, right))
	}
	return m.frame(head, m.panes(rules, preview, e.preview, page+1), foot)
}
