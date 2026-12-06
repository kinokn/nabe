package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/store"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type encodeRequest struct {
	path     string
	result   string // Existing canonical output selected for re-encoding, if any.
	previous fs.FileInfo
	codec    deps.VideoCodec
}

func (r encodeRequest) videoCodec() deps.VideoCodec {
	if r.codec == "" {
		return deps.AV1
	}
	return r.codec
}

type mediaStream struct {
	Type          string `json:"codec_type"`
	Codec         string `json:"codec_name"`
	Width, Height int
	FPS           string `json:"avg_frame_rate"`
}

type mediaInfo struct {
	Streams []mediaStream
	Format  struct{ Duration string }
}

func (m mediaInfo) video() mediaStream {
	for _, stream := range m.Streams {
		if stream.Type == "video" {
			return stream
		}
	}
	return mediaStream{}
}

func inspectMedia(ctx context.Context, c config.Settings, path string) (mediaInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var info mediaInfo
	out, err := exec.CommandContext(ctx, c.Tool("ffprobe"), "-v", "error", "-show_entries",
		"stream=codec_type,codec_name,width,height,avg_frame_rate:format=duration", "-of", "json", path).Output()
	if err == nil {
		err = json.Unmarshal(out, &info)
	} else if failure, ok := err.(*exec.ExitError); ok && len(failure.Stderr) > 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(failure.Stderr)))
	}
	return info, err
}

func taskCommand(ctx context.Context, dir, tool string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
	return cmd
}

func runBatch(ctx context.Context, c config.Settings, index *fileIndex, requests []encodeRequest, updates chan<- taskUpdate) {
	defer close(updates)
	err, cacheErr := encodeBatch(ctx, c, index, requests, updates)
	updates <- taskUpdate{done: true, err: err, cacheErr: cacheErr}
}

type encodingParameters struct {
	Encoder, PixelFormat, FPSMode, Font, FontFile string
	FontSize, ReferenceHeight                     int
	Opacity, DisplayArea, ScrollArea              string
	Outline, Shadow, ScrollSeconds                string
	FFmpeg                                        []string `json:",omitempty"`
	Output                                        string   `json:",omitempty"`
}

func configuredParameters(c config.Settings, codec deps.VideoCodec) encodingParameters {
	return encodingParameters{Encoder: codec.Encoder(), PixelFormat: "yuv420p", FPSMode: "passthrough",
		Font: c.FontName, FontFile: c.FontFile, FontSize: c.FontSize, ReferenceHeight: c.ReferenceHeight,
		Opacity: c.Opacity, DisplayArea: c.DisplayArea, ScrollArea: c.ScrollArea,
		Outline: c.Outline, Shadow: c.Shadow, ScrollSeconds: c.ScrollSeconds}
}

