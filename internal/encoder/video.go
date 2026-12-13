package encoder

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"nabe/internal/deps"
	"nabe/internal/export"
)

func taskCommand(ctx context.Context, dir, tool string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TMPDIR="+dir, "TMP="+dir, "TEMP="+dir)
	cmd.WaitDelay = time.Second
	return cmd
}

func ffmpegArgs(settings export.Settings, task export.Entry) []string {
	args := []string{"-nostdin", "-hide_banner", "-loglevel", "warning", "-nostats", "-progress", "pipe:1", "-xerror", "-protocol_whitelist", "file", "-i", task.Input.Path, "-map_metadata", "0", "-map_chapters", "0"}
	enc := settings.Encoding
	output := 0
	for i, mapping := range task.Streams {
		if mapping.DropReason != "" {
			continue
		}
		stream := task.Source.Streams[i]
		spec := ":" + strconv.Itoa(output)
		output++
		args = append(args, "-map", "0:"+strconv.Itoa(mapping.Index))
		var flags []string
		for name, value := range stream.Disposition {
			if value == 1 {
				flags = append(flags, name)
			}
		}
		slices.Sort(flags)
		if len(flags) == 0 {
			flags = []string{"0"}
		}
		args = append(args, "-disposition"+spec, strings.Join(flags, "+"))
		if stream.Tags.Title != "" && settings.Export.Container == "mp4" {
			// The MOV muxer stores track names in handler_name.
			args = append(args, "-metadata:s"+spec, "handler_name="+stream.Tags.Title)
		}
		switch {
		case stream.IsVideo():
			args = append(args, "-c"+spec, deps.NVENCEncoder(enc.Codec), "-fps_mode"+spec, "passthrough")
			if stream.PixelFormat == "yuv420p10le" {
				args = append(args, "-pix_fmt"+spec, "p010le")
			}
			if task.XML.Stamp.Size > 0 {
				args = append(args, "-filter"+spec, "ass=overlay.ass:fontsdir=fonts")
			}
			if enc.CQ != 0 {
				// FFmpeg 8.1 clears average bitrate and VBV size in CQ mode.
				// Leave maxrate unset; no separate -b:v override is needed.
				args = append(args, "-rc"+spec, "vbr", "-cq"+spec, strconv.Itoa(enc.CQ))
			}
			if enc.Preset != "default" {
				args = append(args, "-preset"+spec, enc.Preset)
			}
		case stream.Type == "audio":
		// One audio policy for the entire batch.
		default:
			args = append(args, "-c"+spec, "copy")
		}
	}
	return append(args, "-c:a", enc.Audio, "-f", settings.Export.Muxer())
}

func runFFmpeg(cmd *exec.Cmd, log io.Writer, p *Progress, progress func(Progress)) error {
	cmd.Stderr = log
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scan := bufio.NewScanner(out)
	for scan.Scan() {
		key, value, _ := strings.Cut(scan.Text(), "=")
		switch key {
		case "fps":
			p.FPS, _ = strconv.ParseFloat(value, 64)
		case "speed":
			p.Speed, _ = strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "x"), 64)
		case "out_time_us":
			micros, _ := strconv.ParseInt(value, 10, 64)
			p.Seconds = max(0, float64(micros)/1e6)
		case "progress":
			if p.Duration > 0 {
				fraction := min(1, p.Seconds/p.Duration)
				p.Fraction = &fraction
				p.ETASeconds = nil
				if p.Speed > 0 {
					eta := max(0, p.Duration-p.Seconds) / p.Speed
					p.ETASeconds = &eta
				}
			}
			if progress != nil {
				progress(*p)
			}
		}
	}
	if err := scan.Err(); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return fmt.Errorf("read progress: %w", err)
	}
	return cmd.Wait()
}
