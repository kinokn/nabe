package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"nabe/internal/config"
	"nabe/internal/encoder"
	"nabe/internal/filesystem"
	"nabe/internal/media"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	waiting = iota
	completed
	failed
)

type taskList struct {
	indices     []int
	cursor, top int
}

type processing struct {
	cancel              context.CancelFunc
	events              <-chan tea.Msg
	started             time.Time
	end                 *batchFinished
	summary             string
	results             []encoder.Result
	progress            encoder.Progress
	lists               [3]taskList
	tab, page           int
	confirm, cancelling bool
	detail              int
	log                 *taskLog
	scroll              int
	report              bool
}

type processingTick struct{}

type batchFinished struct {
	at              time.Time
	err             error
	refresh         []string
	registered      *config.Settings
	registrationErr error
}

type taskLog struct {
	path string
	*logRead
	width int
	lines []string
}

type logRead struct {
	request   *taskLog
	text      string
	truncated bool
	err       error
}

// Bound both the snapshot and the work of rewrapping it on resize. The full
// log remains on disk. A running task may continue to append to the same file.
const logPreviewBytes = 256 << 10

func (m *model) startProcessing() tea.Cmd {
	d := m.exporting
	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan tea.Msg, 8)
	p := &processing{cancel: cancel, events: events, started: time.Now(), detail: -1,
		summary: m.encodingSummary(d.request.Settings), results: d.ready}
	p.lists[waiting].indices = make([]int, len(p.results))
	for i := range p.results {
		p.lists[waiting].indices[i] = i
	}
	plan, manager, before := *d.plan, *m.dependencyManager, m.config
	dir := d.request.Export.Directory
	register := d.register && d.registrationErr == nil && externalDirectory(dir, before.WorkingDirs)
	m.exporting, m.processing = nil, p
	go func() {
		defer close(events)
		defer cancel()
		var done batchFinished
		var root filesystem.DirectoryID
		batch, err := encoder.RunConfirmed(ctx, manager, plan, func(update encoder.Update) {
			// Bind registration to the root at first publication. Individual
			// files can be moved or edited while later tasks are running.
			if register && update.Status == encoder.Published {
				root, done.registrationErr = filesystem.ReadDirectoryID(dir)
				register = false
			}
			events <- update
		})
		done.at, done.err, done.refresh = time.Now(), err, batch.Refresh
		// RunConfirmed has released the batch lock. Even a cancelled batch
		// may have published files before cancellation reached the worker.
		if root != (filesystem.DirectoryID{}) && done.registrationErr == nil {
			done.registered, done.registrationErr = registerOutput(before, dir, root)
		}
		events <- done
	}()
	return p.wait
}

func registerOutput(before config.Settings, dir string, root filesystem.DirectoryID) (*config.Settings, error) {
	current, err := filesystem.ReadDirectoryID(dir)
	if err != nil {
		return nil, err
	}
	if current != root {
		return nil, fmt.Errorf("output directory changed: %s", dir)
	}
	next := before
	next.WorkingDirs = append(slices.Clone(before.WorkingDirs), dir)
	saved, err := config.Save(before, next)
	if err != nil {
		return nil, err
	}
	return &saved, nil
}

func (p *processing) wait() tea.Msg {
	select {
	case msg := <-p.events:
		return msg
	case <-time.After(time.Second):
		return processingTick{}
	}
}

func (p *processing) update(u encoder.Update) {
	p.results[u.Index] = u.Result
	p.progress = u.Progress
	if u.Status != encoder.Published && u.Status != encoder.Failed {
		return
	}
	// The serial runner always finishes the first waiting row. Follow the
	// same input in every tab, even when inspecting a task that just moved.
	list := &p.lists[waiting]
	list.indices = list.indices[1:]
	if len(list.indices) == 0 {
		// Only registration can remain after the last task result.
		p.confirm, p.cancelling = false, false
	}
	list.cursor = max(0, list.cursor-1)
	list.top = max(0, list.top-1)
	dest := completed
	if u.Status == encoder.Failed {
		dest = failed
	}
	p.lists[dest].indices = append(p.lists[dest].indices, u.Index)
}

func (p *processing) canCancel() bool {
	return p.end == nil && !p.cancelling && len(p.lists[waiting].indices) > 0
}

func (m *model) finishProcessing(done batchFinished) {
	p := m.processing
	p.end = &done
	p.confirm, p.cancelling = false, false
	if done.err != nil && !errors.Is(done.err, context.Canceled) {
		p.report = true
		p.scroll = 0
	}
}

func (m *model) processingKey(key string) tea.Cmd {
	p := m.processing
	back := key == "esc" || key == "q" || key == "ctrl+c"
	if p.confirm {
		if key == "enter" {
			p.confirm = false
			p.cancelling = true
			p.cancel()
		} else if back {
			p.confirm = false
		}
		return nil
	}
	if p.canCancel() && (key == "c" || key == "ctrl+c") && !m.tooSmall() {
		p.confirm = true
		return nil
	}
	if p.end != nil && key == "e" && (p.report || p.detail < 0 && p.log == nil) {
		return m.returnWorkspace()
	}
	if p.report || p.log != nil || p.detail >= 0 {
		if back {
			switch {
			case p.report:
				p.report = false
			case p.log != nil:
				p.log = nil
			default:
				p.detail = -1
			}
			p.scroll = 0
			return nil
		}
		if key != "l" || p.report || p.log != nil {
			p.scroll = moveCursor(key, p.scroll, len(m.taskLines())-p.page+1, p.page)
			return nil
		}
	}
	if p.end != nil && key == "esc" {
		return m.returnWorkspace()
	}
	if p.end != nil && key == "i" {
		p.report = true
		p.scroll = 0
		return nil
	}
	list := &p.lists[p.tab]
	switch key {
	case "1", "2", "3":
		p.tab = int(key[0] - '1')
	case "enter", "l":
		i := p.detail
		if i < 0 {
			if len(list.indices) == 0 {
				return nil
			}
			i = list.indices[list.cursor]
		}
		if key == "enter" {
			p.detail = i
			p.scroll = 0
			return nil
		}
		result := p.results[i]
		if result.Log == "" {
			m.notify("process.no_log")
			return nil
		}
		request := &taskLog{path: result.Log}
		p.log, p.scroll = request, 0
		return func() tea.Msg {
			data, truncated, err := filesystem.ReadTail(result.Log, result.LogID, logPreviewBytes)
			return logRead{request, data, truncated, err}
		}
	default:
		list.cursor = moveCursor(key, list.cursor, len(list.indices), max(1, p.page))
	}
	return nil
}

func (m *model) returnWorkspace() tea.Cmd {
	p := m.processing
	if p.end.registered != nil {
		m.config = *p.end.registered
	}
	published := make(map[string]media.File)
	for _, i := range p.lists[completed].indices {
		r := p.results[i]
		published[r.Output] = media.File{Stamp: r.OutputStamp, Media: r.OutputMedia}
	}
	m.processing = nil
	return m.syncDirectories(p.end.refresh, published)
}
