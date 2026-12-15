package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"nabe/internal/encoder"
	"nabe/internal/filesystem"
	"nabe/internal/media"

	"github.com/charmbracelet/x/ansi"
)

func (m *model) processingKeys() string {
	p := m.processing
	if p.confirm {
		return m.text("process.confirm_keys")
	}
	keys := m.text("process.browse")
	switch {
	case p.report:
		return m.text("process.return") + " · " + m.text("footer.back")
	case p.log != nil:
		keys = m.text("footer.back") + " · " + m.text("process.log_end")
	case p.detail >= 0:
		keys = m.text("footer.back") + " · " + m.text("process.log_key")
	case p.end != nil:
		return m.text("process.return") + " · " + m.text("process.info_key") + " · " + keys
	}
	if p.canCancel() {
		keys = m.text("process.cancel") + " · " + keys
	}
	return keys
}

func (m *model) taskStatus(r encoder.Result) string {
	switch r.Status {
	case encoder.Running:
		return m.text("process." + string(r.Stage))
	case encoder.Pending:
		if m.processing.end == nil {
			return m.text("process.waiting")
		}
	case encoder.Failed:
		return m.text("process.failure_" + string(r.Stage))
	}
	return m.text("process." + string(r.Status))
}

func (m *model) taskLines() []string {
	p := m.processing
	var lines []string
	add := func(text string) {
		for _, line := range strings.Split(text, "\n") {
			lines = append(lines, wrap(safe(line), m.width-2)...)
		}
	}
	switch {
	case p.report:
		if p.end.err != nil && !errors.Is(p.end.err, context.Canceled) {
			add(p.end.err.Error())
		}
		if p.end.registrationErr != nil {
			add(m.text("process.register_failed"))
			add(p.end.registrationErr.Error())
		}
		if p.end.registered != nil {
			add(m.text("process.registered"))
		}
		add(p.summary)
	case p.log != nil:
		if p.log.width == m.width && p.log.lines != nil {
			return p.log.lines
		}
		add(p.log.path)
		switch {
		case p.log.logRead == nil:
			add(m.text("process.loading"))
		case p.log.err != nil:
			add(m.text("process.log_failed") + " · " + p.log.err.Error())
		default:
			if p.log.truncated {
				add(m.text("process.log_tail", FormatSize(logPreviewBytes)))
			}
			add(strings.TrimSuffix(p.log.text, "\n"))
			p.log.width, p.log.lines = m.width, lines
		}
	default:
		r := p.results[p.detail]
		add(m.taskStatus(r))
		add(m.text("export.input") + "   " + r.Input)
		add(m.text("export.output") + "  " + r.Output)
		if r.Status == encoder.Published {
			from := media.File{Stamp: filesystem.Stamp{Size: r.InputBytes}, Media: r.InputMedia}
			to := media.File{Stamp: filesystem.Stamp{Size: r.OutputBytes}, Media: r.OutputMedia}
			for _, diff := range differences(from, to) {
				add(diff)
			}
		}
		if r.Error != "" {
			add(r.Error)
		}
		if r.Log != "" {
			add(m.text("process.log") + "   " + r.Log)
		}
		if r.LogError != "" {
			add(m.text("process.log_failed") + " · " + r.LogError)
		}
		if r.HistoryError != "" {
			add(m.text("process.history_failed") + " · " + r.HistoryError)
		}
	}
	return lines
}

