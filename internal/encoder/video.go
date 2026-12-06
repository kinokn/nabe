package encoder

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
)

func taskCommand(ctx context.Context, dir, tool string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
	return cmd
}

func encodeRecording(ctx context.Context, c config.Settings, request Request, work string, log io.Writer, emit func(Event), saveParameters func([]string)) (string, int64, error) {
	source := request.Path
	if request.SourceInfo == nil {
		return "", 0, errors.New("recording has not been checked by a live scan")
	}
	if request.Mounts != (filesystem.Mounts{}) {
		current, err := filesystem.InspectMounts(c.Source, c.Output)
		if err != nil {
			return "", 0, err
		}
		if current != request.Mounts {
			return "", 0, errors.New("filesystem changed since the recording was scanned")
		}
	}
	if err := filesystem.CheckPath(source); err != nil {
		return "", 0, err
	}
	input, err := filesystem.Regular(source)
	if err != nil {
		return "", 0, err
	}
	shared, err := recording.SourceConflict(c.Paths(), source)
	if err != nil {
		return "", 0, err
	}
	if shared {
		return "", 0, fmt.Errorf("conflicting recording names: %s", source)
	}
	xml := filesystem.Stem(source) + ".xml"
	var xmlInfo fs.FileInfo
	if c.Danmaku {
		if err := filesystem.CheckPath(xml); err != nil {
			return "", 0, err
		}
		xmlInfo, err = filesystem.OptionalFile(xml)
		if err != nil {
			return "", 0, err
		}
	}
	if !filesystem.SameVersion(input, request.SourceInfo) || (c.Danmaku && !filesystem.SameVersion(xmlInfo, request.DanmakuInfo)) {
		return "", 0, fmt.Errorf("recording or XML changed since confirmation: %s", source)
	}
	cutoff := time.Now().Add(-c.MinimumAge())
	if input.ModTime().After(cutoff) || (xmlInfo != nil && xmlInfo.ModTime().After(cutoff)) {
		if request.Output.Path != "" {
			return "", 0, fmt.Errorf("recently modified input: %s", source)
		}
		fmt.Fprintln(log, "Skipped: input was recently modified")
		return "", 0, nil
	}
	final, err := c.OutputPath(source)
	if err != nil {
		return "", 0, err
	}
	outputDir := filepath.Dir(final)
	if err := filesystem.CheckPath(outputDir); err != nil {
		return "", 0, err
	}
	mounts, err := filesystem.InspectMounts(filepath.Dir(source), outputDir)
	if err != nil {
		return "", 0, err
	}
	var previous fs.FileInfo
	if c.OverwriteOutput || request.Output.Path != "" {
		if err := filesystem.CheckPath(final); err != nil {
			return "", 0, err
		}
		previous, err = filesystem.OptionalFile(final)
		if err != nil {
			return "", 0, err
		}
	}
	if previous != nil {
		if !request.Output.Present() {
			return "", 0, fmt.Errorf("output appeared since confirmation: %s", final)
		}
		info, err := Probe(ctx, c.Tool(deps.FFprobe), final)
		codec := info.Video().Codec
		if err != nil || os.SameFile(previous, input) || deps.VideoCodec(codec).Encoder() == "" {
			return "", 0, fmt.Errorf("inspect the existing output before continuing: %s", final)
		}
	}
	if request.Output.Path != "" {
		if request.Output.Path != final || previous == nil || request.Output.Info == nil {
			return "", 0, fmt.Errorf("the output selected for re-encoding is unavailable: %s", request.Output.Path)
		}
		if err := filesystem.Unchanged(final, request.Output.Info); err != nil {
			return "", 0, err
		}
	}
	info, err := Probe(ctx, c.Tool(deps.FFprobe), source)
	if err != nil {
		return "", 0, err
	}
	video := info.Video()
	if video.Width <= 0 || video.Height <= 0 || info.Duration() == 0 {
		return "", 0, errors.New("could not read video dimensions or duration")
	}
	var filter []string
	taskDir := work
	if xmlInfo != nil && xmlInfo.Size() > 0 {
		if c.Tool("DanmakuFactory") == "" {
			return "", 0, errors.New("DanmakuFactory is required to encode a recording with XML")
		}
		taskDir, err = os.MkdirTemp(work, "overlay.")
		if err != nil {
			return "", 0, err
		}
		defer os.RemoveAll(taskDir)
		if err := makeOverlay(ctx, c, taskDir, xml, video, log); err != nil {
			return "", 0, err
		}
		filter = []string{"-vf", "ass=overlay.ass:fontsdir=fonts"}
	} else if c.Danmaku {
		fmt.Fprintln(log, "No XML: encoding video without danmaku")
	}
	if err := os.MkdirAll(outputDir, 0700); err != nil {
		return "", 0, err
	}
	if err := filesystem.CheckPath(outputDir); err != nil {
		return "", 0, err
	}
	partial, err := os.CreateTemp(outputDir, ".nabe.*.partial.mp4")
	if err != nil {
		return "", 0, err
	}
	staged, statErr := partial.Stat()
	closeErr := partial.Close()
	if err := errors.Join(statErr, closeErr); err != nil {
		return "", 0, err
	}
	defer func() {
		if filesystem.CheckPath(partial.Name()) == nil {
			if info, err := filesystem.Regular(partial.Name()); err == nil && os.SameFile(staged, info) {
				_ = os.Remove(partial.Name())
			}
		}
	}()

	emit(Event{Kind: TaskDuration, Duration: info.Duration()})
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "warning", "-nostats", "-stats_period", "1", "-progress", "pipe:1",
		"-y", "-i", source, "-map", "0:v:0", "-map", "0:a?"}
	args = append(args, filter...)
	codec := c.Codec
	args = append(args, "-fps_mode", "passthrough", "-c:v", codec.Encoder(), "-pix_fmt", "yuv420p", "-rc", "vbr", "-cq", strconv.Itoa(c.Quality), "-b:v", "0")
	audio := []string{"-c:a", "copy"}
	for _, stream := range info.Streams {
		if stream.Type == "audio" && stream.Codec != "aac" {
			audio = []string{"-c:a", "aac", "-b:a", "192k"}
			break
		}
	}
	args = append(args, audio...)
	args = append(args, "-movflags", "+faststart", partial.Name())
	if saveParameters != nil {
		saveParameters(args)
	}
	if err := runFFmpeg(taskCommand(ctx, taskDir, c.Tool("ffmpeg"), args...), log, emit); err != nil {
		return "", 0, err
	}
	if err := filesystem.CheckPath(partial.Name()); err != nil {
		return "", 0, err
	}
	out, err := filesystem.Regular(partial.Name())
	if err != nil {
		return "", 0, err
	}
	if !os.SameFile(staged, out) {
		return "", 0, fmt.Errorf("staged output was replaced: %s", partial.Name())
	}
	converted, err := Probe(ctx, c.Tool(deps.FFprobe), partial.Name())
	if err != nil {
		return "", 0, err
	}
	if out.Size() == 0 {
		return "", 0, errors.New("encoded output is empty")
	}
	if err := converted.CheckOutput(info, string(codec)); err != nil {
		return "", 0, err
	}
	currentMounts, err := filesystem.InspectMounts(filepath.Dir(source), outputDir)
	if err != nil {
		return "", 0, err
	}
	if currentMounts != mounts {
		return "", 0, errors.New("source or output filesystem changed during encoding")
	}
	for _, item := range []struct {
		path string
		info fs.FileInfo
	}{{source, input}, {partial.Name(), out}} {
		if err := filesystem.Unchanged(item.path, item.info); err != nil {
			return "", 0, err
		}
	}
	if c.Danmaku {
		if err := filesystem.Unchanged(xml, xmlInfo); err != nil {
			return "", 0, err
		}
	}
	if c.OverwriteOutput || request.Output.Path != "" {
		if err := filesystem.Unchanged(final, previous); err != nil {
			return "", 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	destination := final
	switch {
	case !c.OverwriteOutput:
		destination, err = publishNumbered(partial.Name(), final, filepath.Dir(source), c.Paths().InPlace())
	case previous != nil:
		err = os.Rename(partial.Name(), destination)
	default:
		err = filesystem.PublishNew(partial.Name(), destination)
	}
	if err != nil {
		return "", 0, err
	}
	return destination, out.Size(), nil
}

func publishNumbered(partial, final, sourceDir string, inPlace bool) (string, error) {
	outputDir := filepath.Dir(final)
	names, err := filesystem.Names(outputDir)
	if err != nil {
		return "", err
	}
	sources := names
	if sourceDir != outputDir {
		sources, err = filesystem.Names(sourceDir)
		if err != nil {
			return "", err
		}
	}
	for number := 0; ; number++ {
		candidate := final
		if number != 0 {
			base := fmt.Sprintf("%s (%d)", filesystem.Stem(final), number)
			candidate = base + ".mp4"
			if !inPlace {
				// Leave canonical output names available to other recordings in the folder.
				key := strings.ToLower(filepath.Base(base))
				if _, taken := sources[key+".flv"]; taken {
					continue
				}
				if _, taken := sources[key+".mp4"]; taken {
					continue
				}
			}
		}
		if _, taken := names[strings.ToLower(filepath.Base(candidate))]; taken {
			continue
		}
		err := filesystem.PublishNew(partial, candidate)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("publish %s: %w", candidate, err)
		}
		return candidate, nil
	}
}

func runFFmpeg(cmd *exec.Cmd, log io.Writer, emit func(Event)) error {
	cmd.Stderr = log
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scan := bufio.NewScanner(out)
	metrics := Event{Kind: TaskProgress}
	for scan.Scan() {
		key, value, _ := strings.Cut(scan.Text(), "=")
		switch key {
		case "fps":
			metrics.FPS, _ = strconv.ParseFloat(value, 64)
		case "speed":
			metrics.Speed, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "x"), 64)
		case "out_time_us":
			micros, _ := strconv.ParseFloat(value, 64)
			metrics.Seconds = max(0, micros/1e6)
		case "progress":
			emit(metrics)
		}
	}
	if err := scan.Err(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	return cmd.Wait()
}
