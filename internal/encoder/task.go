package encoder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"nabe/internal/deps"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

func encode(ctx context.Context, tools deps.Report, temp string, review export.Review, task export.Entry, created filesystem.CreatedDirectories, log io.Writer, progress func(Progress)) (int64, error) {
	if err := task.CheckInputs(); err != nil {
		return 0, err
	}
	probe := tools[deps.FFprobe].Path
	source, err := media.ProbeForExport(ctx, probe, task.Input.Path)
	if err != nil {
		return 0, fmt.Errorf("probe input: %w", err)
	}
	if !reflect.DeepEqual(source, task.Source) {
		return 0, errors.New("media properties changed since review")
	}
	if err := task.CheckInputs(); err != nil {
		return 0, err
	}
	if len(task.Output.ParentSlots) > 0 {
		if err := review.CheckTarget(task.Output); err != nil {
			return 0, err
		}
	}
	out, err := created.Prepare(task.Output)
	if err != nil {
		return 0, err
	}
	if err := review.CheckTarget(out); err != nil {
		return 0, err
	}

	work, err := os.MkdirTemp(temp, "encode.")
	if err != nil {
		return 0, err
	}
	original, err := os.Lstat(work)
	if err != nil {
		return 0, err
	}
	defer func() {
		if current, err := os.Lstat(work); err == nil && os.SameFile(original, current) && filesystem.CheckPath(work) == nil {
			os.RemoveAll(work)
		}
	}()
	switch {
	case !review.Danmaku.Enabled:
		fmt.Fprintln(log, "Danmaku disabled")
	case task.XML.Path == "":
		fmt.Fprintln(log, "No XML selected, encoding without danmaku")
	case task.XML.Stamp.Size == 0:
		fmt.Fprintln(log, "Empty XML, encoding without danmaku:", task.XML.Path)
	default:
		factory := tools[deps.Danmaku]
		if !factory.Ready {
			return 0, fmt.Errorf("danmaku unavailable: %s", strings.Join(factory.Issues, "; "))
		}
		if err := makeOverlay(ctx, review.Danmaku, work, factory.Path, task.XML.Path, source.Video(), log); err != nil {
			return 0, fmt.Errorf("DanmakuFactory: %w", err)
		}
	}

	if err := task.CheckInputs(); err != nil {
		return 0, err
	}
	if err := out.Check(); err != nil {
		return 0, err
	}
	partial, err := os.CreateTemp(filepath.Dir(out.Path), ".nabe.*.partial")
	if err != nil {
		return 0, err
	}
	path := partial.Name()
	staged, err := partial.Stat()
	if err != nil {
		partial.Close()
		return 0, err
	}
	var verified filesystem.Stamp
	defer func() {
		if err := out.RemoveStage(path, staged, verified); err != nil {
			fmt.Fprintln(log, "remove staging file:", err)
		}
	}()

	args := ffmpegArgs(review.Settings, task)
	cmd := taskCommand(ctx, work, tools[deps.FFmpeg].Path, args...)
	stageOutput(cmd, partial)
	fmt.Fprintf(log, "Staging %q for %q\n%q\n", path, out.Path, cmd.Args)
	metrics := Progress{Input: task.Input.Path, Duration: source.Duration()}
	runErr := runFFmpeg(cmd, log, &metrics, progress)
	if err := errors.Join(runErr, partial.Close()); err != nil {
		return 0, fmt.Errorf("FFmpeg: %w (see task log)", err)
	}

	if err := filesystem.CheckPath(path); err != nil {
		return 0, err
	}
	info, err := filesystem.Regular(path)
	if err != nil {
		return 0, err
	}
	if !os.SameFile(info, staged) || info.Size() == 0 {
		return 0, fmt.Errorf("empty or replaced staged output: %s", path)
	}
	verified, err = filesystem.Fingerprint(path, info)
	if err != nil {
		return 0, err
	}
	converted, err := media.ProbeForExport(ctx, probe, path)
	if err != nil {
		return 0, fmt.Errorf("probe output: %w", err)
	}
	if err := converted.CheckOutput(source, task.Streams, review.Export.Container, metrics.Seconds); err != nil {
		return 0, err
	}
	if err := review.CheckTarget(out); err != nil {
		return 0, err
	}
	if err := task.CheckInputs(); err != nil {
		return 0, err
	}
	if err := out.Publish(ctx, path, verified); err != nil {
		return 0, fmt.Errorf("publish: %w", err)
	}
	return verified.Size, nil
}
