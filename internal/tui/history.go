package tui

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"nabe/internal/filesystem"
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
	var anchor string
	if len(m.jobOrder) > 0 {
		anchor = m.jobOrder[m.jobCursor]
	}
	for _, task := range tasks {
		path := filepath.Join(m.config.Source, filepath.FromSlash(task.Path))
		if m.jobs[path] != nil {
			continue
		}
		m.jobs[path] = &job{path: path, status: task.Status, log: task.Log}
		m.jobOrder = append(m.jobOrder, path)
	}
	m.sortJobs(anchor)
}

func (m *model) sortJobs(anchor string) {
	rank := func(path string) int {
		switch m.jobs[path].status {
		case "running":
			return 0
		case "queued":
			return 1
		default:
			return 2
		}
	}
	sort.SliceStable(m.jobOrder, func(i, j int) bool {
		return rank(m.jobOrder[i]) < rank(m.jobOrder[j])
	})
	m.jobCursor = 0
	for i, path := range m.jobOrder {
		if path == anchor {
			m.jobCursor = i
			break
		}
	}
}

func (m *model) showHistory() tea.Cmd {
	var path string
	if m.focus == queuePanel {
		if len(m.jobOrder) > 0 {
			path = m.jobOrder[m.jobCursor]
		}
	} else if n := m.current(); n != nil && n.record != nil && n.record.Source.Present() {
		path = n.record.Path
	}
	if path == "" || m.db == nil {
		return nil
	}
	m.historyPath, m.logScroll, m.history = path, 0, historyMsg{}
	db := m.db
	roots := store.Roots{Source: m.config.Source, Output: m.config.Output}
	rel := filesystem.RelativeKey(m.config.Source, path)
	return func() tea.Msg {
		tasks, err := db.History(context.Background(), roots, rel)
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
