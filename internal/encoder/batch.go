package encoder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	Input                         string
	Seconds, Duration, FPS, Speed float64
	Fraction, ETASeconds          *float64 // nil when unknown
}

type Status string

const (
	Pending   Status = "not_started"
	Failed    Status = "failed"
	Canceled  Status = "canceled"
	Published Status = "published"
)

type Result struct {
	Input, Output           string
	Status                  Status
	Started, Finished       time.Time
	InputBytes, OutputBytes int64
	Log, Error              string
	LogError                string `json:",omitempty"`
	HistoryError            string `json:"-"`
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

// Run consumes one explicit confirmation, including on cancellation or
// preflight failure. Task errors do not prevent independent work.
func Run(ctx context.Context, manager deps.Manager, confirmed export.Confirmed, progress func(Progress)) (Batch, error) {
	review, err := confirmed.Take()
	if err != nil {
		return Batch{}, err
	}
	var batch Batch
	overlay, aac := false, false
	for _, task := range review.Tasks {
		batch.Results = append(batch.Results, Result{Input: task.Input.Path, InputBytes: task.Input.Stamp.Size, Output: task.Output.Path, Status: Pending})
		overlay = overlay || task.XML.Stamp.Size > 0
		if review.Encoding.Audio == "aac" && slices.ContainsFunc(task.Source.Streams, func(s media.Stream) bool { return s.Type == "audio" }) {
			aac = true
		}
	}
	if len(batch.Results) == 0 || ctx.Err() != nil {
		return batch, ctx.Err()
	}
	lock, err := filesystem.LockBatch(manager.Temp)
	if err != nil {
		return batch, err
	}
	defer lock.Close()
	tools, err := manager.CheckEncoding(ctx, review.Encoding.Codec, review.Export.Muxer(), aac, overlay)
	if err != nil {
		return batch, err
	}
	created := make(filesystem.CreatedDirectories)
	for i, task := range review.Tasks {
		if ctx.Err() != nil {
			break
		}
		r := &batch.Results[i]
		r.Started = time.Now()
		log, err := newRecord(filepath.Join(manager.Base, "logs"), "encode-*.log")
		if err == nil {
			r.Log = log.Name()
			r.OutputBytes, err = encode(ctx, tools, manager.Temp, review, task, created, log, progress)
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
			if ctx.Err() != nil {
				r.Status = Canceled
				err = ctx.Err()
			}
			r.Error = err.Error()
		} else {
			r.Status = Published
			for _, dir := range review.Directories {
				if filesystem.Contains(dir, r.Output) && !slices.Contains(batch.Refresh, dir) {
					batch.Refresh = append(batch.Refresh, dir)
				}
			}
		}
		if err := saveHistory(manager.Base, review.Settings, task, *r); err != nil {
			r.HistoryError = err.Error()
		}
	}
	return batch, ctx.Err()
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
		Streams  []media.Stream
		Mapping  []media.Mapping
	}{result, settings, task.Decision, task.XML, task.Source.Streams, task.Streams}
	return errors.Join(json.NewEncoder(file).Encode(record), file.Sync(), file.Close())
}
