package tui

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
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
	right = clip(right, max(0, width-3))
	return fit(left, max(0, width-ansi.StringWidth(right)-2)) + "  " + right
}

func tone(label string, color lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(color).Render(label)
}

func (m *model) dotState(status string) string {
	switch status {
	case "done":
		return tone(m.text("task.done"), m.skin.Colors.Success)
	case "pending":
		return tone(m.text("task.ready"), m.skin.Colors.Pending)
	case "recent":
		return tone(m.text("task.recent"), m.skin.Colors.Muted)
	case "no-xml":
		return tone(m.text("task.video_only"), m.skin.Colors.Pending)
	case "danmaku-only":
		return tone(m.text("task.danmaku_only"), m.skin.Colors.Muted)
	case "output-only":
		return tone(m.text("task.output_only"), m.skin.Colors.Muted)
	case "blocked":
		return tone(m.text("task.blocked"), m.skin.Colors.Error)
	case "dependency":
		return tone(m.text("task.dependency"), m.skin.Colors.Warning)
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

func fileStatus(f recording.Recording) string {
	switch {
	case f.OutputOnly():
		return "output-only"
	case f.DanmakuOnly():
		return "danmaku-only"
	case f.Conflict:
		return "conflict"
	case f.Blocked || (f.Output.Present() && f.Output.Verification != recording.Verified):
		return "blocked"
	case f.Output.Verification == recording.Verified:
		return "done"
	case f.Recent:
		return "recent"
	case f.Danmaku.State != recording.DanmakuPresent:
		return "no-xml"
	default:
		return "pending"
	}
}

func (m *model) recordingStatus(f *recording.Recording) string {
	if m.cleanup {
		return fileStatus(*f)
	}
	if j := m.jobs[f.Path]; j != nil {
		if j.status == "queued" || j.status == "running" || (j.status == "failed" && f.Selectable()) {
			return j.status
		}
	}
	if f.Selectable() && m.encodeBlocker(f) != "" {
		return "dependency"
	}
	return fileStatus(*f)
}

func (m *model) panel(title string, lines []string, width, height int, focused bool) string {
	inner := max(1, width-4)
	border := m.skin.Colors.Border
	if focused {
		border = m.skin.Colors.Focus
	}
	text := make([]string, 0, height-2)
	text = append(text, m.skin.Body.Render(" "+fit(m.skin.Secondary.Bold(true).Render(title), inner)+" "))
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

func ratio(current, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(current) / float64(total)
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

func (m *model) wide() bool { return m.width >= 96 && m.height >= 20 }
func (m *model) queueHeight() int {
	if len(m.jobOrder) == 0 {
		return 5
	}
	return min(9, max(6, m.height/3))
}
func (m *model) bodyHeight() int { return max(5, m.height-5) }
func (m *model) treeHeight() int {
	if m.wide() {
		return m.bodyHeight() - m.queueHeight()
	}
	return m.bodyHeight() - 1
}
func (m *model) treePage() int { return max(1, m.treeHeight()-6) }
func (m *model) queuePage() int {
	if !m.wide() {
		return max(1, m.bodyHeight()-7)
	}
	return max(1, m.queueHeight()-5)
}
func (m *model) modalPage() int { return max(1, m.bodyHeight()-5) }

func windowTop(top, cursor, count int) int {
	return max(0, min(top, cursor), cursor-count+1)
}

func (m *model) header(width int) []string {
	var stats totals
	if m.tree != nil {
		stats = m.tree.stats
	}
	scope := m.directory
	switch {
	case m.browsePath != "":
		scope = m.browsePath
	case m.scan != nil:
		scope = m.scanTarget
	case scope == "":
		scope = m.settings.Initial
	}
	title := m.skin.Accent.Render("Nabe") + "  " + m.skin.Muted.Render("v"+m.version)
	root := m.text("header.root")
	if scope != "" {
		limit := max(1, width-ansi.StringWidth(title)-ansi.StringWidth(root)-3)
		path := safe(scope)
		if excess := ansi.StringWidth(path) - limit; excess > 0 {
			path = ansi.TruncateLeft(path, excess+1, "…")
		}
		root += " " + path
	}
	fraction := ratio(stats.done, stats.total)
	percent := fmt.Sprintf("%.1f%%", 100*fraction)
	counts := m.text("header.counts", stats.total, stats.done, stats.total-stats.done)
	if ansi.StringWidth(counts)+ansi.StringWidth(percent)+2 > width {
		counts = m.text("header.counts_compact", stats.total, stats.done, stats.total-stats.done)
	}
	scanning := ""
	if m.scan != nil {
		scanning = "  " + m.spinner.View()
		if width >= 80 {
			scanning = "  " + m.text("header.scanning", m.spinner.View(), m.scanCount)
		}
		if m.tree != nil && m.directory == m.scanTarget {
			scanning += "  " + m.text("header.cached")
		}
	} else if m.persistence != nil && m.tree != nil && !m.scanReady {
		scanning = "  " + m.text("header.cached")
	}
	widthForBar := min(16, width-ansi.StringWidth(counts)-ansi.StringWidth(percent)-3-ansi.StringWidth(scanning))
	progress := percent
	if widthForBar >= 3 {
		progress = m.bar(fraction, widthForBar) + " " + percent
	}
	summary := counts + "  " + progress + m.skin.Muted.Render(scanning)
	return []string{
		m.skin.Body.Render(fit(columns(title, m.skin.Secondary.Render(root), width), width)),
		m.skin.Body.Render(fit(summary, width)),
	}
}

func (m *model) treeLines(width int) []string {
	encode, cleanup := m.text("mode.encode"), m.text("mode.cleanup")
	if m.cleanup {
		cleanup = m.skin.Accent.Render("[" + cleanup + "]")
	} else {
		encode = m.skin.Accent.Render("[" + encode + "]")
	}
	mode := "m  " + encode + "  " + cleanup
	if !m.cleanup {
		mode = columns(mode, "c  "+m.text("codec."+string(m.codec)), width)
	}
	filters := []string{m.text("filter.all"), m.text("filter.done"), m.text("filter.todo")}
	for i, label := range filters {
		label = fmt.Sprintf("%d %s", i+1, label)
		if i == m.filter {
			filters[i] = m.skin.Accent.Render("[" + label + "]")
		} else {
			filters[i] = m.skin.Secondary.Render(label)
		}
	}
	lines := []string{mode, strings.Join(filters, "   ")}
	if m.searching {
		lines = append(lines, m.search.View())
	} else if m.query != "" {
		lines = append(lines, m.skin.Secondary.Render("/ "+safe(m.query)))
	} else {
		if n := len(m.rows); n > 0 {
			lines = append(lines, m.skin.Muted.Render(fmt.Sprintf("%d / %d", m.cursor+1, n)))
		} else {
			lines = append(lines, m.skin.Muted.Render(m.text("ui.no_matching_recordings")))
		}
	}
	top := windowTop(m.top, m.cursor, m.treePage())
	for i := top; i < min(top+m.treePage(), len(m.rows)); i++ {
		row := m.rows[i]
		n := row.node
		mark := m.mark(m.availablePaths(n.pending))
		if m.cleanup {
			mark = "   "
			if n.file != nil {
				mark = "[ ]"
				if m.cleanupSelected[n.path] {
					mark = "[x]"
				}
			}
		}
		prefix := strings.Repeat("  ", min(row.depth, max(0, (width-19)/2))) + mark + " "
		name := safe(filepath.Base(n.path))
		var state string
		if n.file == nil {
			arrow := "▸ "
			if m.expanded[n.path] || m.query != "" {
				arrow = "▾ "
			}
			name = arrow + name
			state = m.skin.Secondary.Render(fmt.Sprintf("%d/%d", n.stats.done, n.stats.total))
		} else {
			state = m.dotState(m.recordingStatus(n.file))
		}
		if i == m.cursor && m.focus == treePanel {
			name = m.skin.Selected.Render(clip(prefix+name, max(1, width-ansi.StringWidth(state)-2)))
		} else {
			name = prefix + name
		}
		lines = append(lines, columns(name, state, width))
	}
	return lines
}

func (m *model) detailLines(width int) []string {
	n := m.current()
	if n == nil {
		return []string{m.skin.Muted.Render(m.text("ui.select_a_recording_or_directory"))}
	}
	lines := []string{m.skin.Accent.Render(clip(safe(filepath.Base(n.path)), width))}
	if n.file == nil {
		return append(lines,
			m.text("detail.completed", n.stats.done, n.stats.total),
			m.text("detail.ready", len(m.availablePaths(n.pending))),
			m.text("detail.source")+FormatSize(n.stats.input),
			m.text("detail.encoded")+FormatSize(n.stats.matchedInput)+" → "+FormatSize(n.stats.output),
			m.text("detail.storage")+m.savings(n.stats.matchedInput, n.stats.output),
		)
	}
	f := n.file
	lines = append(lines, m.dotState(m.recordingStatus(f)))
	if !f.Source.Present() {
		if f.OutputOnly() {
			lines = append(lines, m.text("detail.output")+FormatSize(f.Output.Stamp.Size))
		}
		return append(lines, strings.Split(ansi.Hardwrap(safe(f.Path), max(1, width), true), "\n")...)
	}
	if !m.cleanup && f.Selectable() {
		if tool := m.encodeBlocker(f); tool != "" {
			lines = append(lines, tone(m.text("status.dependencies_encode", tool), m.skin.Colors.Warning))
		}
	}
	if relative, err := filepath.Rel(m.root, filepath.Dir(n.path)); err == nil && relative != "." {
		lines = append(lines, m.skin.Muted.Render(clip(safe(relative), width)))
	}
	lines = append(lines,
		"",
		m.text("detail.source")+FormatSize(f.Source.Stamp.Size),
	)
	if f.Output.Verification == recording.Verified {
		lines = append(lines, m.text("detail.output")+FormatSize(f.Output.Stamp.Size), m.text("detail.storage")+m.savings(f.Source.Stamp.Size, f.Output.Stamp.Size))
	}
	if f.Output.Present() {
		lines = append(lines, m.skin.Muted.Render(m.text("detail.output_name")+safe(filepath.Base(f.Output.Path))))
	}
	for _, output := range f.OtherOutputs {
		lines = append(lines, m.skin.Muted.Render(m.text("detail.output_name")+safe(filepath.Base(output.Path))))
	}
	switch {
	case m.detail.err != nil:
		lines = append(lines, m.text("detail.video")+m.skin.Muted.Render(m.text("detail.unavailable")))
	case m.detail.info.Video().Codec != "":
		video := m.detail.info.Video()
		lines = append(lines, m.text("detail.dimensions", video.Width, video.Height, strings.ToUpper(video.Codec)),
			m.text("detail.fps")+videoFPS(video.FPS))
		duration, _ := strconv.ParseFloat(m.detail.info.Format.Duration, 64)
		lines = append(lines, m.text("detail.duration")+clock(duration))
	default:
		label := "detail.loading"
		if (!m.scanReady && m.scan == nil) || m.config.Tool("ffprobe") == "" {
			label = "detail.unavailable"
		}
		lines = append(lines, m.text("detail.video")+m.skin.Muted.Render(m.text(label)))
	}
	return lines
}

func (m *model) helpLines() []string {
	return []string{
		m.text("help.panels"),
		m.text("help.move"),
		m.text("help.tree"),
		m.text("help.select"),
		m.text("help.search"),
		m.text("help.filter"),
		m.text("help.enter"),
		m.text("help.mode"),
		m.text("help.codec"),
		m.text("help.scan"),
		m.text("help.cache"),
		m.text("help.history"),
		m.text("help.retry"),
		m.text("help.dependencies"),
		m.text("help.language"),
		m.text("help.quit"),
	}
}

func videoFPS(value string) string {
	first, last, ok := strings.Cut(value, "/")
	if !ok {
		return "—"
	}
	a, _ := strconv.ParseFloat(first, 64)
	b, _ := strconv.ParseFloat(last, 64)
	if b <= 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f fps", a/b)
}

func (m *model) activeProgress(width int) []string {
	j := m.jobs[m.active]
	if j == nil {
		if m.stopping {
			return []string{tone(m.text("progress.stopping"), m.skin.Colors.Pending)}
		}
		if m.updates != nil {
			return []string{m.skin.Secondary.Render(m.text("progress.starting"))}
		}
		return []string{m.skin.Secondary.Render(m.text("progress.idle"))}
	}
	percent, eta := "—", "—"
	fraction := 0.0
	if j.duration > 0 {
		fraction = min(0.999, max(0, j.seconds/j.duration))
		percent = fmt.Sprintf("%.1f%%", 100*fraction)
		if j.speed > 0 && j.seconds < j.duration {
			eta = clock((j.duration - j.seconds) / j.speed)
		}
	}
	metrics := m.text("progress.preparing")
	if j.fps > 0 || j.speed > 0 || j.seconds > 0 {
		metrics = fmt.Sprintf("%s   %.1f FPS   %.2f×   ETA %s", percent, j.fps, j.speed, eta)
		if fraction >= 0.998 {
			metrics += m.text("progress.muxing")
		}
	}
	name := tone("› ", m.skin.Colors.Focus) + safe(filepath.Base(j.path))
	if width < 58 {
		return []string{clip(name, width), clip(metrics, width)}
	}
	return []string{columns(name, metrics, width), m.bar(fraction, width)}
}

func (m *model) queueLines(width int) []string {
	lines := m.activeProgress(width)
	if len(m.jobOrder) == 0 {
		return append(lines, m.skin.Muted.Render(m.text("queue.empty")))
	}
	top := windowTop(m.jobTop, m.jobCursor, m.queuePage())
	for i := top; i < min(len(m.jobOrder), top+m.queuePage()); i++ {
		j := m.jobs[m.jobOrder[i]]
		name := safe(filepath.Base(j.path))
		prefix := "  "
		if i == m.jobCursor {
			prefix = "› "
			if m.focus == queuePanel {
				name = m.skin.Selected.Render(name)
			}
		}
		lines = append(lines, columns(prefix+name, m.dotState(j.status), width))
	}
	return lines
}

func (m *model) modal(width int) (title string, lines []string, active bool) {
	switch {
	case m.exiting:
		return m.text("ui.quit"), []string{m.text("ui.stop_the_running_batch_and_quit"), m.text("confirm.hint")}, true
	case m.confirm != nil:
		hint := m.text("confirm.hint")
		codec := m.text("detail.encoder") + m.confirm[0].videoCodec().Encoder()
		if len(m.confirm) == 1 && m.confirm[0].result != "" {
			request := m.confirm[0]
			policy := "confirm.numbered"
			if m.config.OverwriteOutput {
				policy = "confirm.replace"
			}
			notes := []string{safe(filepath.Base(request.path)), codec, m.text(policy)}
			if n := m.index[request.path]; n != nil && n.file != nil && n.file.Danmaku.State != recording.DanmakuPresent {
				notes = append(notes, m.text("confirm.redo_no_danmaku"))
			}
			return m.text("ui.confirm_re_encode"), append(notes, hint), true
		}
		plain := 0
		for _, request := range m.confirm {
			if n := m.index[request.path]; n != nil && n.file.Danmaku.State != recording.DanmakuPresent {
				plain++
			}
		}
		summary := m.text("confirm.encode_count", len(m.confirm))
		if plain > 0 {
			summary += m.text("confirm.no_danmaku", plain)
		}
		lines := []string{summary, codec}
		if m.config.OverwriteOutput {
			lines = append(lines, m.text("confirm.overwrite_collision"))
		}
		return m.text("ui.confirm_encode"), append(lines, hint), true
	case m.help:
		all := m.helpLines()
		return m.text("ui.keyboard_shortcuts"), all[m.logScroll:min(len(all), m.logScroll+m.modalPage()+2)], true
	case m.action != nil:
		title, lines := m.actionDialog(width)
		return title, lines, true
	case m.cleanupResults != nil:
		all := m.cleanupResultLines(width)
		start := min(m.logScroll, max(0, len(all)-m.modalPage()))
		return m.text("actions.results"), all[start:min(len(all), start+m.modalPage())], true
	case m.enteringRoot:
		return m.text("picker.path_title"), []string{
			m.rootInput.View(), m.text("picker.path_hint")}, true
	case m.historyPath != "":
		all := m.historyLines(width - 4)
		start := min(max(0, len(all)-m.modalPage()), m.logScroll)
		return m.text("ui.history"), all[start:min(len(all), start+m.modalPage()+2)], true
	case m.logPath != "":
		lines = []string{m.skin.Muted.Render(safe(m.logPath))}
		switch {
		case m.log.err != nil:
			lines = append(lines, tone(safe(m.log.err.Error()), m.skin.Colors.Error))
		case m.log.lines == nil:
			lines = append(lines, m.text("ui.loading_log"))
		default:
			for i := m.logScroll; i < min(len(m.log.lines), m.logScroll+m.modalPage()); i++ {
				lines = append(lines, safe(m.log.lines[i]))
			}
		}
		return m.text("ui.task_log_last_128_kib"), lines, true
	case m.browsePath != "":
		lines = []string{m.skin.Muted.Render(safe(m.browsePath))}
		scan := m.text("picker.scan")
		if m.startup && m.browsePath == m.settings.Initial {
			scan = m.text("picker.default")
		}
		options := []string{scan}
		if m.browsePath != m.root {
			options = append(options, m.text("picker.parent"))
		}
		for _, path := range m.dirs {
			options = append(options, safe(filepath.Base(path))+"/")
		}
		top := windowTop(m.browseTop, m.browseCursor, m.modalPage())
		for i := top; i < min(len(options), top+m.modalPage()); i++ {
			if i == m.browseCursor {
				lines = append(lines, m.skin.Selected.Render("› "+options[i]))
			} else {
				lines = append(lines, "  "+options[i])
			}
		}
		if m.startup {
			return m.text("picker.source_title"), lines, true
		}
		return m.text("picker.scan_title"), lines, true
	}
	return "", nil, false
}

func (m *model) footer(width int) []string {
	selected := m.selected
	if m.cleanup {
		selected = m.cleanupSelected
	}
	selectedSize := int64(0)
	for path := range selected {
		if n := m.index[path]; n != nil && n.file != nil {
			selectedSize += n.file.Source.Stamp.Size
		}
	}
	hint := m.text("footer.tree")
	switch {
	case m.deleting:
		hint = m.text("footer.deleting")
	case m.action != nil:
		hint = m.text("footer.delete_pick")
		if m.action.confirm {
			hint = m.text("footer.delete_confirm")
		}
	case m.confirm != nil || m.exiting:
		hint = m.text("footer.confirm")
	case m.searching:
		hint = m.text("footer.search")
	case m.enteringRoot:
		hint = m.text("footer.path")
	case m.browsePath != "":
		hint = m.text("footer.picker")
		if m.startup {
			hint = m.text("footer.startup")
		}
	case m.logPath != "" || m.help || m.historyPath != "" || m.cleanupResults != nil:
		hint = m.text("footer.scroll")
	case m.focus == queuePanel:
		hint = m.text("footer.queue")
	case m.focus == detailPanel:
		hint = m.text("footer.details")
	}
	last := m.skin.Secondary.Render(hint) + "  " + m.skin.Muted.Render(m.text("footer.quit"))
	if warning := m.dependencyWarning(); warning != "" {
		if width < 70 && m.action == nil && m.confirm == nil && !m.deleting && !m.exiting &&
			!m.searching && !m.enteringRoot && !m.help && m.logPath == "" && m.historyPath == "" && m.browsePath == "" {
			last = m.skin.Secondary.Render(m.text("footer.help_short")) + "  " + m.skin.Muted.Render(m.text("footer.quit"))
		}
		last = columns(last, warning, width)
	}
	selection := m.text("footer.selected", len(selected), FormatSize(selectedSize))
	if m.cleanup {
		selection = m.text("footer.cleanup_selected", len(selected))
	}
	return []string{
		m.skin.Body.Render(fit(columns(selection, m.skin.Muted.Render(safe(m.text(m.status, m.statusArgs...))), width), width)),
		m.skin.Body.Render(fit(last, width)),
	}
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
	height := m.bodyHeight()
	if title, content, active := m.modal(width); active {
		lines = append(lines, m.panel(title, content, width, height, true))
	} else if m.wide() {
		leftWidth := width * 65 / 100
		rightWidth := width - leftWidth
		left := m.panel(m.text("panel.recordings"), m.treeLines(leftWidth-4), leftWidth, m.treeHeight(), m.focus == treePanel)
		right := m.panel(m.text("panel.details"), m.detailLines(rightWidth-4), rightWidth, m.treeHeight(), m.focus == detailPanel)
		lines = append(lines, lipgloss.JoinHorizontal(lipgloss.Top, left, right))
		lines = append(lines, m.panel(m.text("panel.queue"), m.queueLines(width-4), width, m.queueHeight(), m.focus == queuePanel))
	} else {
		switch m.focus {
		case treePanel:
			lines = append(lines, m.panel(m.text("panel.recordings"), m.treeLines(width-4), width, height-1, true))
		case detailPanel:
			lines = append(lines, m.panel(m.text("panel.details"), m.detailLines(width-4), width, height-1, true))
		case queuePanel:
			lines = append(lines, m.panel(m.text("panel.queue"), m.queueLines(width-4), width, height-1, true))
		}
		if m.focus != queuePanel {
			progress := m.activeProgress(width)
			if len(progress) > 1 && width < 58 {
				progress[0] = progress[1]
			}
			lines = append(lines, m.skin.Body.Render(fit(progress[0], width)))
		} else {
			lines = append(lines, m.skin.Body.Render(fit(m.skin.Muted.Render(m.text("footer.tab_tree")), width)))
		}
	}
	lines = append(lines, m.footer(width)...)
	return strings.Join(lines, "\n")
}
