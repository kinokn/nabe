package tui

import (
	"context"
	"maps"
	"slices"

	"nabe/internal/deps"
	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"

	tea "github.com/charmbracelet/bubbletea"
)

type scanSession struct {
	directory string
	owner     *directoryScan
	probe     string
	cancel    context.CancelFunc
	canceled  bool
	events    chan scanMsg
}

type directoryScan struct {
	files   map[string]fileindex.File
	folders []string
	err     error
}

type scanMsg struct {
	session  *scanSession
	snapshot map[string]fileindex.File
	probed   fileindex.File
	folders  []string
	done     bool
	err      error
}

func (m *model) syncDirectories() tea.Cmd {
	for path := range m.directories {
		if !slices.Contains(m.config.WorkingDirs, path) {
			if scan := m.scans[path]; scan != nil {
				scan.stop()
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
	m.rebuildTree()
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
	session := &scanSession{directory: path, owner: dir, cancel: cancel, events: make(chan scanMsg, 4)}
	if probe := m.dependencies[deps.FFprobe]; probe.Ready {
		session.probe = probe.Path
	}
	m.scans[path] = session
	index := m.scanner
	go func() {
		defer close(session.events)
		publish := func(msg scanMsg) {
			msg.session = session
			select {
			case session.events <- msg:
			case <-ctx.Done():
			}
		}
		err := index.Refresh(ctx, path, session.probe, scanner.Updates{
			Cached: func(files map[string]fileindex.File) {
				publish(scanMsg{snapshot: files})
			},
			Discovered: func(files map[string]fileindex.File, folders []string) {
				publish(scanMsg{snapshot: files, folders: folders})
			},
			Probed: func(file fileindex.File) {
				publish(scanMsg{probed: file})
			},
		})
		// Even a cancelled session must release the path for re-registration.
		session.events <- scanMsg{session: session, done: true, err: err}
	}()
	return waitScan(session)
}

func (s *scanSession) stop() {
	s.canceled = true
	s.cancel()
}

func (d *directoryScan) unconfirmFiles() {
	for key, file := range d.files {
		file.Confirmed = false
		d.files[key] = file
	}
}

func (m *model) scanning() bool {
	for _, scan := range m.scans {
		if !scan.canceled {
			return true
		}
	}
	return false
}

func (m *model) cancelScans() {
	for path, scan := range m.scans {
		scan.stop()
		if dir := m.directories[path]; dir != nil {
			dir.unconfirmFiles()
		}
	}
}

func (m *model) stopScans() {
	m.cancelScans()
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
	if msg.done {
		delete(m.scans, path)
		session.cancel()
		if dir == nil {
			return nil
		}
		if dir != session.owner {
			return m.startScan(path)
		}
		if session.canceled {
			return nil
		}
		if msg.err != nil {
			dir.err = msg.err
			dir.unconfirmFiles()
			m.rebuildTree()
		}
		if probe := m.dependencies[deps.FFprobe]; probe.Ready && probe.Path != session.probe {
			cmd := m.startScan(path)
			m.rebuildTree()
			return cmd
		}
		return nil
	}
	if dir != session.owner || session.canceled {
		return waitScan(session)
	}
	if msg.probed.RelativePath != "" {
		dir.files[msg.probed.RelativePath] = msg.probed
	} else {
		dir.files, dir.folders = msg.snapshot, msg.folders
		m.rebuildTree()
	}
	return waitScan(session)
}

func waitScan(session *scanSession) tea.Cmd {
	return func() tea.Msg { return <-session.events }
}
