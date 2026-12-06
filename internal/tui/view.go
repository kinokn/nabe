package tui

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"nabe/internal/recording"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

func safe(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func clip(value string, width int) string {
	return ansi.Truncate(value, max(0, width), "…")
}

func fit(value string, width int) string {
	value = clip(value, width)
	return value + strings.Repeat(" ", max(0, width-ansi.StringWidth(value)))
}

func columns(left, right string, width int) string {
	if width < 4 {
		return fit(left, width)
	}
	right = clip(right, width-3)
	if right == "" {
		return fit(left, width)
	}
	return fit(left, max(0, width-ansi.StringWidth(right)-2)) + "  " + right
}

func tone(label string, color lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(color).Render(label)
}

func (m *model) dotState(status string) string {
	switch status {
	case "done":
		return tone(m.text("task.done"), m.skin.Colors.Success)
	case "ready":
		return tone(m.text("task.ready"), m.skin.Colors.Pending)
	case "recent":
		return tone(m.text("task.recent"), m.skin.Colors.Muted)
	case "danmaku-only":
		return tone(m.text("task.danmaku_only"), m.skin.Colors.Muted)
	case "output-only":
		return tone(m.text("task.output_only"), m.skin.Colors.Muted)
	case "loading":
		return tone(m.text("detail.loading"), m.skin.Colors.Muted)
	case "unavailable":
		return tone(m.text("detail.unavailable"), m.skin.Colors.Warning)
	case "conflict":
		return tone(m.text("task.conflict"), m.skin.Colors.Error)
	case "running":
		return tone(m.text("task.encoding"), m.skin.Colors.Focus)
	case "queued":
		return tone(m.text("task.queued"), m.skin.Colors.Pending)
	case "interrupted":
		return tone(m.text("task.interrupted"), m.skin.Colors.Error)
	case "failed":
		return tone(m.text("task.failed"), m.skin.Colors.Error)
	case "skipped":
		return tone(m.text("task.skipped"), m.skin.Colors.Muted)
	default:
		return "–"
	}
}

func (m *model) recordingStatus(r *recording.Recording) string {
	if !m.cleanup {
		if j := m.jobs[r.Path]; j != nil && (j.status == "queued" || j.status == "running" ||
			j.status == "failed" && m.canEncode(r, false)) {
			return j.status
		}
	}
	switch {
	case r.Source.Info == nil && r.Danmaku.Info == nil && r.Output.Info == nil:
		if m.scanErr != nil {
			return "unavailable"
		}
		return "loading"
	case r.OutputOnly():
		return "output-only"
	case r.DanmakuOnly():
		return "danmaku-only"
	case r.Conflict || r.Blocked || (m.config.Danmaku && r.Danmaku.State == recording.DanmakuConflict):
		return "conflict"
	case r.Output.Verification == recording.Verified:
		return "done"
	case r.Recent || (m.config.Danmaku && r.Danmaku.Recent):
		return "recent"
	default:
		return "ready"
	}
}

func (m *model) panel(title string, lines []string, width, height int, focused bool) string {
	return m.panelWithStatus(title, "", lines, width, height, focused)
}

func (m *model) panelWithStatus(title, status string, lines []string, width, height int, focused bool) string {
	inner := max(1, width-4)
	border := m.skin.Colors.Border
	if focused {
		border = m.skin.Colors.Focus
	}
	text := make([]string, 0, height-2)
	status = clip(status, inner-ansi.StringWidth(title)-2)
	header := columns(m.skin.Secondary.Bold(true).Render(title), status, inner)
	text = append(text, m.skin.Body.Render(" "+header+" "))
	for i := 1; i < height-2; i++ {
		line := ""
		if i-1 < len(lines) {
			line = lines[i-1]
		}
		text = append(text, m.skin.Body.Render(" "+fit(line, inner)+" "))
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(border).
		BorderBackground(m.skin.Colors.Background).Render(strings.Join(text, "\n"))
}

func (m *model) bar(fraction float64, width int) string {
	width = max(1, width)
	full := int(math.Round(max(0, min(1, fraction)) * float64(width)))
	return tone(strings.Repeat("━", full), m.skin.Colors.Accent) + tone(strings.Repeat("─", width-full), m.skin.Colors.Border)
}

func FormatSize(bytes int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	value := float64(bytes)
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", bytes)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

func clock(seconds float64) string {
	if seconds <= 0 || math.IsInf(seconds, 0) || math.IsNaN(seconds) {
		return "—"
	}
	return (time.Duration(seconds * float64(time.Second)).Round(time.Second)).String()
}

func (m *model) savings(before, after int64) string {
	if before == 0 {
		return "—"
	}
	rate := (1 - float64(after)/float64(before)) * 100
	if rate < 0 {
		return m.text("storage.larger", -rate)
	}
	return m.text("storage.saved", rate)
}

func (m *model) wide() bool { return m.width >= 86 && m.height >= 20 }

func (m *model) detailWidth() int {
	if m.wide() {
		return m.width - m.width*60/100 - 4
	}
	return m.width - 4
}

func (m *model) detailView(width int) string {
	status := ""
	if n := m.current(); n != nil && n.record != nil {
		status = m.dotState(m.recordingStatus(n.record))
	}
	height := m.treeHeight()
	lines := pageLines(m.detailLines(width-4), m.detailScroll, height-3)
	return m.panelWithStatus(m.text("panel.details"), status, lines, width, height, m.focus == detailPanel)
}

func (m *model) queueHeight() int {
	if len(m.jobOrder) == 0 {
		return 5
	}
	return min(9, max(7, m.height/3))
}

func (m *model) bodyHeight() int { return max(5, m.height-5) }

func (m *model) treeHeight() int {
	if m.wide() {
		return m.bodyHeight() - m.queueHeight()
	}
	return m.bodyHeight() - 2
}

func (m *model) treePage() int { return max(1, m.treeHeight()-4) }

func (m *model) queuePage() int {
	height := m.treeHeight()
	if m.wide() {
		height = m.queueHeight()
	}
	return max(1, height-6)
}

func (m *model) modal(width int) (title string, lines []string, active bool) {
	switch {
	case m.exiting:
		return m.text("ui.quit"), wrap(m.text("ui.stop_the_running_batch_and_quit"), width), true
	case m.canceling:
		return m.text("ui.cancel_batch"), wrap(m.text("ui.stop_the_running_batch"), width), true
	case m.confirm != nil:
		return m.text("ui.confirm_encode"), pageLines(m.encodingLines(width), m.confirmScroll, m.modalPage()), true
	case m.action != nil:
		return m.text("actions.confirm_permanent_deletion"), m.actionDialog(width), true
	case m.picker != nil:
		key := "picker.source_title"
		if m.picker.output {
			key = "picker.output_title"
		}
		return m.text(key), m.pickerLines(width), true
	case m.settings != nil:
		key := "settings.title"
		if m.settings.directories {
			key = "settings.directories"
		}
		return m.text(key), m.settingsLines(width), true
	}
	switch {
	case m.help:
		title = m.text("ui.keyboard_shortcuts")
	case m.cleanupResults != nil:
		title = m.text("actions.results")
	case m.historyPath != "":
		title = m.text("ui.history")
	case m.logPath != "":
		title = m.text("ui.task_log_last_128_kib")
	default:
		return "", nil, false
	}
	return title, pageLines(m.overlayLines(width), m.logScroll, m.modalPage()), true
}

func (m *model) selectionSummary() string {
	var size int64
	if !m.cleanup {
		for path := range m.selected {
			if r, ok := m.records[path]; ok {
				size += r.Source.Stamp.Size
			}
		}
		return m.text("footer.selected", len(m.selected), FormatSize(size))
	}
	counted := make(map[string]bool, len(m.cleanupSelected))
	for _, n := range m.index {
		for _, file := range n.children {
			if m.cleanupSelected[file.path] && !counted[file.path] {
				size += file.file.Stamp.Size
				counted[file.path] = true
			}
		}
	}
	return m.text("footer.cleanup_selected", len(m.cleanupSelected), FormatSize(size))
}

func (m *model) footer(width int) []string {
	hint := "footer.tree"
	switch {
	case m.deleting:
		hint = "footer.deleting"
	case m.action != nil:
		hint = "footer.delete_confirm"
	case m.confirm != nil || m.exiting || m.canceling:
		hint = "footer.confirm"
	case m.searching:
		hint = "footer.search"
	case m.picker != nil:
		hint = "footer.picker"
	case m.settings != nil:
		hint = "footer.settings"
	case m.logPath != "" || m.help || m.historyPath != "" || m.cleanupResults != nil:
		hint = "footer.scroll"
	case m.focus == queuePanel:
		hint = "footer.queue"
	case m.focus == detailPanel:
		hint = "footer.details"
	}
	last := m.text(hint)
	if m.dependencyManager != nil && !m.checkingDependencies && m.dependencies.Missing() > 0 {
		warning := m.text("footer.missing")
		if width < 48 {
			last = m.text("footer.help_short")
		}
		last = columns(last, tone(warning, m.skin.Colors.Warning), width)
	}
	summary := m.selectionSummary()
	status := safe(m.text(m.status, m.statusArgs...))
	if status != "" {
		summary = columns(summary, clip(status, max(width/2, width-ansi.StringWidth(summary)-2)), width)
	}
	return []string{m.skin.Body.Render(fit(summary, width)), m.skin.Body.Render(fit(last, width))}
}

func (m *model) View() string {
	if m.setup != nil {
		return m.setupView()
	}
	width := max(1, m.width)
	if width < 24 || m.height < 12 {
		return clip(m.text("ui.nabe_window_too_small"), width)
	}
	lines := m.header(width)
	if title, contents, active := m.modal(width - 4); active {
		height := min(m.modalHeight(), len(contents)+3)
		lines = append(lines, m.panel(title, contents, width, height, true))
		for i := height; i < m.modalHeight(); i++ {
			lines = append(lines, m.skin.Body.Render(fit("", width)))
		}
		if m.updates != nil {
			progress := m.activeProgress(width)
			if len(progress) == 1 {
				progress = append(progress, m.batchSummary())
			}
			for _, line := range progress {
				lines = append(lines, m.skin.Body.Render(fit(line, width)))
			}
		}
	} else if m.wide() {
		leftWidth, rightWidth := width*60/100, width-width*60/100
		left := m.panel(m.text("panel.recordings"), m.treeLines(leftWidth-4), leftWidth, m.treeHeight(), m.focus == treePanel)
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, left, m.detailView(rightWidth)))
		lines = append(lines, m.panel(m.text("panel.queue"), m.queueLines(width-4), width, m.queueHeight(), m.focus == queuePanel))
	} else {
		switch m.focus {
		case treePanel:
			lines = append(lines, m.panel(m.text("panel.recordings"), m.treeLines(width-4), width, m.treeHeight(), true))
		case detailPanel:
			lines = append(lines, m.detailView(width))
		case queuePanel:
			lines = append(lines, m.panel(m.text("panel.queue"), m.queueLines(width-4), width, m.treeHeight(), true))
		}
		progress := m.activeProgress(width)
		if len(progress) == 1 {
			progress = append(progress, m.batchSummary())
		}
		for _, line := range progress {
			lines = append(lines, m.skin.Body.Render(fit(line, width)))
		}
	}
	lines = append(lines, m.footer(width)...)
	return strings.Join(lines, "\n")
}
