package encoder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/store"
)

type Request struct {
	Path                    string
	SourceInfo, DanmakuInfo fs.FileInfo    // Identities observed when confirming the request.
	Output                  recording.File // Existing canonical output selected for re-encoding.
	Mounts                  filesystem.Mounts
}

const (
	BatchLog EventKind = iota + 1
	TaskStarted
	TaskDuration
	TaskProgress
	TaskFinished
)

type EventKind uint8

type Event struct {
	Kind                          EventKind
	Path, Log, Output             string
	Status                        string
	Duration, FPS, Speed, Seconds float64
	OutputSize                    int64
}

type BatchResult struct {
	Err, HistoryErr error
}

type parameters struct {
	Encoder, PixelFormat, FPSMode, Font, FontFile string
	FontSize, ReferenceHeight                     int
	Opacity, DisplayArea, ScrollArea              float64
	Outline, Shadow, ScrollSeconds                float64
	Quality                                       int
	Danmaku                                       bool
	FFmpeg                                        []string `json:",omitempty"`
	Output                                        string   `json:",omitempty"`
}

var ErrTaskFailures = errors.New("one or more tasks failed")

// RunBatch runs sequential tasks under the application batch lock. Events are synchronous.
func RunBatch(ctx context.Context, c config.Settings, db *store.Store, requests []Request, emit func(Event)) (result BatchResult) {
	if len(requests) == 0 {
		return result
	}
	if err := c.Paths().Validate(); err != nil {
		result.Err = err
		return result
	}
	codec := c.Codec
	if codec.Encoder() == "" || c.Quality < 1 || c.Quality > config.MaxQuality(codec) {
		result.Err = errors.New("invalid batch codec or quality")
		return result
	}
	for _, request := range requests {
		if !recording.IsSource(c.Paths(), request.Path) {
			result.Err = fmt.Errorf("invalid recording path: %s", request.Path)
			return result
		}
	}
	if emit == nil {
		emit = func(Event) {}
	}
	lock, err := filesystem.LockBatch(c.Layout().Temp())
	if err != nil {
		result.Err = err
		return result
	}
	defer lock.Close()

	// Record the result even when the user cancels the encoding context.
	historyCtx := context.WithoutCancel(ctx)
	roots := store.Roots{Source: c.Source, Output: c.Output}
	remember := func(err error) {
		if result.HistoryErr == nil {
			result.HistoryErr = err
		}
	}
	remember(db.Recover(historyCtx))
	params := parameters{Encoder: codec.Encoder(), Quality: c.Quality, Danmaku: c.Danmaku, PixelFormat: "yuv420p", FPSMode: "passthrough",
		Font: c.FontName, FontFile: c.FontFile, FontSize: c.FontSize, ReferenceHeight: c.ReferenceHeight,
		Opacity: c.Opacity, DisplayArea: c.DisplayArea, ScrollArea: c.ScrollArea,
		Outline: c.Outline, Shadow: c.Shadow, ScrollSeconds: c.ScrollSeconds}
	data, _ := json.Marshal(params)
	tasks := make([]store.Task, 0, len(requests))
	for _, request := range requests {
		tasks = append(tasks, store.Task{Path: filesystem.RelativeKey(c.Source, request.Path), Redo: request.Output.Present(), Parameters: string(data)})
	}
	ids, err := db.Queue(historyCtx, roots, tasks)
	remember(err)
	var batchLog string
	if len(ids) != 0 {
		defer func() {
			if result.Err != nil {
				remember(db.FinishPending(historyCtx, ids[0], ids[len(ids)-1], store.Task{
					Status: failureStatus(ctx), End: time.Now().UnixMilli(), Error: result.Err.Error(), Log: batchLog,
				}))
			}
		}()
	}

	logDir, err := os.MkdirTemp(c.Layout().Logs(), "job.")
	if err != nil {
		result.Err = err
		return result
	}
	work, err := os.MkdirTemp(c.Layout().Temp(), "job.")
	if err != nil {
		result.Err = err
		return result
	}
	defer os.RemoveAll(work)

	batchLog = filepath.Join(logDir, "batch.log")
	emit(Event{Kind: BatchLog, Log: batchLog})
	if err := preflight(ctx, c, work, batchLog, codec); err != nil {
		result.Err = err
		if ctx.Err() != nil {
			result.Err = ctx.Err()
		}
		return result
	}

	failed := false
	for j, request := range requests {
		if err := ctx.Err(); err != nil {
			result.Err = err
			return result
		}
		logPath := filepath.Join(logDir, fmt.Sprintf("task-%d.log", j+1))
		emit(Event{Kind: TaskStarted, Path: request.Path, Log: logPath})
		started := time.Now()
		actual := params
		if len(ids) != 0 {
			remember(db.StartTask(historyCtx, ids[j], logPath, started))
		}
		emitTask := func(event Event) {
			event.Path = request.Path
			emit(event)
		}
		output, size, err := encodeLogged(ctx, c, request, work, logPath, emitTask, func(args []string) {
			actual.FFmpeg = args
			if len(ids) != 0 {
				data, _ := json.Marshal(actual)
				remember(db.TaskParameters(historyCtx, ids[j], string(data)))
			}
		})
		status, message := "skipped", ""
		switch {
		case err != nil:
			failed = true
			status, message = failureStatus(ctx), err.Error()
			if tail := taskErrorTail(logPath); tail != "" && !strings.Contains(message, tail) {
				message += "\n" + tail
			}
		case output != "":
			status, actual.Output = "done", output
			remember(db.InvalidateScan(historyCtx, roots))
		}
		if len(ids) != 0 {
			end := time.Now()
			data, _ := json.Marshal(actual)
			remember(db.FinishTask(historyCtx, ids[j], store.Task{Status: status, Log: logPath, End: end.UnixMilli(),
				Elapsed: end.Sub(started).Milliseconds(), OutputSize: size, Error: message, Parameters: string(data)}))
		}
		emit(Event{Kind: TaskFinished, Path: request.Path, Status: status, Output: output, OutputSize: size})
	}
	if failed {
		result.Err = ErrTaskFailures
		if ctx.Err() != nil {
			result.Err = ctx.Err()
		}
	}
	return result
}

func failureStatus(ctx context.Context) string {
	if ctx.Err() != nil {
		return "interrupted"
	}
	return "failed"
}

func preflight(ctx context.Context, c config.Settings, work, path string, codec deps.VideoCodec) error {
	log, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	check := taskCommand(ctx, work, c.Tool(deps.FFmpeg), "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=s=1280x720:r=30",
		"-frames:v", "5", "-c:v", codec.Encoder(), "-f", "null", "-")
	check.Stdout, check.Stderr = log, log
	if err := check.Run(); err != nil {
		return fmt.Errorf("%s NVENC initialization failed: %w", codec.Encoder(), err)
	}
	return nil
}

func encodeLogged(ctx context.Context, c config.Settings, request Request, work, path string, emit func(Event), saveParameters func([]string)) (string, int64, error) {
	log, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", 0, err
	}
	defer log.Close()
	fmt.Fprintln(log, "Source:", request.Path)
	output, size, err := encodeRecording(ctx, c, request, work, log, emit, saveParameters)
	if err != nil {
		fmt.Fprintln(log, "Error:", err)
	} else if output != "" {
		fmt.Fprintln(log, "Saved:", output)
	}
	return output, size, err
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
