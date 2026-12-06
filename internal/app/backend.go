package app

import (
	"io"
	"nabe/internal/store"
	"os"
	"path/filepath"
	"strings"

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
	info        mediaInfo
	err         error
	online      bool
	fingerprint store.Stamp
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
