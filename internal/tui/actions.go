package tui

import (
	"sort"
	"strings"

	"nabe/internal/recording"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type fileAction struct {
	files          []recording.Recording
	cursor, scroll int
	loading        bool
	confirm        bool
	targets        []deleteTarget
	picked         map[int]bool
	phrase         textinput.Model
}

type targetsMsg struct {
	action  *fileAction
	targets []deleteTarget
	err     error
}

type deletedMsg struct {
	results []deleteResult
	err     error
}

func (a *fileAction) chosen() []deleteTarget {
	var out []deleteTarget
	for i, target := range a.targets {
		if a.picked[i] {
			out = append(out, target)
		}
	}
	return out
}

func (m *model) openCleanup() tea.Cmd {
	if m.updates != nil || !m.scanReady {
		m.notify("status.wait")
		return nil
	}
	paths := make([]string, 0, len(m.cleanupSelected))
	for path := range m.cleanupSelected {
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		if n := m.current(); n != nil && n.file != nil {
			paths = append(paths, n.path)
		}
	}
	sort.Strings(paths)
	action := &fileAction{loading: true, picked: make(map[int]bool)}
	for _, path := range paths {
		if n := m.index[path]; n != nil && n.file != nil {
			action.files = append(action.files, *n.file)
		}
	}
	if len(action.files) == 0 {
		return nil
	}
	m.action = action
	c, files := m.config, action.files
	return func() tea.Msg {
		result := targetsMsg{action: action}
		seen := make(map[string]bool)
		for _, file := range files {
			targets, err := availableTargets(c, file)
			if err != nil {
				result.err, result.targets = err, nil
				return result
			}
			for _, target := range targets {
				if !seen[target.path] {
					seen[target.path] = true
					result.targets = append(result.targets, target)
				}
			}
		}
		return result
	}
}

func (m *model) actionKey(msg tea.KeyMsg) tea.Cmd {
	a, key := m.action, msg.String()
	if !a.confirm {
		switch key {
		case "esc":
			m.action = nil
		case " ":
			if a.cursor < len(a.targets) {
				a.picked[a.cursor] = !a.picked[a.cursor]
			}
		case "enter":
			if len(a.chosen()) > 0 {
				a.confirm, a.scroll = true, 0
				a.phrase = textinput.New()
				a.phrase.Prompt = "> "
				a.phrase.CharLimit = 6
				return a.phrase.Focus()
			}
		default:
			a.cursor = moveCursor(key, a.cursor, len(a.targets), m.modalPage())
		}
		return nil
	}
	switch key {
	case "esc":
		a.confirm = false
	case "up", "down", "pgup", "pgdown":
		page := max(1, m.modalPage()-1)
		a.scroll = moveCursor(key, a.scroll, max(1, len(m.deletePathLines(m.width))-page+1), page)
	case "enter":
		if a.phrase.Value() == "DELETE" {
			m.action, m.deleting = nil, true
			c, files, targets := m.config, a.files, a.chosen()
			return func() tea.Msg {
				results, err := executeCleanup(c, files, targets)
				return deletedMsg{results: results, err: err}
			}
		}
	default:
		var cmd tea.Cmd
		a.phrase, cmd = a.phrase.Update(msg)
		return cmd
	}
	return nil
}

func (m *model) deleteLabel(kind int) string {
	switch kind {
	case deleteSource:
		return m.text("actions.original_video")
	case deleteXML:
		return m.text("actions.original_xml")
	default:
		return m.text("actions.encoded_mp4")
	}
}

func (m *model) actionDialog(width int) (string, []string) {
	a := m.action
	if a.confirm {
		chosen := a.chosen()
		var bytes int64
		for _, target := range chosen {
			bytes += target.info.Size()
		}
		lines := []string{m.text("actions.delete_summary", len(chosen), FormatSize(bytes)), m.text("actions.type_delete_then_press_enter"), a.phrase.View()}
		page := max(1, m.modalPage()-1)
		paths := m.deletePathLines(width)
		top := min(a.scroll, max(0, len(paths)-page))
		return m.text("actions.confirm_permanent_deletion"), append(lines, paths[top:min(top+page, len(paths))]...)
	}
	var lines []string
	switch {
	case a.loading:
		lines = append(lines, m.text("actions.checking_files"))
	case len(a.targets) == 0:
		lines = append(lines, m.text("actions.no_eligible_files"))
	default:
		page := m.modalPage()
		top := windowTop(0, a.cursor, page)
		for i := top; i < min(len(a.targets), top+page); i++ {
			target := a.targets[i]
			mark := "[ ]"
			if a.picked[i] {
				mark = "[x]"
			}
			label := mark + " " + m.deleteLabel(target.kind) + " "
			bytes := FormatSize(target.info.Size())
			pathWidth := max(1, width-8-ansi.StringWidth(label)-ansi.StringWidth(bytes))
			path := safe(target.path)
			if excess := ansi.StringWidth(path) - pathWidth; excess > 0 {
				path = ansi.TruncateLeft(path, excess+1, "…")
			}
			lines = append(lines, m.menuLine(i == a.cursor, columns(label+path, bytes, max(1, width-6))))
		}
	}
	return m.text("actions.select_files_to_delete"), lines
}

func (m *model) deletePathLines(width int) []string {
	var lines []string
	for _, target := range m.action.chosen() {
		line := m.deleteLabel(target.kind) + "  " + safe(target.path)
		lines = append(lines, strings.Split(ansi.Hardwrap(line, max(1, width-4), true), "\n")...)
	}
	return lines
}

func (m *model) cleanupResultLines(width int) []string {
	var lines []string
	for _, item := range m.cleanupResults {
		label := m.text("actions.result_skipped")
		if item.removed {
			label = m.text("actions.result_removed")
		} else if item.err != nil {
			label = m.text("actions.result_failed")
		}
		line := label + "  " + safe(item.target.path)
		lines = append(lines, strings.Split(ansi.Hardwrap(line, max(1, width-4), true), "\n")...)
	}
	return lines
}

func (m *model) menuLine(focused bool, label string) string {
	if focused {
		return m.skin.Selected.Render("› " + label)
	}
	return "  " + label
}
