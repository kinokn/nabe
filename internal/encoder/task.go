package encoder

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"nabe/internal/deps"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

func encode(ctx context.Context, tools deps.Report, temp string, review export.Review, task export.Entry, created filesystem.CreatedDirectories, log io.Writer, result *Result, report func(Stage, Progress)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := task.CheckInputs(); err != nil {
		return err
	}
	// Only directory creation and publication claim reviewed paths.
	// Prepare still verifies the identity of every previously created parent.
	if parents := task.Output.ParentSlots; len(parents) > 0 && created[parents[len(parents)-1]] == "" {
		if err := review.CheckTarget(task.Output); err != nil {
			return err
		}
	}
	out, err := created.Prepare(task.Output)
	if err != nil {
		return err
	}

	work, err := os.MkdirTemp(temp, "encode.")
	if err != nil {
		return err
	}
	original, err := os.Lstat(work)
	if err != nil {
		return err
	}
	defer func() {
		if current, err := os.Lstat(work); err == nil && os.SameFile(original, current) && filesystem.CheckPath(work) == nil {
			os.RemoveAll(work)
		}
	}()
	switch {
	case task.XML.Path == "":
		fmt.Fprintln(log, "No XML selected, encoding without danmaku")
	case task.XML.Stamp.Size == 0:
		fmt.Fprintln(log, "Empty XML, encoding without danmaku:", task.XML.Path)
	default:
		report(Overlay, Progress{})
		factory := tools[deps.Danmaku]
		if !factory.Ready {
			return fmt.Errorf("danmaku unavailable: %s", strings.Join(factory.Issues, "; "))
		}
		for _, stream := range task.Streams {
			if stream.IsVideo() {
				if err := makeOverlay(ctx, review.Danmaku, work, factory.Path, task.XML.Path, stream.Stream, log); err != nil {
					return fmt.Errorf("DanmakuFactory: %w", err)
				}
				break
			}
		}
	}

	if err := task.CheckInputs(); err != nil {
		return err
	}
	if err := out.Check(); err != nil {
		return err
	}
	partial, err := os.CreateTemp(filepath.Dir(out.Path), ".nabe.*.partial")
	if err != nil {
		return err
	}
	path := partial.Name()
	staged, err := partial.Stat()
	if err != nil {
		partial.Close()
		return err
	}
	var verified filesystem.Stamp
	defer func() {
		if err := out.RemoveStage(path, staged, verified); err != nil {
			fmt.Fprintln(log, "remove staging file:", err)
		}
		if result.OutputMedia == nil {
			return
		}
		// Renaming and unlinking the staging name after a hard-link publish
		// can both change ctime. Only reuse metadata for the resulting version.
		stamp, err := filesystem.ReadStamp(out.Path)
		verified.ChangeTime = stamp.ChangeTime
		if err == nil && stamp == verified {
			result.OutputStamp = stamp
		}
	}()

	args := ffmpegArgs(review.Settings, task)
	cmd := taskCommand(ctx, work, tools[deps.FFmpeg].Path, args...)
	stageOutput(cmd, partial)
	fmt.Fprintf(log, "Staging %q for %q\n%q\n", path, out.Path, cmd.Args)
	source := media.Info{Format: task.Format, Streams: make([]media.Stream, len(task.Streams))}
	for i, mapping := range task.Streams {
		source.Streams[i] = mapping.Stream
	}
	duration := source.Duration()
	report(Encoding, Progress{Duration: duration})
	seconds, runErr := runFFmpeg(cmd, log, duration, report)
	// CommandContext may return a killed process's exit status on cancellation.
	if runErr != nil && ctx.Err() != nil {
		runErr = ctx.Err()
	}
	if err := errors.Join(runErr, partial.Close()); err != nil {
		return fmt.Errorf("FFmpeg: %w (see task log)", err)
	}

	report(Verifying, Progress{})
	if err := filesystem.CheckPath(path); err != nil {
		return err
	}
	info, err := filesystem.Regular(path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, staged) || info.Size() == 0 {
		return fmt.Errorf("empty or replaced staged output: %s", path)
	}
	verified, err = filesystem.Fingerprint(path, info)
	if err != nil {
		return err
	}
	converted, err := media.ProbeForExport(ctx, tools[deps.FFprobe].Path, path)
	if err != nil {
		return fmt.Errorf("probe output: %w", err)
	}
	if duration == 0 {
		// With unknown input length we can only verify the muxed timeline.
		duration = seconds
	}
	if err := converted.CheckOutput(task.Streams, review.Export.Muxer(), duration); err != nil {
		return err
	}
	report(Publishing, Progress{})
	if err := review.CheckTarget(out); err != nil {
		return err
	}
	if err := task.CheckInputs(); err != nil {
		return err
	}
	if err := out.Publish(ctx, path, verified); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	result.InputMedia = &source
	result.OutputBytes, result.OutputMedia = verified.Size, &converted
	return nil
}
