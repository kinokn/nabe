package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"nabe/internal/cleanup"
	"nabe/internal/filesystem"
	"nabe/internal/recording"

	"github.com/charmbracelet/x/ansi"
)

func (m *model) modalHeight() int {
	if m.updates != nil {
		return m.bodyHeight() - 2
	}
	return m.bodyHeight()
}

func (m *model) modalPage() int { return max(1, m.modalHeight()-3) }

func windowTop(top, cursor, count int) int {
	return max(0, min(top, cursor), cursor-count+1)
}

func tail(value string, width int) string {
	if excess := ansi.StringWidth(value) - max(1, width); excess > 0 {
		return ansi.TruncateLeft(value, excess+1, "…")
	}
	return value
}

func (m *model) header(width int) []string {
	encode, cleanup := "1 "+m.text("mode.encode"), "2 "+m.text("mode.cleanup")
	if m.cleanup {
		cleanup = m.skin.Accent.Render("[" + cleanup + "]")
	} else {
		encode = m.skin.Accent.Render("[" + encode + "]")
	}
	title := m.skin.Accent.Render("nabe") + " v" + m.version + "  " + encode + "  " + cleanup
	scan := ""
	if m.scan != nil {
		scan = m.text("header.scanning")
		if width >= 62 && m.scanCount > 0 {
			scan += fmt.Sprintf(" %d", m.scanCount)
		}
	} else if m.scanErr != nil {
		scan = tone(m.text("header.cached"), m.skin.Colors.Warning)
	}
	source := m.text("paths.source") + " "
	output := m.text("paths.output") + " "
	profile := m.text("codec." + string(m.config.Codec))
	if width >= 48 {
		profile += " | " + m.text("settings.danmaku") + " " + m.danmakuLabel(m.config)
	}
	if width >= 62 {
		profile += fmt.Sprintf(" | CQ %d", m.config.Quality)
	}
	outputWidth := width - ansi.StringWidth(output) - ansi.StringWidth(profile) - 2
	if scan != "" && width < 41 {
		title = columns(title, "", width)
		source = columns(m.text("paths.source")+" "+tail(safe(m.config.Source), width-ansi.StringWidth(scan)-8), scan, width)
	} else {
		title = columns(title, scan, width)
		source += tail(safe(m.config.Source), width-ansi.StringWidth(source))
	}
	return []string{
		m.skin.Body.Render(fit(title, width)),
		m.skin.Body.Render(fit(source, width)),
		m.skin.Body.Render(fit(columns(output+tail(m.outputLabel(m.config), outputWidth), profile, width), width)),
	}
}

func (m *model) treeLines(width int) []string {
	filter := []string{"filter.all", "filter.done", "filter.todo"}[m.filter]
	label := m.text(filter)
	if m.searching {
		label = m.search.View()
	} else if m.query != "" {
		label += "  / " + safe(m.query)
	}
	lines := []string{label}
	if len(m.rows) == 0 {
		return append(lines, m.skin.Muted.Render(m.text("ui.no_matching_recordings")))
	}
	marks := m.selectionMarks()
	top := windowTop(m.top, m.cursor, m.treePage())
	for i := top; i < min(len(m.rows), top+m.treePage()); i++ {
		row := m.rows[i]
		n := row.node
		mark := selectionMark(marks[n].selected, marks[n].total)
		name := safe(filepath.Base(n.path))
		arrow, state := "  ", ""
		if n.file != nil {
			state = FormatSize(n.file.Stamp.Size)
		} else if n.record != nil {
			name = safe(filesystem.Stem(filepath.Base(n.path)))
			state = m.dotState(m.recordingStatus(n.record))
			if m.redoSelected[n.path] && !m.cleanup {
				state = m.text("task.redo")
			}
		}
		if n.record == nil || m.cleanup && n.file == nil && len(n.children) != 0 {
			arrow = "▸ "
			if m.treeOpen(n) {
				arrow = "▾ "
			}
		}
		indent := strings.Repeat("  ", min(row.depth, max(0, (width-19)/2)))
		name = indent + arrow + mark + " " + name
		if i == m.cursor && m.focus == treePanel {
			name = m.skin.Selected.Render(clip(name, max(1, width-ansi.StringWidth(state)-2)))
		}
		lines = append(lines, columns(name, state, width))
	}
	return lines
}

