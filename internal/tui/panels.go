package tui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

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
			if !m.cleanup && m.redoSelected[n.path] && m.canEncode(n.record, true) {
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
	fullpath := append([]string{m.text("detail.fullpath")}, wrap(safe(n.path), width)...)
	if n.record == nil {
		return fullpath
	}
	r := n.record
	lines := []string{m.skin.Accent.Render(clip(safe(filepath.Base(n.path)), width))}
	lines = append(lines, m.filePresence(r, width)...)
	lines = append(lines, "")
	field := func(label, value string) {
		if ansi.StringWidth(label)+2+ansi.StringWidth(value) <= width {
			lines = append(lines, columns(label, value, width))
			return
		}
		lines = append(lines, label)
		for _, part := range wrap(value, width) {
			lines = append(lines, strings.Repeat(" ", max(0, width-ansi.StringWidth(part)))+part)
		}
	}
	source := m.skin.Accent.Render(m.text("detail.source"))
	if r.Source.Present() {
		field(source, FormatSize(r.Source.Stamp.Size))
		if video := m.detail.info.Video(); m.detail.path == r.Source.Path && video.Codec != "" {
			field(m.text("detail.video"), m.text("detail.dimensions", video.Width, video.Height, strings.ToUpper(video.Codec)))
			field(m.text("detail.fps"), videoFPS(video.FPS))
			field(m.text("detail.duration"), clock(m.detail.info.Duration()))
		} else if r.Source.Info != nil {
			label := "detail.loading"
			if m.detail.err != nil || m.config.Tool("ffprobe") == "" {
				label = "detail.unavailable"
			}
			field(m.text("detail.video"), m.text(label))
		}
	} else {
		field(source, m.text("detail.missing"))
	}
	switch r.Danmaku.State {
	case recording.DanmakuEmpty:
		field(m.text("settings.danmaku"), m.text("detail.danmaku_empty"))
	case recording.DanmakuConflict:
		field(m.text("settings.danmaku"), m.text("detail.danmaku_conflict"))
	}

	lines = append(lines, "")
	output := m.skin.Accent.Render(m.text("detail.output"))
	if r.Output.Present() {
		label := "detail.output_unverified"
		switch r.Output.Verification {
		case recording.Verified:
			label = "detail.output_verified"
		case recording.Invalid:
			label = "detail.output_invalid"
		}
		field(output, m.text(label))
		field(m.text("detail.size"), FormatSize(r.Output.Stamp.Size))
		if r.Source.Present() && r.Output.Verification == recording.Verified {
			field(m.text("detail.storage"), m.savings(r.Source.Stamp.Size, r.Output.Stamp.Size))
		}
	} else {
		field(output, m.text("detail.missing"))
	}
	return append(append(lines, ""), fullpath...)
}

func (m *model) filePresence(r *recording.Recording, width int) []string {
	var lines []string
	var line string
	for _, file := range []struct {
		label   string
		present bool
	}{
		{"detail.has_video", r.Source.Present()},
		{"settings.danmaku", r.Danmaku.Present()},
		{"detail.has_encoded", r.Output.Present()},
	} {
		mark, color := "[ ]", m.skin.Colors.Warning
		if file.present {
			mark, color = "[x]", m.skin.Colors.Success
		}
		entry := tone(mark+m.text(file.label), color)
		if line != "" && ansi.StringWidth(line)+1+ansi.StringWidth(entry) > width {
			lines, line = append(lines, line), ""
		}
		if line != "" {
			line += " "
		}
		line += entry
	}
	return append(lines, line)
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
		metrics = fmt.Sprintf("%.1f fps %.2f× %s ETA %s", j.fps, j.speed, percent, eta)
	}
	name := tone("› ", m.skin.Colors.Focus) + safe(filepath.Base(j.path))
	if ansi.StringWidth(metrics) > width {
		return wrap(metrics, width)
	}
	if width < 58 {
		return []string{clip(name, width), metrics}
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