func encodeBatch(ctx context.Context, c config.Settings, index *fileIndex, requests []encodeRequest, updates chan<- taskUpdate) (batchErr, cacheErr error) {
	if len(requests) == 0 {
		return nil, nil
	}
	codec := requests[0].videoCodec()
	for _, request := range requests {
		if request.videoCodec() != codec || codec.Encoder() == "" {
			return errors.New("an encoding batch requires one supported video codec"), nil
		}
	}
	lock, err := lockBatch(c)
	if err != nil {
		return err, nil
	}
	defer lock.Close()
	db, cacheErr := index.open()
	historyCtx := context.Background()
	var ids []int64
	var batchLog string
	remember := func(err error) {
		if cacheErr == nil {
			cacheErr = err
		}
	}
	params := configuredParameters(c, codec)
	if db != nil {
		remember(db.Recover(historyCtx))
		data, _ := json.Marshal(params)
		tasks := make([]store.Task, 0, len(requests))
		for _, request := range requests {
			tasks = append(tasks, store.Task{Path: relativeKey(c.Source, request.path), Redo: request.result != "", Parameters: string(data)})
		}
		var err error
		ids, err = db.Queue(historyCtx, scopeRoots(c), tasks)
		if err != nil {
			remember(err)
			ids = nil
		}
	}
	if len(ids) != 0 {
		defer func() {
			if batchErr == nil {
				return
			}
			status := "failed"
			if ctx.Err() != nil {
				status = "interrupted"
			}
			remember(db.FinishPending(historyCtx, ids[0], ids[len(ids)-1], store.Task{Status: status,
				End: time.Now().UnixMilli(), Error: batchErr.Error(), Log: batchLog}))
		}()
	}
	logDir, err := os.MkdirTemp(c.Layout().Logs(), "job.")
	if err != nil {
		return err, cacheErr
	}
	work, err := os.MkdirTemp(c.Layout().Temp(), "job.")
	if err != nil {
		return err, cacheErr
	}
	defer os.RemoveAll(work)
	batchLog = filepath.Join(logDir, "batch.log")
	updates <- taskUpdate{key: "batchlog", value: batchLog}
	log, err := os.OpenFile(batchLog, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err, cacheErr
	}
	check := taskCommand(ctx, work, c.Tool("ffmpeg"), "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=s=1280x720:r=30",
		"-frames:v", "5", "-c:v", codec.Encoder(), "-f", "null", "-")
	check.Stdout, check.Stderr = log, log
	err = check.Run()
	log.Close()
	if err != nil {
		return fmt.Errorf("%s NVENC initialization failed: %w", codec.Encoder(), err), cacheErr
	}
	failures := 0
	for j, request := range requests {
		if err := ctx.Err(); err != nil {
			return err, cacheErr
		}
		updates <- taskUpdate{key: "file", value: request.path}
		logPath := filepath.Join(logDir, fmt.Sprintf("task-%d.log", j+1))
		updates <- taskUpdate{key: "log", value: logPath}
		start := time.Now()
		var saveParameters func([]string)
		var savePublication func(store.Stamp, store.Stamp, store.Stamp)
		actual := params
		if db != nil {
			savePublication = func(input, xml, output store.Stamp) {
				remember(db.Published(historyCtx, scopeRoots(c), relativeKey(c.Source, request.path), input, xml, output, indexOutputValid))
			}
		}
		if len(ids) != 0 {
			remember(db.StartTask(historyCtx, ids[j], logPath, start))
			saveParameters = func(args []string) {
				actual.FFmpeg = args
				data, _ := json.Marshal(actual)
				remember(db.TaskParameters(historyCtx, ids[j], string(data)))
			}
		}
		out, size, err := encodeLogged(ctx, c, index, request, work, logPath, updates, saveParameters, savePublication)
		result, message, finalParameters := "skipped", "", ""
		switch {
		case err != nil:
			failures++
			result, message = "failed", err.Error()
			if tail := taskErrorTail(logPath); tail != "" && !strings.Contains(message, tail) {
				message += "\n" + tail
			}
			if ctx.Err() != nil {
				result = "interrupted"
			}
		case out != "":
			result = "done"
			if len(ids) != 0 {
				actual.Output = out
				data, _ := json.Marshal(actual)
				finalParameters = string(data)
			}
			updates <- taskUpdate{key: "output-size", value: strconv.FormatInt(size, 10)}
			updates <- taskUpdate{key: "published", value: out}
		}
		if len(ids) != 0 {
			end := time.Now()
			remember(db.FinishTask(historyCtx, ids[j], store.Task{Status: result, Log: logPath, End: end.UnixMilli(),
				Elapsed: end.Sub(start).Milliseconds(), OutputSize: size, Error: message, Parameters: finalParameters}))
		}
		updates <- taskUpdate{key: "result", value: result}
	}
	if failures != 0 {
		return errTaskFailures, cacheErr
	}
	return nil, cacheErr
}

var errTaskFailures = errors.New("one or more tasks failed")

func encodeLogged(ctx context.Context, c config.Settings, index *fileIndex, request encodeRequest, work, logPath string, updates chan<- taskUpdate, saveParameters func([]string), savePublication func(store.Stamp, store.Stamp, store.Stamp)) (string, int64, error) {
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", 0, err
	}
	defer log.Close()
	fmt.Fprintln(log, "Source:", request.path)
	result, size, err := encodeRecording(ctx, c, index, request, work, log, updates, saveParameters, savePublication)
	if err != nil {
		fmt.Fprintln(log, "Error:", err)
	} else if result != "" {
		fmt.Fprintln(log, "Saved:", result)
	}
	return result, size, err
}

