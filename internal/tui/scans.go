package tui

import (
	"context"
	"maps"
	"slices"

	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/scanner"

	tea "github.com/charmbracelet/bubbletea"
)

type scanSession struct {
	directory string
	owner     *directoryScan
	probe     string
	cancel    context.CancelFunc
	ctx       context.Context
	events    chan scanMsg
}

type directoryScan struct {
	files   map[string]media.File
	folders []string
	err     error
}

type scanMsg struct {
	session *scanSession
	scanner.Update
	done bool
	err  error
}

func (m *model) syncDirectories() tea.Cmd {
	for path := range m.directories {
		if !slices.Contains(m.config.WorkingDirs, path) {
			if scan := m.scans[path]; scan != nil {
				scan.cancel()
			}
			delete(m.directories, path)
			removed := func(folder string, _ bool) bool {
				return folder != "" && filesystem.Contains(path, folder)
			}
			maps.DeleteFunc(m.expanded, removed)
			maps.DeleteFunc(m.searchCollapsed, removed)
		}
	}
	var commands []tea.Cmd
	for _, path := range m.config.WorkingDirs {
		if m.directories[path] == nil {
			m.directories[path] = &directoryScan{}
			m.expanded[path] = true
			commands = append(commands, m.startScan(path))
		}
	}
	m.rebuildTree()
	return tea.Batch(commands...)
}

func (m *model) refreshAll() tea.Cmd {
	var commands []tea.Cmd
	for _, path := range m.config.WorkingDirs {
		commands = append(commands, m.startScan(path))
	}
	// Only a search filters rows by directory errors, which startScan clears.
	if m.query() != "" {
		m.refreshRows()
	}
	return tea.Batch(commands...)
}

func (m *model) startScan(path string) tea.Cmd {
	// Keep one worker per path, including during cancellation and re-addition.
	if m.scanner == nil || m.scans[path] != nil {
		return nil
	}
	dir := m.directories[path]
	dir.unconfirmFiles()
	dir.err = nil
	ctx, cancel := context.WithCancel(context.Background())
	session := &scanSession{directory: path, owner: dir, ctx: ctx, cancel: cancel, events: make(chan scanMsg, 4)}
	if probe := m.dependencies[deps.FFprobe]; probe.Ready {
		session.probe = probe.Path
	}
	m.scans[path] = session
	index := m.scanner
	go func() {
		defer close(session.events)
		err := index.Refresh(ctx, path, session.probe, func(update scanner.Update) {
			select {
			case session.events <- scanMsg{session: session, Update: update}:
			case <-ctx.Done():
			}
		})
		// Even a cancelled session must release the path for re-registration.
		session.events <- scanMsg{session: session, done: true, err: err}
	}()
	return waitScan(session)
}

func (d *directoryScan) unconfirmFiles() {
	for key, file := range d.files {
		file.Confirmed = false
		d.files[key] = file
	}
}

func (m *model) scanning() bool {
	for _, scan := range m.scans {
		if scan.ctx.Err() == nil {
			return true
		}
	}
	return false
}

func (m *model) cancelScans() {
	for _, scan := range m.scans {
		scan.cancel()
		scan.owner.unconfirmFiles()
	}
}

func (m *model) stopScans() {
	for _, scan := range m.scans {
		scan.cancel()
	}
	for _, scan := range m.scans {
		for range scan.events {
		}
	}
}

func (m *model) onScan(msg scanMsg) tea.Cmd {
	session := msg.session
	path := session.directory
	if m.scans[path] != session {
		return nil
	}
	dir := m.directories[path]
	if !msg.done {
		if dir == session.owner && session.ctx.Err() == nil {
			if msg.Key != "" {
				dir.files[msg.Key] = msg.Probed
			} else {
				dir.files, dir.folders = msg.Files, msg.Folders
				m.rebuildTree()
			}
		}
		return waitScan(session)
	}

	delete(m.scans, path)
	defer session.cancel()
	if dir == nil {
		return nil
	}
	if dir != session.owner {
		return m.startScan(path)
	}
	if session.ctx.Err() != nil {
		return nil
	}
	if probe := m.dependencies[deps.FFprobe]; probe.Ready && probe.Path != session.probe {
		return m.startScan(path)
	}
	if msg.err != nil {
		dir.err = msg.err
		dir.unconfirmFiles()
		if m.query() != "" {
			m.refreshRows()
		}
	}
	return nil
}

func waitScan(session *scanSession) tea.Cmd {
	return func() tea.Msg { return <-session.events }
}
