package tui

import "fmt"

var helpKeys = []string{
	"mode", "move", "tree", "select", "select_all", "clear", "enter", "panels", "search", "filter", "scan",
	"directories", "settings", "redo", "log", "cancel", "history", "close", "quit",
}

func (m *model) helpLines(width int) []string {
	var lines []string
	for _, key := range helpKeys {
		lines = append(lines, wrap(m.text("help."+key), width)...)
	}
	return lines
}

func (m *model) encodingLines(width int) []string {
	review := m.confirm
	var size int64
	withDanmaku := 0
	for _, request := range review.requests {
		size += request.SourceInfo.Size()
		if review.config.Danmaku && request.DanmakuInfo != nil && request.DanmakuInfo.Size() > 0 {
			withDanmaku++
		}
	}
	var lines []string
	summary := []string{
		m.text("confirm.batch", len(review.requests), FormatSize(size)),
		m.text("codec."+string(review.config.Codec)) + fmt.Sprintf(" | CQ %d", review.config.Quality),
		m.text("confirm.overlay", m.danmakuLabel(review.config), withDanmaku),
		m.text("paths.output") + " " + m.outputLabel(review.config),
	}
	for _, line := range summary {
		lines = append(lines, wrap(line, width)...)
	}
	if review.config.OverwriteOutput {
		lines = append(lines, wrap(m.text("confirm.overwrite_collision"), width)...)
	}
	for _, request := range review.requests {
		path := safe(request.Path)
		if request.Output.Present() {
			path = m.text("task.redo") + "  " + path
		}
		lines = append(lines, wrap(path, width)...)
	}
	return lines
}

func pageLines(lines []string, offset, count int) []string {
	start := min(offset, max(0, len(lines)-count))
	return lines[start:min(len(lines), start+count)]
}

func (m *model) overlayLines(width int) []string {
	switch {
	case m.help:
		return m.helpLines(width)
	case m.cleanupResults != nil:
		return m.cleanupResultLines(width)
	case m.historyPath != "":
		return m.historyLines(width)
	}
	if m.log.err != nil {
		return wrap(safe(m.log.err.Error()), width)
	}
	if m.log.path == "" {
		return []string{m.text("ui.loading_log")}
	}
	lines := wrap(safe(m.logPath), width)
	for _, line := range m.log.lines {
		lines = append(lines, wrap(safe(line), width)...)
	}
	return lines
}

func (m *model) overlayLineCount() int { return len(m.overlayLines(m.width - 4)) }