func encodeRecording(ctx context.Context, c config.Settings, index *fileIndex, request encodeRequest, work string, log io.Writer, updates chan<- taskUpdate, saveParameters func([]string), savePublication func(store.Stamp, store.Stamp, store.Stamp)) (string, int64, error) {
	source := request.path
	if !isVideo(source) || !config.Contains(c.Source, source) {
		return "", 0, fmt.Errorf("invalid recording path: %s", source)
	}
	if err := checkPath(source); err != nil {
		return "", 0, err
	}
	input, err := regular(source)
	if err != nil {
		return "", 0, err
	}
	shared, err := conflictInDirectory(source)
	if err != nil {
		return "", 0, err
	}
	if shared {
		return "", 0, fmt.Errorf("conflicting recording names: %s", source)
	}
	xml := stem(source) + ".xml"
	xmlInfo, err := optionalFile(xml)
	if err != nil {
		return "", 0, err
	}
	cutoff := time.Now().Add(-c.MinimumAge)
	if input.ModTime().After(cutoff) || (xmlInfo != nil && xmlInfo.ModTime().After(cutoff)) {
		if request.result != "" {
			return "", 0, fmt.Errorf("recently modified input: %s", source)
		}
		fmt.Fprintln(log, "Skipped: input was recently modified")
		return "", 0, nil
	}
	final, err := c.OutputPath(source)
	if err != nil {
		return "", 0, err
	}
	var previous fs.FileInfo
	if c.OverwriteOutput || request.result != "" {
		if err := checkPath(final); err != nil {
			return "", 0, err
		}
		previous, err = optionalFile(final)
		if err != nil {
			return "", 0, err
		}
	}
	if previous != nil {
		info, err := index.probe(ctx, c, final)
		codec := info.video().Codec
		if err != nil || os.SameFile(previous, input) || deps.VideoCodec(codec).Encoder() == "" {
			return "", 0, fmt.Errorf("inspect the existing output before continuing: %s", final)
		}
	}
	if request.result != "" {
		if request.result != final || previous == nil || request.previous == nil {
			return "", 0, fmt.Errorf("the output selected for re-encoding is unavailable: %s", request.result)
		}
		if err := unchanged(final, request.previous); err != nil {
			return "", 0, err
		}
	}
	info, err := index.sourceMedia(ctx, c, recording{Path: source, fingerprint: fingerprint(input)}, true)
	if err != nil {
		return "", 0, err
	}
	video := info.video()
	if video.Width <= 0 || video.Height <= 0 {
		return "", 0, errors.New("could not read video dimensions")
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
	} else {
		fmt.Fprintln(log, "No XML: encoding video without danmaku")
	}
	outputDir := filepath.Dir(final)
	if err := os.MkdirAll(outputDir, 0700); err != nil {
		return "", 0, err
	}
	if err := checkPath(outputDir); err != nil {
		return "", 0, err
	}
	partial, err := os.CreateTemp(outputDir, ".nabe.*.partial.mp4")
	if err != nil {
		return "", 0, err
	}
	partial.Close()
	defer os.Remove(partial.Name())

	updates <- taskUpdate{key: "duration", value: info.Format.Duration}
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "warning", "-nostats", "-stats_period", "1", "-progress", "pipe:1",
		"-y", "-i", source, "-map", "0:v:0", "-map", "0:a?"}
	args = append(args, filter...)
	codec := request.videoCodec()
	args = append(args, "-fps_mode", "passthrough", "-c:v", codec.Encoder(), "-pix_fmt", "yuv420p")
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
	if err := runFFmpeg(taskCommand(ctx, taskDir, c.Tool("ffmpeg"), args...), log, updates); err != nil {
		return "", 0, err
	}
	converted, err := index.probe(ctx, c, partial.Name())
	if err != nil {
		return "", 0, err
	}
	expected := mediaStream{Type: "video", Codec: string(codec), Width: video.Width, Height: video.Height}
	actual := converted.video()
	actual.FPS = ""
	if actual != expected {
		return "", 0, fmt.Errorf("encoded video failed %s codec or dimensions validation", codec)
	}
	out, err := regular(partial.Name())
	if err != nil {
		return "", 0, err
	}
	for _, item := range []struct {
		path string
		info fs.FileInfo
	}{{source, input}, {xml, xmlInfo}} {
		if err := unchanged(item.path, item.info); err != nil {
			return "", 0, err
		}
	}
	if c.OverwriteOutput || request.result != "" {
		if err := unchanged(final, previous); err != nil {
			return "", 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	destination := final
	switch {
	case !c.OverwriteOutput:
		destination, err = publishNumbered(partial.Name(), final, filepath.Dir(source))
	case previous != nil:
		err = os.Rename(partial.Name(), destination)
	default:
		err = renameNew(partial.Name(), destination)
	}
	if err != nil {
		return "", 0, err
	}
	if savePublication != nil && destination == final {
		savePublication(fingerprint(input), fingerprint(xmlInfo), fingerprint(out))
	}
	return destination, out.Size(), nil
}

func publishNumbered(partial, final, sourceDir string) (string, error) {
	outputDir := filepath.Dir(final)
	names, err := outputNames(outputDir)
	if err != nil {
		return "", err
	}
	sources, err := outputNames(sourceDir)
	if err != nil {
		return "", err
	}
	for number := 0; ; number++ {
		candidate := final
		if number != 0 {
			candidate = fmt.Sprintf("%s (%d).mp4", stem(final), number)
			// Leave canonical output names available to other recordings in the folder.
			key := strings.ToLower(filepath.Base(stem(candidate)))
			if _, taken := sources[key+".flv"]; taken {
				continue
			}
			if _, taken := sources[key+".mp4"]; taken {
				continue
			}
		}
		if _, taken := names[strings.ToLower(filepath.Base(candidate))]; taken {
			continue
		}
		err := renameNew(partial, candidate)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("publish %s: %w", candidate, err)
		}
		return candidate, nil
	}
}