func (m *model) detailLines(width int) []string {
	n := m.current()
	if n == nil {
		return []string{m.text("ui.select_a_recording_or_directory")}
	}
	if n.record == nil {
		return wrap(safe(n.path), width)
	}
	r := n.record
	if n.file != nil {
		lines := []string{m.deleteLabel(n.file.Kind) + "  " + FormatSize(n.file.Stamp.Size)}
		if n.file.Info == nil {
			lines = append(lines, m.text("detail.cached"))
		}
		if n.file.Kind == cleanup.Output {
			lines = append(lines, m.outputState(r))
		}
		return append(lines, wrap(safe(n.path), width)...)
	}
	lines := []string{m.skin.Accent.Render(clip(safe(filepath.Base(n.path)), width)), m.dotState(m.recordingStatus(r))}
	if !r.Source.Present() {
		for _, file := range n.children {
			lines = append(lines, m.deleteLabel(file.file.Kind)+"  "+FormatSize(file.file.Stamp.Size))
		}
		return append(lines, wrap(safe(r.Path), width)...)
	}
	lines = append(lines, m.text("detail.source")+FormatSize(r.Source.Stamp.Size), m.outputState(r))
	if r.Output.Verification == recording.Verified {
		lines = append(lines, m.text("detail.storage")+m.savings(r.Source.Stamp.Size, r.Output.Stamp.Size))
	}
	danmaku := "detail.danmaku_missing"
	switch r.Danmaku.State {
	case recording.DanmakuPresent:
		danmaku = "detail.danmaku_present"
	case recording.DanmakuEmpty:
		danmaku = "detail.danmaku_empty"
	case recording.DanmakuConflict:
		danmaku = "detail.danmaku_conflict"
	}
	lines = append(lines, m.text("settings.danmaku")+"  "+m.text(danmaku))
	if m.detail.path == r.Source.Path && m.detail.info.Video().Codec != "" {
		video := m.detail.info.Video()
		lines = append(lines, m.text("detail.dimensions", video.Width, video.Height, strings.ToUpper(video.Codec)),
			m.text("detail.fps")+videoFPS(video.FPS), m.text("detail.duration")+clock(m.detail.info.Duration()))
	} else {
		label := "detail.loading"
		if r.Source.Info == nil || m.detail.err != nil || m.config.Tool("ffprobe") == "" {
			label = "detail.unavailable"
		}
		lines = append(lines, m.text("detail.video")+m.text(label))
	}
	if r.Source.Info == nil {
		lines = append(lines, m.text("detail.cached"))
	}
	lines = append(lines, wrap(safe(r.Source.Path), width)...)
	if r.Output.Present() {
		lines = append(lines, wrap(safe(r.Output.Path), width)...)
	}
	return lines
}

func (m *model) outputState(r *recording.Recording) string {
	label := "detail.output_pending"
	if r.Output.Present() {
		switch r.Output.Verification {
		case recording.Verified:
			label = "detail.output_verified"
		case recording.Invalid:
			label = "detail.output_invalid"
		default:
			label = "detail.output_unverified"
		}
		return m.text("detail.output") + m.text(label) + "  " + FormatSize(r.Output.Stamp.Size)
	}
	return m.text("detail.output") + m.text(label)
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
			return []string{m.text("progress.starting")}
		}
		return []string{m.text("progress.idle")}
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
		metrics = fmt.Sprintf("%s %.2f× ETA %s", percent, j.speed, eta)
		if width >= 53 {
			metrics += fmt.Sprintf(" %.1f fps", j.fps)
		}
	}
	name := tone("› ", m.skin.Colors.Focus) + safe(filepath.Base(j.path))
	if width < 58 {
		return []string{clip(name, width), clip(metrics, width)}
	}
	return []string{columns(name, metrics, width), m.bar(fraction, width)}
}

func (m *model) batchSummary() string {
	if len(m.batch) == 0 {
		return ""
	}
	done, failed := 0, 0
	for _, path := range m.batch {
		switch m.jobs[path].status {
		case "done", "skipped":
			done++
		case "failed", "interrupted":
			failed++
		}
	}
	return m.text("queue.summary", done, len(m.batch), failed)
}

func (m *model) queueLines(width int) []string {
	var lines []string
	if m.wide() {
		lines = m.activeProgress(width)
	}
	if summary := m.batchSummary(); summary != "" {
		lines = append(lines, summary)
	}
	if len(m.jobOrder) == 0 {
		if len(lines) == 0 {
			return m.activeProgress(width)
		}
		return lines
	}
	top := windowTop(m.jobTop, m.jobCursor, m.queuePage())
	for i := top; i < min(len(m.jobOrder), top+m.queuePage()); i++ {
		j := m.jobs[m.jobOrder[i]]
		name := safe(filepath.Base(j.path))
		if i == m.jobCursor {
			name = m.menuLine(m.focus == queuePanel, name)
		} else {
			name = "  " + name
		}
		lines = append(lines, columns(name, m.dotState(j.status), width))
	}
	return lines
}
