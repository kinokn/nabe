package tui

import (
	"context"
	"strings"

	"nabe/internal/cleanup"
	"nabe/internal/recording"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type deleteReview struct {
	records          []recording.Recording
	targets          []cleanup.Target
	loading, approve bool
	scroll           int
	err              error
}

type targetsMsg struct {
	action  *deleteReview
	targets []cleanup.Target
	err     error
}

type deletedMsg struct {
	results []cleanup.Result
	err     error
}

func (m *model) openCleanup() tea.Cmd {
	if len(m.cleanupSelected) == 0 {
		m.notify("status.no_selection")
		return nil
	}
	if m.fileBusy() {
		m.notify("status.wait")
		return nil
	}
	selected := make(map[string]bool, len(m.cleanupSelected))
	for path := range m.cleanupSelected {
		selected[path] = true
	}
	action := &deleteReview{loading: true}
	for _, n := range m.index {
		for _, file := range n.children {
			if selected[file.path] && file.file.Info != nil {
				action.records = append(action.records, *n.record)
				break
			}
		}
	}
	m.action = action
	c := m.config
	return func() tea.Msg {
		targets, err := cleanup.Plan(c, action.records, selected)
		return targetsMsg{action: action, targets: targets, err: err}
	}
}

func (m *model) deleteKey(key string) tea.Cmd {
	a := m.action
	switch key {
	case "esc":
		m.action = nil
	case "h", "left":
		a.approve = false
	case "l", "right":
		if a.err == nil && !a.loading {
			a.approve = true
		}
	case "tab", "shift+tab":
		if a.err == nil && !a.loading {
			a.approve = !a.approve
		}
	case "enter":
		if !a.approve {
			m.action = nil
			return nil
		}
		if len(a.targets) == 0 || m.fileBusy() || m.scanErr != nil {
			m.action = nil
			m.notify("status.wait")
			return nil
		}
		m.action, m.deleting = nil, true
		c, db, roots := m.config, m.db, m.roots()
		return func() tea.Msg {
			results, err := cleanup.Execute(c, a.records, a.targets)
			for _, result := range results {
				if result.Removed && db != nil {
					_ = db.InvalidateScan(context.Background(), roots)
					break
				}
			}
			return deletedMsg{results: results, err: err}
		}
	default:
		a.scroll = moveCursor(key, a.scroll, len(m.deletePathLines(m.width-4)), max(1, m.modalPage()-2))
	}
	return nil
}

func (m *model) onDeleted(msg deletedMsg) tea.Cmd {
	m.deleting = false
	count := 0
	for _, result := range msg.results {
		if result.Removed {
			count++
			delete(m.cleanupSelected, result.Target.Path)
		}
	}
	m.cleanupResults, m.logScroll = msg.results, 0
	if msg.err != nil {
		m.notify("status.delete_error", count, msg.err)
	} else {
		m.notify("status.deleted", count)
	}
	return m.refreshAfterOperation()
}

func (m *model) deleteLabel(kind cleanup.Kind) string {
	switch kind {
	case cleanup.Source:
		return m.text("actions.original_video")
	case cleanup.Danmaku:
		return m.text("actions.original_xml")
	default:
		return m.text("actions.encoded_mp4")
	}
}

func (m *model) deletePathLines(width int) []string {
	var lines []string
	for _, target := range m.action.targets {
		label := m.deleteLabel(target.Kind) + "  " + FormatSize(target.Stamp.Size) + "  " + safe(target.Path)
		lines = append(lines, wrap(label, width)...)
		for _, risk := range []struct {
			flag cleanup.Risk
			key  string
		}{
			{cleanup.UnencodedOriginal, "actions.risk_original"},
			{cleanup.OnlyVideo, "actions.risk_only"},
			{cleanup.BothVideos, "actions.risk_both"},
		} {
			if target.Risk&risk.flag != 0 {
				for _, line := range wrap(m.text(risk.key), width) {
					lines = append(lines, tone(line, m.skin.Colors.Warning))
				}
			}
		}
	}
	return lines
}

func (m *model) actionDialog(width int) []string {
	a := m.action
	if a.loading {
		return []string{m.text("actions.checking_files")}
	}
	if a.err != nil {
		return wrap(safe(a.err.Error()), width)
	}
	var size int64
	for _, t := range a.targets {
		size += t.Stamp.Size
	}
	buttons := m.menuLine(!a.approve, m.text("actions.cancel")) + "  " +
		m.menuLine(a.approve, tone(m.text("actions.delete"), m.skin.Colors.Error))
	lines := []string{m.text("actions.delete_summary", len(a.targets), FormatSize(size)), buttons}
	return append(lines, pageLines(m.deletePathLines(width), a.scroll, max(1, m.modalPage()-2))...)
}

func (m *model) cleanupResultLines(width int) []string {
	var lines []string
	for _, item := range m.cleanupResults {
		label := m.text("actions.result_skipped")
		if item.Removed {
			label = m.text("actions.result_removed")
		} else if item.Err != nil {
			label = m.text("actions.result_failed")
		}
		lines = append(lines, wrap(label+"  "+safe(item.Target.Path), width)...)
		if item.Err != nil {
			lines = append(lines, wrap(safe(item.Err.Error()), width)...)
		}
	}
	return lines
}

func (m *model) menuLine(focused bool, label string) string {
	if focused {
		return m.skin.Selected.Render("› " + label)
	}
	return "  " + label
}

func wrap(value string, width int) []string {
	return strings.Split(ansi.Hardwrap(value, max(1, width), true), "\n")
}