func unchanged(path string, before fs.FileInfo) error {
	if err := checkPath(path); err != nil {
		return err
	}
	after, err := optionalFile(path)
	if err != nil {
		return err
	}
	if before == nil && after == nil {
		return nil
	}
	if before != nil && after != nil && os.SameFile(before, after) &&
		before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) {
		return nil
	}
	return fmt.Errorf("file changed while the operation was in progress: %s", path)
}

func makeOverlay(ctx context.Context, c config.Settings, dir, xml string, video mediaStream, log io.Writer) error {
	fonts := filepath.Join(dir, "fonts")
	if err := os.Mkdir(fonts, 0700); err != nil {
		return err
	}
	if c.FontFile != "" {
		font, err := os.Open(c.FontFile)
		if err != nil {
			return err
		}
		font.Close()
		if err := stageFont(c.FontFile, filepath.Join(fonts, filepath.Base(c.FontFile))); err != nil {
			return err
		}
	}
	dimensions := fmt.Sprintf("%dx%d", video.Width, video.Height)
	fontSize := max(1, (c.FontSize*video.Height+c.ReferenceHeight/2)/c.ReferenceHeight)
	fmt.Fprintf(log, "Frame: %s, ASS font size: %d\n", dimensions, fontSize)
	cmd := taskCommand(ctx, dir, c.Tool("DanmakuFactory"), "-o", "ass", "overlay.ass", "-i", "xml", xml,
		"-r", dimensions, "-N", c.FontName, "-S", strconv.Itoa(fontSize), "--font-size-strict",
		"-O", c.Opacity, "--displayarea", c.DisplayArea, "--scrollarea", c.ScrollArea,
		"--scrolltime", c.ScrollSeconds, "-L", c.Outline, "-D", c.Shadow)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return err
	}
	info, err := regular(filepath.Join(dir, "overlay.ass"))
	if err == nil && info.Size() == 0 {
		err = errors.New("DanmakuFactory produced an empty ASS file")
	}
	return err
}

func runFFmpeg(cmd *exec.Cmd, log io.Writer, updates chan<- taskUpdate) error {
	cmd.Stderr = log
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scan := bufio.NewScanner(out)
	metrics := taskUpdate{key: "progress"}
	for scan.Scan() {
		key, value, _ := strings.Cut(scan.Text(), "=")
		switch key {
		case "fps":
			metrics.fps, _ = strconv.ParseFloat(value, 64)
		case "speed":
			metrics.speed, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "x"), 64)
		case "out_time_us":
			micros, _ := strconv.ParseFloat(value, 64)
			metrics.seconds = max(0, micros/1e6)
		case "progress":
			updates <- metrics
		}
	}
	if err := scan.Err(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	return cmd.Wait()
}
