package tui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nabe/internal/config"
	"nabe/internal/encoder"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/scanner"
	"nabe/internal/store"

	tea "github.com/charmbracelet/bubbletea"
)

type foldersMsg struct {
	path string
	dirs []string
	err  error
}

func readFolders(path string) tea.Cmd {
	return func() tea.Msg {
		entries, err := os.ReadDir(path)
		result := foldersMsg{path: path, err: err}
		for _, entry := range entries {
			if entry.IsDir() {
				result.dirs = append(result.dirs, filepath.Join(path, entry.Name()))
			}
		}
		return result
	}
}

type scanMsg struct {
	tree     *node
	index    map[string]*node
	history  []store.Task
	count    int
	done     bool
	err      error
	cacheErr error
}

func scanDirectory(ctx context.Context, index *scanner.Index, c config.Settings, dir string, rebuild bool, results chan<- scanMsg) {
	defer close(results)
	send := func(msg scanMsg) {
		select {
		case results <- msg:
		case <-ctx.Done():
		}
	}
	last := time.Now()
	result, err := index.Refresh(ctx, c, dir, scanner.Options{
		Rebuild: rebuild,
		Cached: func(cached scanner.Cached) {
			tree, nodes := makeTree(dir, cached.Recordings)
			send(scanMsg{tree: tree, index: nodes, history: cached.History, cacheErr: cached.CacheErr})
		},
		Progress: func(count int) {
			if time.Since(last) >= 200*time.Millisecond {
				send(scanMsg{count: count})
				last = time.Now()
			}
		},
	})
	if err != nil {
		send(scanMsg{done: true, err: err})
		return
	}
	tree, nodes := makeTree(dir, result.Recordings)
	send(scanMsg{tree: tree, index: nodes, done: true, cacheErr: result.CacheErr})
}

func readDetail(ctx context.Context, index *scanner.Index, c config.Settings, source recording.File, online bool, generation uint64) tea.Cmd {
	return func() tea.Msg {
		result := detailMsg{path: source.Path, online: online, fingerprint: source.Stamp, generation: generation}
		if online {
			select {
			case <-time.After(180 * time.Millisecond):
			case <-ctx.Done():
				return result
			}
		}
		result.info, result.err = index.SourceMedia(ctx, c, source, online)
		return result
	}
}

func waitScan(source <-chan scanMsg) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-source
		if !ok {
			return scanMsg{done: true, err: io.ErrUnexpectedEOF}
		}
		return msg
	}
}

type detailMsg struct {
	path        string
	info        encoder.Media
	err         error
	online      bool
	fingerprint filesystem.Stamp
	generation  uint64
}

type taskUpdate struct {
	key, value          string
	fps, speed, seconds float64
	done                bool
	err, cacheErr       error
}

func waitTask(updates <-chan taskUpdate) tea.Cmd {
	return func() tea.Msg { return <-updates }
}

type logMsg struct {
	path  string
	lines []string
	err   error
}

func readLog(path string) tea.Cmd {
	return func() tea.Msg {
		result := logMsg{path: path}
		file, err := os.Open(path)
		if err != nil {
			result.err = err
			return result
		}
		defer file.Close()
		info, err := file.Stat()
		if err == nil {
			_, err = file.Seek(max(0, info.Size()-128*1024), io.SeekStart)
		}
		var data []byte
		if err == nil {
			data, err = io.ReadAll(io.LimitReader(file, 128*1024))
		}
		result.err = err
		if err == nil {
			result.lines = strings.Split(strings.TrimSpace(string(data)), "\n")
		}
		return result
	}
}

func taskErrorTail(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	if _, err := file.Seek(max(0, info.Size()-4096), io.SeekStart); err != nil {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) < 2 {
		return ""
	}
	last := len(lines) - 1 // The final "Error" line repeats the returned error.
	return strings.Join(lines[max(1, last-3):last], "\n")
}
