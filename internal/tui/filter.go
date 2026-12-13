package tui

import (
	"encoding/csv"
	"reflect"
	"slices"
	"strings"

	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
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
	draft          workspace.Rules
	cursor, scroll int
	preview        bool
	choices        *filterChoices
	input          textinput.Model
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

type filterChoices struct {
	items, selected []string
	cursor          int
}

func containsValue(list []string, item string) bool {
	return slices.ContainsFunc(list, func(v string) bool { return strings.EqualFold(v, item) })
}

func (e *filterEditor) openChoices() {
	items, values := media.Extensions, e.draft.Extensions
	if e.cursor == codec {
		items, values = slices.Clone(commonCodecs), e.draft.Codec
		for _, name := range values {
			if !containsValue(items, name) {
				items = append(items, name)
			}
		}
	}
	e.choices = &filterChoices{items: items, selected: slices.Clone(values)}
}

func (e *filterEditor) setField(r *workspace.Rules, value string) error {
	switch e.cursor {
	case include, exclude, codec:
		var items []string
		if value != "" {
			var err error
			items, err = csv.NewReader(strings.NewReader(value)).Read()
			if err != nil {
				return err
			}
		}
		lists := []*[]string{include: &r.Include, exclude: &r.Exclude, codec: &r.Codec}
		*lists[e.cursor] = items
	case extensions:
		r.Extensions = nil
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
	if e.choices != nil {
		if e.cursor == extensions {
			r.Extensions = e.choices.selected
		} else {
			r.Codec = e.choices.selected
		}
	} else if e.input.Focused() {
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

func (m *model) choiceKey(key string) {
	e := m.editor
	c := e.choices
	cols := m.choiceColumns()
	switch key {
	case "esc":
		e.choices = nil
	case "enter":
		e.draft, _, _ = e.rules()
		e.choices = nil
	case "delete", "backspace":
		c.selected = nil
	case " ":
		item := c.items[c.cursor]
		if containsValue(c.selected, item) {
			keep := slices.DeleteFunc(slices.Clone(c.selected), func(v string) bool { return strings.EqualFold(v, item) })
			if len(keep) == 0 {
				m.notify("filter.last")
				return
			}
			c.selected = keep
		} else {
			c.selected = append(c.selected, item)
		}
	case "left", "h":
		c.cursor = max(0, c.cursor-1)
	case "right", "l":
		c.cursor = min(len(c.items)-1, c.cursor+1)
	case "up", "k":
		if c.cursor >= cols {
			c.cursor -= cols
		}
	case "down", "j":
		c.cursor = min(len(c.items)-1, c.cursor+cols)
	default:
		c.cursor = moveCursor(key, c.cursor, len(c.items), cols*m.filterPage())
	}
	e.scroll = 0
}

func (m *model) filterKey(msg tea.KeyMsg) tea.Cmd {
	e, key := m.editor, msg.String()
	if key == "ctrl+s" || key == "s" && !e.input.Focused() && e.choices == nil {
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
	if e.choices != nil {
		m.choiceKey(key)
		return nil
	}
	if key == "tab" || key == "esc" && e.preview {
		e.preview = !e.preview
		return nil
	}
	if key == "esc" || key == "ctrl+c" {
		m.editor = nil
		return nil
	}
	if e.preview {
		_, f, _ := e.rules()
		count := 0
		for _, file := range m.files {
			if f.Match(file, m.links).Status == workspace.Matched {
				count++
			}
		}
		page := m.filterPage()
		e.scroll = moveCursor(key, e.scroll, count-page+1, page)
		return nil
	}
	switch key {
	case "delete", "backspace":
		e.setField(&e.draft, "")
	case "ctrl+r":
		e.draft = workspace.Rules{}
	case "left", "right", "h", "l", "enter", " ":
		if e.cursor == output || e.cursor == danmaku {
			v := &e.draft.Output
			if e.cursor == danmaku {
				v = &e.draft.Danmaku
			}
			step := 1
			if key == "left" || key == "h" {
				step = -1
			}
			*v = presence[(slices.Index(presence, *v)+step+len(presence))%len(presence)]
			break
		}
		if key != "enter" && key != " " {
			return nil
		}
		if e.cursor == extensions || e.cursor == codec {
			e.openChoices()
			return nil
		}
		return m.editFilterText()
	case "t":
		if e.cursor == codec {
			return m.editFilterText()
		}
	default:
		e.cursor = moveCursor(key, e.cursor, len(filterFields), m.filterPage())
		return nil
	}
	e.scroll = 0
	return nil
}

func (m *model) editFilterText() tea.Cmd {
	e := m.editor
	e.input = textinput.New()
	e.input.Prompt = ""
	e.input.Placeholder = m.text("filter.any")
	e.input.SetValue(fieldValues(e.draft)[e.cursor])
	resizeInput(&e.input, m.filterInputWidth())
	e.input.CursorEnd()
	return e.input.Focus()
}