func (m *model) processingHeader() []string {
	p := m.processing
	w := m.width - 2
	compact := m.height < 18
	count := len(p.results)
	queue := p.lists[waiting].indices
	ended := count - len(queue)
	cancelled := 0
	if len(queue) > 0 && p.results[queue[0]].Status == encoder.Canceled {
		cancelled = 1
		ended++
	}
	now := time.Now()
	title := p.summary
	if ansi.StringWidth(title)+ansi.StringWidth(m.text("process.title"))+10 > w {
		title = ""
	}
	if p.end != nil {
		now = p.end.at
		switch {
		case errors.Is(p.end.err, context.Canceled):
			title = m.text("process.stopped")
		case p.end.err != nil:
			title = m.text("process.start_failed")
		default:
			title = m.text("process.done")
		}
	}
	head := []string{m.title(m.text("process.title"), title)}
	elapsed := now.Sub(p.started)
	timer := fmt.Sprintf("%02d:%02d:%02d", int(elapsed.Hours()), int(elapsed.Minutes())%60, int(elapsed.Seconds())%60)
	if p.end != nil {
		totals := m.text("process.ended", ended, count) + " · " + timer
		detail := m.text("process.totals", len(p.lists[completed].indices), len(p.lists[failed].indices))
		left := m.text("process.left", cancelled, len(queue)-cancelled)
		if ansi.StringWidth(totals+detail+left)+6 <= w {
			head = append(head, totals+" · "+detail+" · "+left)
		} else {
			head = append(head, totals, detail, left)
		}
		return head
	}
	fraction := float64(ended) / float64(count)
	label := m.text("process.ended", ended, count)
	pct := fmt.Sprintf("%.1f%%", fraction*100)
	space := w - ansi.StringWidth(label+pct) - 2
	showTimer := space >= 18
	if showTimer {
		pct += " · " + timer
		space -= 11
	}
	head = append(head, label+" "+m.bar(fraction, space)+" "+pct)
	if !showTimer && !compact {
		head = append(head, m.text("process.elapsed")+" "+timer)
	}
	if ended == count || cancelled > 0 {
		head = append(head, m.text("process.finishing"))
		return head
	}
	r := p.results[queue[0]]
	if r.Status == encoder.Pending {
		if ended == 0 {
			return append(head, m.text("process.checking"))
		}
		return head
	}
	stage := fmt.Sprintf("%s %d/%d · %s", m.text("process.current"), ended+1, count, m.taskStatus(r))
	head = append(head, m.heading(stage, true))
	input, output := safe(filepath.Base(r.Input)), safe(filepath.Base(r.Output))
	head = append(head, middle(input, (w-3)/2)+" → "+middle(output, (w-2)/2))
	if r.Stage != encoder.Encoding {
		return head
	}
	progress := p.progress
	if progress.Fraction != nil {
		f := *progress.Fraction
		head = append(head, fmt.Sprintf("%s %5.1f%%", m.bar(f, w-7), f*100))
	}
	if compact {
		return head
	}
	var stats []string
	if progress.Seconds > 0 {
		duration := clock(progress.Seconds)
		if progress.Duration > 0 {
			duration += " / " + clock(progress.Duration)
		}
		stats = append(stats, duration)
	}
	if progress.Speed > 0 {
		stats = append(stats, fmt.Sprintf("%.3g×", progress.Speed))
	}
	if progress.FPS > 0 {
		stats = append(stats, fmt.Sprintf("%.4g fps", progress.FPS))
	}
	if eta := progress.ETASeconds; eta != nil && *eta > 0 {
		stats = append(stats, "ETA "+clock(*eta))
	}
	if len(stats) > 0 {
		head = append(head, strings.Split(ansi.Wrap(strings.Join(stats, " · "), w, ""), "\n")...)
	}
	return head
}

func (m *model) processingView() string {
	p := m.processing
	w := m.width - 2
	compact := m.height < 18
	head := m.processingHeader()
	foot := m.keys(m.processingKeys())
	note := m.status
	color := m.skin.Colors.Warning
	switch {
	case p.confirm:
		return m.frame([]string{head[0]}, wrap(m.text("process.confirm"), w), foot)
	case p.cancelling:
		note = m.text("process.cancelling")
	case note != "", p.report, p.detail >= 0, p.log != nil:
	case p.end != nil && p.end.registrationErr != nil:
		note = m.text("process.register_failed")
	case p.end != nil && p.end.registered != nil:
		color = m.skin.Colors.Success
		note = m.text("process.registered")
	}
	if note != "" {
		foot = append([]string{tone(safe(note), color)}, foot...)
	}
	p.page = max(1, m.height-len(head)-len(foot)-2)
	if p.report || p.log != nil || p.detail >= 0 {
		lines := m.taskLines()
		p.scroll = min(p.scroll, max(0, len(lines)-p.page))
		return m.frame(head, lines[p.scroll:], foot)
	}
	prefix := "process."
	if w < 50 {
		prefix = "process.short_"
	}
	var tabs []string
	for i, key := range []string{"waiting", "published", "failed"} {
		label := fmt.Sprintf("%d %s %d", i+1, m.text(prefix+key), len(p.lists[i].indices))
		if i == p.tab {
			label = "[" + label + "]"
		}
		tabs = append(tabs, m.heading(label, i == p.tab))
	}
	body := []string{strings.Join(tabs, "  ")}
	if ansi.StringWidth(body[0]) > w {
		body = []string{tabs[0] + "  " + tabs[1], tabs[2]}
	}
	list := &p.lists[p.tab]
	if len(list.indices) == 0 {
		return m.frame(head, append(body, m.skin.Secondary.Render(m.text("process.empty"))), foot)
	}
	if !compact {
		column := []string{"status", "size", "reason"}[p.tab]
		body = append(body, m.skin.Secondary.Render(columns("  "+m.text("export.input"), m.text("process."+column), w)))
	}
	p.page = max(1, p.page-len(body))
	list.top = min(windowTop(list.top, list.cursor, p.page), max(0, len(list.indices)-p.page))
	for i := list.top; i < min(len(list.indices), list.top+p.page); i++ {
		r := p.results[list.indices[i]]
		status := m.taskStatus(r)
		switch r.Status {
		case encoder.Published:
			status = FormatSize(r.OutputBytes)
		case encoder.Running:
			if r.Stage == encoder.Encoding && p.progress.Fraction != nil {
				status += fmt.Sprintf(" · %.0f%%", *p.progress.Fraction*100)
			}
		}
		if r.LogError != "" || r.HistoryError != "" {
			status += " · " + m.text("process.warning")
		}
		if i != list.cursor {
			if r.Status == encoder.Failed || r.Status == encoder.Canceled {
				status = tone(status, m.skin.Colors.Warning)
			}
			if r.Status == encoder.Published {
				status = tone(status, m.skin.Colors.Success)
			}
		}
		name := middle(safe(filepath.Base(r.Input)), max(1, w-4-ansi.StringWidth(status)))
		body = append(body, m.menuLine(i == list.cursor, columns(name, status, w-2)))
	}
	return m.frame(head, body, foot)
}
