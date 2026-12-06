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
		if err := filesystem.CheckPath(path); err != nil {
			return foldersMsg{path: path, err: err}
		}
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
	records       []recording.Recording
	history       []store.Task
	cached, done  bool
	count         int
	err, cacheErr error
}

func scanDirectory(ctx context.Context, index *scanner.Index, c config.Settings, rebuild bool, results chan<- scanMsg) {
	defer close(results)
	send := func(msg scanMsg) {
		select {
		case results <- msg:
		case <-ctx.Done():
		}
	}
	events := make(chan scanMsg, 64)
	go func() {
		defer close(events)
		publish := func(msg scanMsg) {
			select {
			case events <- msg:
			case <-ctx.Done():
			}
		}
		result, err := index.Refresh(ctx, c, scanner.Options{
			Rebuild: rebuild,
			Cached: func(cached scanner.Cached) {
				publish(scanMsg{cached: true, records: cached.Recordings, history: cached.History, cacheErr: cached.CacheErr})
			},
			Observed: func(r recording.Recording) {
				publish(scanMsg{records: []recording.Recording{r}})
			},
		})
		publish(scanMsg{done: true, records: result.Recordings, err: err, cacheErr: result.CacheErr})
	}()

	var pending []recording.Recording
	var tick <-chan time.Time
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	count := 0
	for {
		select {
		case msg, ok := <-events:
			if !ok {
				return
			}
			switch {
			case msg.cached:
				send(msg)
			case msg.done:
				msg.count = count
				send(msg)
				return
			default:
				count++
				pending = append(pending, msg.records...)
				if count == 1 {
					send(scanMsg{records: pending, count: count})
					pending = nil
				} else if tick == nil {
					timer = time.NewTimer(120 * time.Millisecond)
					tick = timer.C
				}
			}
		case <-tick:
			send(scanMsg{records: pending, count: count})
			pending, tick = nil, nil
		case <-ctx.Done():
			// Let the walk finish before the TUI can start a replacement scan.
			for range events {
			}
			return
		}
	}

}

func readDetail(ctx context.Context, index *scanner.Index, c config.Settings, file recording.File, slot detailSlot, generation uint64) tea.Cmd {
	return func() tea.Msg {
		result := detailMsg{slot: slot, generation: generation}
		online := file.Info != nil
		if online {
			select {
			case <-time.After(180 * time.Millisecond):
			case <-ctx.Done():
				result.err = ctx.Err()
				return result
			}
		}
		if slot == sourceDetail {
			result.info, result.err = index.SourceMedia(ctx, c, file, online)
		} else {
			result.info, result.err = index.OutputMedia(ctx, c, file)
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

type detailSlot int

const (
	sourceDetail detailSlot = iota
	outputDetail
	detailSlotCount
)

type detailMsg struct {
	slot       detailSlot
	info       encoder.Media
	err        error
	generation uint64
}

type taskUpdate struct {
	encoder.Event
	result *encoder.BatchResult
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
