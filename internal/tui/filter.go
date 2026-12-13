package tui

import (
	"encoding/csv"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const (
	extensions = iota
	include
	exclude
	codec
	size
	modified
	widthField
	heightField
	duration
	output
	danmaku
)

var filterFields = []string{"extensions", "include", "exclude", "codec", "size", "modified", "width", "height", "duration", "output", "danmaku"}
var commonCodecs = []string{"h264", "hevc", "av1", "vp9", "vp8", "mpeg4", "mpeg2video"}
var presence = []string{"", "yes", "no"}

type filterEditor struct {
	draft                  workspace.Rules
	cursor, option, scroll int
	input                  textinput.Model
}

func listText(values []string) string {
	var s strings.Builder
	w := csv.NewWriter(&s)
	w.Write(values)
	w.Flush()
	return strings.TrimSuffix(s.String(), "\n")
}

func fieldValues(r workspace.Rules) []string {
	return []string{listText(r.Extensions), listText(r.Include), listText(r.Exclude), listText(r.Codec), r.Size, r.Modified, r.Width, r.Height, r.Duration, r.Output, r.Danmaku}
}

func (m *model) filterValue(field int, value string) string {
	if value == "" {
		return m.text("filter.any")
	}
	if field == output || field == danmaku {
		return m.text("filter." + value)
	}
	if field == extensions && value == listText(media.Extensions) {
		return m.text("filter.all")
	}
	return safe(value)
}

func (m *model) filterSummary(width int) string {
	var parts []string
	for i, value := range fieldValues(m.config.Filter) {
		if value != "" {
			label := m.filterValue(i, value)
			if i == extensions && len(m.config.Filter.Extensions) > 4 {
				var omitted []string
				for _, ext := range media.Extensions {
					if !slices.ContainsFunc(m.config.Filter.Extensions, func(value string) bool { return strings.EqualFold(value, ext) }) {
						omitted = append(omitted, ext)
					}
				}
				if len(omitted) == 0 {
					continue
				} else if len(omitted) <= 4 {
					label = "−" + strings.Join(omitted, ",−")
				} else {
					label = fmt.Sprintf("%d/%d", len(media.Extensions)-len(omitted), len(media.Extensions))
				}
			}
			parts = append(parts, m.text("filter."+filterFields[i])+" "+label)
		}
	}
	if len(parts) == 0 {
		return m.text("filter.any")
	}
	summary := strings.Join(parts, " · ")
	for n := len(parts) - 1; n > 0 && ansi.StringWidth(summary) > width; n-- {
		more := fmt.Sprintf(" +%d", len(parts)-n)
		summary = strings.Join(parts[:n], " · ")
		if n == 1 {
			summary = clip(summary, width-len(more))
		}
		summary += more
	}
	return clip(summary, width)
}

func (e *filterEditor) options() ([]string, *[]string) {
	switch e.cursor {
	case extensions:
		return media.Extensions, &e.draft.Extensions
	case codec:
		return commonCodecs, &e.draft.Codec
	}
	return nil, nil
}

func (e *filterEditor) setField(r *workspace.Rules, value string) error {
	switch e.cursor {
	case include, exclude, extensions, codec:
		var items []string
		if value != "" {
			var err error
			items, err = csv.NewReader(strings.NewReader(value)).Read()
			if err != nil {
				return err
			}
		}
		lists := []*[]string{&r.Extensions, &r.Include, &r.Exclude, &r.Codec}
		*lists[e.cursor] = items
	case size:
		r.Size = value
	case modified:
		r.Modified = value
	case widthField:
		r.Width = value
	case heightField:
		r.Height = value
	case duration:
		r.Duration = value
	case output:
		r.Output = value
	case danmaku:
		r.Danmaku = value
	}
	return nil
}

func (e *filterEditor) rules() (workspace.Rules, workspace.Filter, error) {
	r := e.draft
	if e.input.Focused() {
		if err := e.setField(&r, e.input.Value()); err != nil {
			return r, workspace.Filter{}, err
		}
	}
	f, err := r.Compile()
	return r, f, err
}

func (m *model) updateFilterInput(msg tea.Msg) tea.Cmd {
	e := m.editor
	var cmd tea.Cmd
	e.input, cmd = e.input.Update(msg)
	e.scroll = 0
	return cmd
}

func filterLabelWidth(width int) int {
	return min(max(5, width-18), 17)
}

func (m *model) filterKey(msg tea.KeyMsg) tea.Cmd {
	e, key := m.editor, msg.String()
	if key == "ctrl+s" || key == "s" && !e.input.Focused() {
		rules, _, err := e.rules()
		if err != nil {
			return nil
		}
		if reflect.DeepEqual(rules, m.config.Filter) {
			m.editor = nil
			return nil
		}
		next := m.config
		next.Filter = rules
		return m.save(next)
	}
	if e.input.Focused() {
		switch key {
		case "esc":
			e.input.Blur()
		case "enter":
			if r, _, err := e.rules(); err == nil {
				e.draft = r
				e.input.Blur()
			}
		default:
			return m.updateFilterInput(msg)
		}
		return nil
	}
	options, list := e.options()
	switch key {
	case "esc", "ctrl+c":
		m.editor = nil
	case "pgdown", "pgup":
		_, f, err := e.rules()
		if err == nil {
			page := max(2, m.treePage()-len(filterFields))
			if f.NeedsMedia() {
				page--
			}
			e.scroll = moveCursor(key, e.scroll, len(m.files), page)
		}
		return nil
	case "left", "right", " ", "h", "l", "enter":
		dir := 1
		if key == "left" || key == "h" {
			dir = -1
		}
		if e.cursor == output || e.cursor == danmaku {
			v := &e.draft.Output
			if e.cursor == danmaku {
				v = &e.draft.Danmaku
			}
			*v = presence[(slices.Index(presence, *v)+dir+len(presence))%len(presence)]
		} else if key == "enter" || key == " " && list == nil {
			e.input = textinput.New()
			e.input.Prompt = ""
			e.input.Placeholder = m.text("filter.any")
			e.input.Width = max(1, m.width-8-filterLabelWidth(m.width-4))
			e.input.SetValue(fieldValues(e.draft)[e.cursor])
			e.input.CursorEnd()
			return e.input.Focus()
		} else if list != nil {
			if key == " " {
				item := options[e.option]
				values := slices.Clone(*list)
				if slices.ContainsFunc(values, func(v string) bool { return strings.EqualFold(item, v) }) {
					values = slices.DeleteFunc(values, func(v string) bool { return strings.EqualFold(item, v) })
					if len(values) == 0 {
						m.notify("filter.last")
						return nil
					}
				} else {
					values = append(values, item)
				}
				*list = values
			} else {
				e.option = (e.option + dir + len(options)) % len(options)
			}
		}
	case "backspace", "delete":
		e.setField(&e.draft, "")
	case "ctrl+r":
		e.draft = workspace.Rules{}
	default:
		e.cursor = moveCursor(key, e.cursor, len(filterFields), 1)
		e.option = 0
	}
	e.scroll = 0
	return nil
}

func (m *model) filterLines(width int) (string, []string) {
	e := m.editor
	r, f, err := e.rules()
	values := fieldValues(r)
	page := min(len(values), max(1, m.treePage()-2))
	top := windowTop(0, e.cursor, page)
	var lines []string
	for i := top; i < top+page; i++ {
		label := m.text("filter." + filterFields[i])
		value := m.filterValue(i, values[i])
		if i == e.cursor && e.input.Focused() {
			value = e.input.View()
		}
		if i == e.cursor && !e.input.Focused() {
			if options, list := e.options(); list != nil {
				item := options[e.option]
				marker := "[ ] "
				if slices.ContainsFunc(*list, func(v string) bool { return strings.EqualFold(item, v) }) {
					marker = "[x] "
				}
				if len(*list) == 0 {
					value = m.text("filter.any") + " › " + item
				} else {
					value = marker + item + " › " + value
				}
			}
		}
		w := filterLabelWidth(width)
		lines = append(lines, m.menuLine(i == e.cursor, fit(label, w)+" "+clip(value, width-w-3)))
	}
	title := m.text("filter.title")
	if err != nil {
		return title, append(lines, wrap(safe(err.Error()), width)...)
	}

	var waiting, unknown int
	paths := make([]string, 0, len(m.files))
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
	if f.NeedsMedia() {
		lines = append(lines, m.probeCounts(waiting, unknown, width))
	}
	slices.Sort(paths)
	title += fmt.Sprintf(" · %d/%d", len(paths), len(m.files))
	count := m.treePage() - len(lines)
	start := min(e.scroll, max(0, len(paths)-count))
	for _, path := range paths[start:min(len(paths), start+count)] {
		lines = append(lines, m.skin.Muted.Render(tail(safe(path), width)))
	}
	return title, lines
}
