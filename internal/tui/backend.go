package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"nabe/internal/deps"
	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"

	tea "github.com/charmbracelet/bubbletea"
)

type foldersMsg struct {
	picker *directoryPicker
	path   string
	dirs   []string
	err    error
}

func readFolders(picker *directoryPicker, path string) tea.Cmd {
	return func() tea.Msg {
		result := foldersMsg{picker: picker, path: path}
		if err := filesystem.CheckPath(path); err != nil {
			result.err = err
			return result
		}
		entries, err := os.ReadDir(path)
		result.err = err
		for _, entry := range entries {
			if entry.IsDir() {
				result.dirs = append(result.dirs, filepath.Join(path, entry.Name()))
			}
		}
		return result
	}
}

type scanSession struct {
	directory string
	cancel    context.CancelFunc
	events    chan scanMsg
}

type directoryScan struct {
	files   map[string]fileindex.File
	folders []string
	scan    *scanSession
	rescan  bool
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
	for path, dir := range m.directories {
		if !slices.Contains(m.config.WorkingDirs, path) {
			dir.cancel()
			delete(m.directories, path)
			for folder := range m.expanded {
				if folder != "" && filesystem.Contains(path, folder) {
					delete(m.expanded, folder)
				}
			}
			for folder := range m.searchCollapsed {
				if folder != "" && filesystem.Contains(path, folder) {
					delete(m.searchCollapsed, folder)
				}
			}
		}
	}
	for path, done := range m.scanTails {
		select {
		case <-done:
			delete(m.scanTails, path)
		default:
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
	if m.scanner == nil {
		return nil
	}
	dir := m.directories[path]
	dir.cancel()
	dir.unconfirmFiles()
	dir.err = nil
	ctx, cancel := context.WithCancel(context.Background())
	session := &scanSession{directory: path, cancel: cancel, events: make(chan scanMsg, 4)}
	previous := m.scanTails[path]
	done := make(chan struct{})
	dir.scan, m.scanTails[path] = session, done
	index, probe := m.scanner, m.dependencies[deps.FFprobe].Path
	if !m.dependencies[deps.FFprobe].Ready {
		probe = ""
	}
	go func() {
		defer close(done)
		defer close(session.events)
		// Serialize index writes for this path even across removal and re-addition.
		if previous != nil {
			<-previous
		}
		if ctx.Err() != nil {
			return
		}
		publish := func(msg scanMsg) {
			msg.session = session
			select {
			case session.events <- msg:
			case <-ctx.Done():
			}
		}
		files, err := index.Refresh(ctx, path, probe, scanner.Updates{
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
		publish(scanMsg{snapshot: files, done: true, err: err})
	}()
	return waitScan(session)
}

func (d *directoryScan) cancel() {
	if d.scan != nil {
		d.scan.cancel()
		d.scan = nil
	}
	d.rescan = false
}

func (d *directoryScan) unconfirmFiles() {
	for key, file := range d.files {
		file.Confirmed = false
		d.files[key] = file
	}
}

func (m *model) scanning() bool {
	for _, dir := range m.directories {
		if dir.scan != nil {
			return true
		}
	}
	return false
}

func (m *model) cancelScans() {
	for _, dir := range m.directories {
		if dir.scan != nil {
			dir.cancel()
			dir.unconfirmFiles()
		}
	}
}

func (m *model) onScan(msg scanMsg) tea.Cmd {
	path := msg.session.directory
	dir := m.directories[path]
	if dir == nil || dir.scan != msg.session {
		return nil
	}
	if msg.probed.RelativePath != "" {
		dir.files[msg.probed.RelativePath] = msg.probed
		return waitScan(msg.session)
	}
	if msg.snapshot != nil {
		dir.files = msg.snapshot
		if !msg.done {
			dir.folders = msg.folders
		}
	}
	if !msg.done {
		m.rebuildTree()
		return waitScan(msg.session)
	}
	rescan := dir.rescan
	dir.cancel()
	dir.err = msg.err
	if msg.err != nil {
		dir.unconfirmFiles()
	}
	var cmd tea.Cmd
	if rescan {
		cmd = m.startScan(path)
	}
	m.rebuildTree()
	return cmd
}

func waitScan(session *scanSession) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-session.events
		if !ok {
			return nil
		}
		return msg
	}
}
