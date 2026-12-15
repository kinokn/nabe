package encoder

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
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
	for _, stream := range task.Streams {
		if stream.Action == "omit" {
			continue
		}
		spec := ":" + strconv.Itoa(output)
		output++
		args = append(args, "-map", "0:"+strconv.Itoa(stream.Index))
		if stream.IsVideo() {
			args = append(args, "-c"+spec, deps.NVENCEncoder(enc.Codec), "-fps_mode"+spec, "passthrough")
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
		} else {
			args = append(args, "-c"+spec, stream.Action)
		}
	}
	return append(args, "-f", settings.Export.Muxer())
}

func runFFmpeg(cmd *exec.Cmd, log io.Writer, duration float64, report func(Stage, Progress)) (float64, error) {
	cmd.Stderr = log
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	scan := bufio.NewScanner(out)
	var lastOutput float64
	p := Progress{Duration: duration}
	for scan.Scan() {
		key, value, _ := strings.Cut(scan.Text(), "=")
		switch key {
		case "fps", "speed":
			n, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "x"), 64)
			if err == nil && n > 0 && !math.IsInf(n, 0) {
				if key == "fps" {
					p.FPS = n
				} else {
					p.Speed = n
				}
			}
		case "out_time_us":
			if micros, err := strconv.ParseInt(value, 10, 64); err == nil && micros > 0 {
				p.Seconds = float64(micros) / 1e6
				// Verification still needs the last valid time if the final block omits it.
				lastOutput = p.Seconds
			}
		case "progress":
			if duration > 0 && p.Seconds > 0 {
				fraction := min(1, p.Seconds/duration)
				p.Fraction = &fraction
				if p.Speed > 0 {
					eta := max(0, duration-p.Seconds) / p.Speed
					if eta < math.MaxInt64 {
						p.ETASeconds = &eta
					}
				}
			}
			report(Encoding, p)
			// FFmpeg can omit fields or send N/A in the next block.
			p = Progress{Duration: duration}
		}
	}
	if err := scan.Err(); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return 0, fmt.Errorf("read progress: %w", err)
	}
	return lastOutput, cmd.Wait()
}
