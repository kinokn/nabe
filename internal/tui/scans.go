package tui

import (
	"context"
	"maps"
	"slices"

	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/scanner"
	"nabe/internal/workspace"

	tea "github.com/charmbracelet/bubbletea"
)

type scanSession struct {
	directory string
	owner     *directoryScan
	restart   bool
	probe     string
	cancel    context.CancelFunc
	ctx       context.Context
	events    chan scanMsg
}

type directoryScan struct {
	filesystem.DirectorySnapshot
	published map[string]media.File
	err       error
}

type scanMsg struct {
	session *scanSession
	scanner.Update
	done bool
	err  error
}

func (m *model) syncDirectories(refresh []string, published map[string]media.File) tea.Cmd {
	for path := range m.directories {
		if !slices.Contains(m.config.WorkingDirs, path) {
			if scan := m.scans[path]; scan != nil {
				scan.cancel()
			}
			delete(m.directories, path)
			maps.DeleteFunc(m.files, func(_ string, f media.File) bool { return f.Directory == path })
			removed := func(folder string, _ bool) bool {
				return folder != "" && filesystem.Contains(path, folder)
			}
			maps.DeleteFunc(m.expanded, removed)
			maps.DeleteFunc(m.searchCollapsed, removed)
		}
	}
	var commands []tea.Cmd
	for _, path := range m.config.WorkingDirs {
		added := m.directories[path] == nil
		if added {
			m.directories[path] = &directoryScan{}
			m.expanded[path] = true
		}
		if added || slices.Contains(refresh, path) {
			m.directories[path].published = published
			if session := m.scans[path]; session != nil {
				session.cancel()
				// A refresh must restart after the old session drains, even
				// when there are no published files to reuse.
				session.restart = true
				m.unconfirmFiles(path)
			}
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
	m.refreshRows()
	return tea.Batch(commands...)
}

func (m *model) startScan(path string) tea.Cmd {
	// Keep one worker per path, including during cancellation and re-addition.
	if m.scanner == nil || m.scans[path] != nil {
		return nil
	}
	dir := m.directories[path]
	hasListing := m.unconfirmFiles(path) || len(dir.Folders) > 0
	dir.err = nil
	published := dir.published
	dir.published = nil
	ctx, cancel := context.WithCancel(context.Background())
	session := &scanSession{directory: path, owner: dir, ctx: ctx, cancel: cancel, events: make(chan scanMsg, 4)}
	if probe := m.dependencies[deps.FFprobe]; probe.Ready {
		session.probe = probe.Path
	}
	m.scans[path] = session
	index := m.scanner
	go func() {
		defer close(session.events)
		err := index.Refresh(ctx, path, session.probe, published, func(update scanner.Update) {
			// A cancelled scan may already have shown newer files than SQLite.
			// Replaying the old listing would discard their selection and focus.
			if update.Cached && hasListing {
				return
			}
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

func (m *model) unconfirmFiles(path string) bool {
	found := false
	for key, file := range m.files {
		if file.Directory != path {
			continue
		}
		file.Confirmed = false
		m.files[key] = file
		found = true
	}
	return found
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
		m.unconfirmFiles(scan.directory)
	}
	m.refreshRows()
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
				f := msg.Probed
				m.files[f.Path] = f
				status := m.filter.Match(f, m.links).Status
				wasMatched := m.matches[f.Path] == workspace.Matched
				m.matches[f.Path] = status
				if !f.Confirmed || status != workspace.Matched {
					delete(m.selected, f.Path)
				}
				if wasMatched != (status == workspace.Matched) || wasMatched && !f.Confirmed {
					m.refreshRows()
				}
			} else {
				maps.DeleteFunc(m.files, func(_ string, f media.File) bool { return f.Directory == path })
				for _, f := range msg.Files {
					m.files[f.Path] = f
				}
				dir.DirectorySnapshot = msg.DirectorySnapshot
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
	if dir != session.owner || session.restart {
		cmd := m.startScan(path)
		m.refreshRows()
		return cmd
	}
	if session.ctx.Err() != nil {
		m.applyFilter()
		return nil
	}
	if probe := m.dependencies[deps.FFprobe]; probe.Ready && probe.Path != session.probe {
		cmd := m.startScan(path)
		m.refreshRows()
		return cmd
	}
	if msg.err != nil {
		dir.err = msg.err
		m.unconfirmFiles(path)
		m.applyFilter()
	}
	return nil
}

func waitScan(session *scanSession) tea.Cmd {
	return func() tea.Msg { return <-session.events }
}
