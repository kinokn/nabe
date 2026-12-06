package encoder

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Stream struct {
	Type          string `json:"codec_type"`
	Codec         string `json:"codec_name"`
	Width, Height int
	FPS           string `json:"avg_frame_rate"`
}

type Media struct {
	Streams []Stream
	Format  struct {
		Duration string
		Name     string `json:"format_name"`
		Bitrate  string `json:"bit_rate"`
	}
}

func (m Media) Video() Stream {
	for _, stream := range m.Streams {
		if stream.Type == "video" {
			return stream
		}
	}
	return Stream{}
}

func Probe(ctx context.Context, tool string, path string) (Media, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var info Media
	out, err := exec.CommandContext(ctx, tool, "-v", "error", "-show_entries",
		"stream=codec_type,codec_name,width,height,avg_frame_rate:format=duration,format_name,bit_rate", "-of", "json", path).Output()
	if err == nil {
		err = json.Unmarshal(out, &info)
	} else if failure, ok := err.(*exec.ExitError); ok && len(failure.Stderr) > 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(failure.Stderr)))
	}
	return info, err
}

func (m Media) Duration() float64 {
	duration, err := strconv.ParseFloat(m.Format.Duration, 64)
	if err != nil || duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		return 0
	}
	return duration
}

// CheckOutput validates the streams we map and the duration within ordinary
// muxing and frame rounding tolerances.
func (m Media) CheckOutput(source Media, codec string) error {
	if !slices.Contains(strings.Split(m.Format.Name, ","), "mp4") {
		return fmt.Errorf("output is not an MP4 container")
	}
	width, height := source.Video().Width, source.Video().Height
	video, audio, expectedAudio := 0, 0, 0
	for _, stream := range source.Streams {
		if stream.Type == "audio" {
			expectedAudio++
		}
	}
	for _, stream := range m.Streams {
		switch stream.Type {
		case "video":
			video++
			if stream.Codec != codec || stream.Width != width || stream.Height != height {
				return fmt.Errorf("encoded video failed %s codec or dimensions validation", codec)
			}
		case "audio":
			audio++
			if stream.Codec != "aac" {
				return fmt.Errorf("unexpected output audio codec: %s", stream.Codec)
			}
		default:
			return fmt.Errorf("unexpected output stream: %s", stream.Type)
		}
	}
	if video != 1 || audio != expectedAudio {
		return fmt.Errorf("unexpected output stream counts (video %d, audio %d of %d)", video, audio, expectedAudio)
	}
	duration, actual := source.Duration(), m.Duration()
	tolerance := max(0.25, min(2, duration*0.005))
	if duration == 0 || actual == 0 || math.Abs(duration-actual) > tolerance {
		return fmt.Errorf("output duration %.3fs differs from original %.3fs", actual, duration)
	}
	return nil
}
