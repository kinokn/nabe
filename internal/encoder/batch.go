package encoder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"nabe/internal/deps"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

type Progress struct {
	Seconds, Duration, FPS, Speed float64
	Fraction, ETASeconds          *float64 // nil when unknown
}

// Update is a snapshot of one task. The final update follows log and history writes.
type Update struct {
	Index int
	Result
	Progress
}

type Stage string

const (
	Preparing  Stage = "preparing"
	Overlay    Stage = "overlay"
	Encoding   Stage = "encoding"
	Verifying  Stage = "verifying"
	Publishing Stage = "publishing"
)

type Status string

const (
	Pending   Status = "not_started"
	Running   Status = "running"
	Failed    Status = "failed"
	Canceled  Status = "canceled"
	Published Status = "published"
)

type Result struct {
	Input, Output           string
	Status                  Status
	Stage                   Stage
	InputMedia, OutputMedia *media.Info           `json:"-"`
	PublishedTarget         filesystem.OutputPath `json:"-"`
	Started, Finished       time.Time
	InputBytes, OutputBytes int64
	Log, Error              string
	logFile                 os.FileInfo
	LogError                string `json:",omitempty"`
	HistoryError            string `json:"-"`
}

// ReadLog snapshots the open task's diagnostics only on request. A replacement
// at the same path must never be shown as this task's log.
func (r Result) ReadLog() (string, error) {
	if err := filesystem.CheckPath(r.Log); err != nil {
		return "", err
	}
	info, err := filesystem.Regular(r.Log)
	if err != nil {
		return "", err
	}
	if r.logFile == nil || !os.SameFile(info, r.logFile) {
		return "", filesystem.ErrFileChanged
	}
	file, err := os.Open(r.Log)
	if err != nil {
		return "", err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(current, r.logFile) {
		return "", filesystem.ErrFileChanged
	}
	data, err := io.ReadAll(io.LimitReader(file, current.Size()))
	return string(data), err
}

func (r Result) SizeRatio() float64 {
	if r.InputBytes == 0 {
		return 0
	}
	return float64(r.OutputBytes) / float64(r.InputBytes)
}

type Batch struct {
	Results []Result
	Refresh []string // Registered roots for scanner.Index.Refresh.
}

func PendingResults(tasks []export.Entry) []Result {
	results := make([]Result, len(tasks))
	for i, task := range tasks {
		results[i] = Result{Input: task.Input.Path, InputBytes: task.Input.Stamp.Size, Output: task.Output.Path, Status: Pending}
	}
	return results
}

// RunConfirmed consumes the reviewed plan, including on cancellation or
// preflight failure. Task errors do not prevent independent work.
func RunConfirmed(ctx context.Context, manager deps.Manager, plan export.Plan, notify func(Update)) (Batch, error) {
	review, err := plan.Take()
	if err != nil {
		return Batch{}, err
	}
	batch := Batch{Results: PendingResults(review.Tasks)}
	overlay, aac := false, false
	for _, task := range review.Tasks {
		overlay = overlay || task.XML.Stamp.Size > 0
		aac = aac || slices.ContainsFunc(task.Streams, func(s media.Mapping) bool { return s.Action == "aac" })
	}
	if ctx.Err() != nil {
		return batch, ctx.Err()
	}
	lock, err := filesystem.LockBatch(manager.Temp)
	if err != nil {
		return batch, err
	}
	defer lock.Close()
	tools, err := manager.CheckEncoding(ctx, review.Encoding.Codec, review.Export.Muxer(), aac, overlay)
	if err != nil {
		if ctx.Err() != nil {
			return batch, ctx.Err()
		}
		return batch, err
	}
	created := make(filesystem.CreatedDirectories)
	for i, task := range review.Tasks {
		if ctx.Err() != nil {
			return batch, ctx.Err()
		}
		r := &batch.Results[i]
		report := func(stage Stage, p Progress) {
			r.Stage = stage
			if notify != nil {
				notify(Update{i, *r, p})
			}
		}
		r.Started = time.Now()
		r.Status, r.Stage = Running, Preparing
		log, err := newRecord(filepath.Join(manager.Base, "logs"), "encode-*.log")
		if err == nil {
			r.Log = log.Name()
			r.logFile, err = log.Stat()
			if err != nil {
				r.LogError = err.Error()
			}
			report(Preparing, Progress{})
			err = encode(ctx, tools, manager.Temp, review, task, created, log, r, report)
			if err != nil {
				fmt.Fprintln(log, err)
			}
			if closeErr := log.Close(); closeErr != nil {
				r.LogError = closeErr.Error()
			}
		}
		r.Finished = time.Now()
		if err != nil {
			r.Status = Failed
			// Once publication starts the OS result wins, including a failed move.
			if ctx.Err() != nil && (r.Stage != Publishing || errors.Is(err, ctx.Err())) {
				r.Status = Canceled
				err = ctx.Err()
			}
			r.Error = err.Error()
		} else {
			r.Status = Published
			r.InputMedia = &task.Source
			for _, dir := range review.Directories {
				if filesystem.Contains(dir, r.Output) && !slices.Contains(batch.Refresh, dir) {
					batch.Refresh = append(batch.Refresh, dir)
				}
			}
		}
		if err := saveHistory(manager.Base, review.Settings, task, *r); err != nil {
			r.HistoryError = err.Error()
		}
		report(r.Stage, Progress{})
		if r.Status == Canceled {
			return batch, ctx.Err()
		}
	}
	// Cancellation after the last real result cannot undo a finished batch.
	return batch, nil
}

func newRecord(dir, pattern string) (*os.File, error) {
	if err := filesystem.CheckPath(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := filesystem.CheckPath(dir); err != nil {
		return nil, err
	}
	return os.CreateTemp(dir, pattern)
}

// A separate, exclusively created file per attempt keeps history independent
// of scanner schema versions, cache rebuilds and interrupted later writes.
func saveHistory(base string, settings export.Settings, task export.Entry, result Result) error {
	file, err := newRecord(filepath.Join(base, "data", "history"), "encode-*.json")
	if err != nil {
		return err
	}
	record := struct {
		Result
		Settings export.Settings
		Decision export.Decision
		XML      export.Selection
		Streams  []media.Mapping
	}{result, settings, task.Decision, task.XML, task.Streams}
	return errors.Join(json.NewEncoder(file).Encode(record), file.Sync(), file.Close())
}
