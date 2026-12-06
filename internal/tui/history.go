package tui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"
	"nabe/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type historyMsg struct {
	path  string
	tasks []store.Task
	err   error
}

func (m *model) restoreJobs(tasks []store.Task) {
	if m.directory != m.scanTarget {
		keep := m.jobOrder[:0]
		for _, path := range m.jobOrder {
			if m.jobs[path].restored {
				delete(m.jobs, path)
			} else {
				keep = append(keep, path)
			}
		}
		m.jobOrder = keep
		m.jobCursor, m.jobTop = 0, 0
	}
	for _, task := range tasks {
		path := filepath.Join(m.config.Source, filepath.FromSlash(task.Path))
		if m.jobs[path] != nil {
			continue
		}
		var params encodingParameters
		if json.Unmarshal([]byte(task.Parameters), &params) != nil {
			params.Encoder = task.Parameters
		}
		codec := deps.VideoCodec(strings.TrimSuffix(params.Encoder, "_nvenc"))
		if codec.Encoder() == "" {
			codec = ""
		}
		m.jobs[path] = &job{path: path, status: task.Status, log: task.Log, restored: true, redo: task.Redo,
			request: encodeRequest{path: path, codec: codec}, outputSize: task.OutputSize}
		m.jobOrder = append(m.jobOrder, path)
	}
}

func (m *model) showHistory() tea.Cmd {
	var path string
	if m.focus == queuePanel {
		if len(m.jobOrder) > 0 {
			path = m.jobOrder[m.jobCursor]
		}
	} else if n := m.current(); n != nil && n.file != nil && n.file.Source.Present() {
		path = n.path
	}
	if path == "" || m.persistence == nil {
		return nil
	}
	m.historyPath, m.logScroll, m.history = path, 0, historyMsg{}
	persistence, roots, rel := m.persistence, scanner.Roots(m.config), filesystem.RelativeKey(m.config.Source, path)
	return func() tea.Msg {
		tasks, err := persistence.Store().History(context.Background(), roots, rel)
		return historyMsg{path: path, tasks: tasks, err: err}
	}
}

func (m *model) historyLines(width int) []string {
	lines := []string{m.skin.Muted.Render(safe(filepath.Base(m.historyPath)))}
	switch {
	case m.history.path == "":
		return append(lines, m.text("ui.loading_log"))
	case m.history.err != nil:
		return append(lines, safe(m.history.err.Error()))
	case len(m.history.tasks) == 0:
		return append(lines, m.text("ui.no_history"))
	}
	for _, task := range m.history.tasks {
		date := time.UnixMilli(task.Queued).Local().Format("2006-01-02 15:04")
		elapsed := (time.Duration(task.Elapsed) * time.Millisecond).Round(time.Millisecond).String()
		lines = append(lines, date+"  "+m.dotState(task.Status)+"  "+elapsed+"  "+FormatSize(task.OutputSize))
		for _, entry := range []string{task.Error, task.Parameters} {
			if entry != "" {
				for _, line := range strings.Split(entry, "\n") {
					lines = append(lines, strings.Split(ansi.Hardwrap(safe(line), max(1, width), true), "\n")...)
				}
			}
		}
	}
	return lines
}
