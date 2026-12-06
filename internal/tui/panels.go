package tui

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"nabe/internal/encoder"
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
	if n.record == nil {
		return append([]string{m.text("detail.path")}, wrap(safe(n.path), width)...)
	}
	r := n.record
	lines := wrap(safe(filepath.Base(n.path)), width)
	for i := range lines {
		lines[i] = m.skin.Accent.Render(lines[i])
	}
	lines = append(lines, m.filePresence(r, width)...)
	switch r.Danmaku.State {
	case recording.DanmakuEmpty:
		lines = append(lines, m.text("detail.danmaku_empty"))
	case recording.DanmakuConflict:
		lines = append(lines, m.text("detail.danmaku_conflict"))
	}
	if n.path == r.Danmaku.Path {
		lines = append(lines, m.text("detail.path"))
		lines = append(lines, wrap(safe(n.path), width)...)
	}

	lines = append(lines, "")
	lines = append(lines, m.mediaDetails("detail.source", sourceDetail, r.Source, width)...)
	lines = append(lines, "")
	return append(lines, m.mediaDetails("detail.output", outputDetail, r.Output.File, width)...)
}

func (m *model) mediaDetails(title string, slot detailSlot, file recording.File, width int) []string {
	var media encoder.Media
	if detail := &m.details[slot]; detail.file.Path == file.Path && detail.file.Stamp == file.Stamp {
		media = detail.info
	}
	video := media.Video()
	resolution, codec, size, path := "—", "—", "—", "—"
	if video.Width > 0 && video.Height > 0 {
		resolution = fmt.Sprintf("%d×%d", video.Width, video.Height)
	}
	if video.Codec != "" {
		codec = safe(strings.ToUpper(video.Codec))
	}
	if file.Present() {
		size, path = FormatSize(file.Stamp.Size), safe(file.Path)
	}
	lines := []string{m.skin.Accent.Render(m.text(title))}
	for _, field := range []struct{ key, value string }{
		{"detail.resolution", resolution},
		{"detail.fps", videoFPS(video.FPS)},
		{"detail.codec", codec},
		{"detail.size", size},
		{"detail.bitrate", mediaBitrate(media, file.Stamp.Size)},
		{"detail.duration", clock(media.Duration())},
	} {
		label := m.text(field.key)
		if ansi.StringWidth(label)+2+ansi.StringWidth(field.value) <= width {
			lines = append(lines, columns(label, field.value, width))
			continue
		}
		lines = append(lines, label)
		for _, part := range wrap(field.value, width) {
			lines = append(lines, strings.Repeat(" ", max(0, width-ansi.StringWidth(part)))+part)
		}
	}
	lines = append(lines, m.text("detail.path"))
	return append(lines, wrap(path, width)...)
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
	a, _ := strconv.ParseUint(first, 10, 64)
	b, _ := strconv.ParseUint(last, 10, 64)
	if a == 0 || b == 0 {
		return "—"
	}
	return fmt.Sprintf("%.2f fps", float64(a)/float64(b))
}

func mediaBitrate(media encoder.Media, size int64) string {
	value, _ := strconv.ParseUint(media.Format.Bitrate, 10, 64)
	rate := float64(value)
	if duration := media.Duration(); rate == 0 && duration > 0 {
		// Older probes did not store the container bitrate.
		rate = 8 * float64(size) / duration
	}
	switch {
	case rate <= 0 || math.IsInf(rate, 0):
		return "—"
	case rate >= 1_000_000:
		return fmt.Sprintf("%.2f Mb/s", rate/1_000_000)
	case rate >= 1000:
		return fmt.Sprintf("%.1f kb/s", rate/1000)
	default:
		return fmt.Sprintf("%.0f b/s", rate)
	}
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
