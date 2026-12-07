package tui

import (
	"context"
	"os"
	"path/filepath"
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
	cancel context.CancelFunc
	events chan scanMsg
}

type scanMsg struct {
	session  *scanSession
	snapshot map[string]fileindex.File
	changes  []fileindex.File
	done     bool
	err      error
}

func (m *model) startScan() tea.Cmd {
	if m.scanner == nil || m.config.WorkingDir == "" {
		return nil
	}
	m.cancelScan()
	ctx, cancel := context.WithCancel(context.Background())
	session := &scanSession{cancel: cancel, events: make(chan scanMsg, 4)}
	previous := m.scanTail
	done := make(chan struct{})
	m.scan, m.scanTail = session, done
	m.status = ""
	index, root, probe := m.scanner, m.config.WorkingDir, m.dependencies[deps.FFprobe].Path
	if !m.dependencies[deps.FFprobe].Ready {
		probe = ""
	}
	go func() {
		defer close(done)
		defer close(session.events)
		if previous != nil {
			<-previous
		}
		if ctx.Err() == nil {
			scanDirectory(ctx, index, root, probe, session.events)
		}
	}()
	return waitScan(session)
}

func (m *model) cancelScan() {
	if m.scan != nil {
		m.scan.cancel()
		m.scan = nil
	}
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
		update := func(file fileindex.File) { publish(scanMsg{changes: []fileindex.File{file}}) }
		files, err := index.Refresh(ctx, directory, probe, scanner.Updates{
			Cached:     func(cached store.Snapshot) { publish(scanMsg{snapshot: cached.Files}) },
			Discovered: update,
			Probed:     update,
		})
		publish(scanMsg{snapshot: files, done: true, err: err})
	}()

	send := func(msg scanMsg) {
		select {
		case events <- msg:
		case <-ctx.Done():
		}
	}
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	var pending []fileindex.File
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
					msg.changes = pending
				}
				send(msg)
				return
			case msg.snapshot != nil:
				send(msg)
			case first:
				send(msg)
				first = false
			default:
				pending = append(pending, msg.changes...)
			}
		case <-ticker.C:
			if len(pending) > 0 {
				send(scanMsg{changes: pending})
				pending = nil
			}
		case <-ctx.Done():
			for range raw {
			}
			return
		}
	}
}
