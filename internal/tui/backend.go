package tui

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"nabe/internal/deps"
	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"
	"nabe/internal/store"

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
	folders map[string]struct{}
	scan    *scanSession
	rescan  bool
	err     error
}

type scanMsg struct {
	session  *scanSession
	snapshot map[string]fileindex.File
	changes  []fileindex.File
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
			m.directories[path] = &directoryScan{
				files: make(map[string]fileindex.File), folders: make(map[string]struct{}),
			}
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
		if ctx.Err() == nil {
			scanDirectory(ctx, index, path, probe, session.events)
		}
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
	if msg.snapshot != nil {
		// The scanner continues reading the cache while discoveries arrive.
		dir.files = maps.Clone(msg.snapshot)
	}
	if msg.done && msg.err == nil {
		clear(dir.folders)
	}
	for _, folder := range msg.folders {
		dir.folders[folder] = struct{}{}
	}
	for _, f := range msg.changes {
		dir.files[f.RelativePath] = f
	}
	if !msg.done {
		m.rebuildTree()
		return waitScan(dir.scan)
	}
	rescan := dir.rescan
	dir.cancel()
	dir.err = msg.err
	delete(m.scanTails, path)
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
		msg.session = session
		return msg
	}
}

func scanDirectory(ctx context.Context, index *scanner.Index, directory, probe string, events chan<- scanMsg) {
	raw := make(chan scanMsg, 64)
	go func() {
		defer close(raw)
		publish := func(msg scanMsg) {
			select {
			case raw <- msg:
			case <-ctx.Done():
			}
		}
		var folders []string
		update := func(file fileindex.File) { publish(scanMsg{changes: []fileindex.File{file}}) }
		files, err := index.Refresh(ctx, directory, probe, scanner.Updates{
			Cached: func(cached store.Snapshot) { publish(scanMsg{snapshot: cached.Files}) },
			Directory: func(path string) {
				folders = append(folders, path)
				publish(scanMsg{folders: []string{path}})
			},
			Discovered: update,
			Probed:     update,
		})
		publish(scanMsg{snapshot: files, folders: folders, done: true, err: err})
	}()

	send := func(msg scanMsg) {
		select {
		case events <- msg:
		case <-ctx.Done():
		}
	}
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	var pending scanMsg
	first := true
	for {
		select {
		case msg, ok := <-raw:
			if !ok {
				return
			}
			switch {
			case msg.done:
				// The successful snapshot includes every update. Preserve partial
				// discoveries for display if the scan failed.
				if msg.err != nil {
					msg.changes, msg.folders = pending.changes, pending.folders
				}
				send(msg)
				return
			case msg.snapshot != nil:
				send(msg)
			case first && len(msg.changes) > 0:
				send(msg)
				first = false
			default:
				pending.changes = append(pending.changes, msg.changes...)
				pending.folders = append(pending.folders, msg.folders...)
			}
		case <-ticker.C:
			if len(pending.changes)+len(pending.folders) > 0 {
				send(pending)
				pending = scanMsg{}
			}
		case <-ctx.Done():
			for range raw {
			}
			return
		}
	}
}
