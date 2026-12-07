package media

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Stream struct {
	Index         int
	Type          string `json:"codec_type"`
	Codec         string `json:"codec_name"`
	Width, Height int
	FPS           string `json:"avg_frame_rate"`
	SampleRate    string `json:"sample_rate,omitempty"`
	Channels      int    `json:"channels,omitempty"`
	ChannelLayout string `json:"channel_layout,omitempty"`
	Bitrate       string `json:"bit_rate,omitempty"`
}

type Info struct {
	Streams []Stream
	Format  struct {
		Duration string
		Name     string `json:"format_name"`
		Bitrate  string `json:"bit_rate"`
	}
}

func (m Info) Video() Stream {
	for _, stream := range m.Streams {
		if stream.Type == "video" {
			return stream
		}
	}
	return Stream{}
}

func (m Info) Duration() float64 {
	duration, err := strconv.ParseFloat(m.Format.Duration, 64)
	if err != nil || duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		return 0
	}
	return duration
}

func Probe(ctx context.Context, tool, path string) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, "-v", "error", "-protocol_whitelist", "file", "-show_entries",
		"stream=index,codec_type,codec_name,width,height,avg_frame_rate,sample_rate,channels,channel_layout,bit_rate:format=duration,format_name,bit_rate",
		"-of", "json", path)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return Info{}, ctx.Err()
	}
	if err != nil {
		if failure, ok := err.(*exec.ExitError); ok && len(failure.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(failure.Stderr)))
		}
		return Info{}, err
	}
	var info Info
	if err := json.Unmarshal(out, &info); err != nil {
		return Info{}, err
	}
	if info.Format.Name == "" || info.Video().Type != "video" {
		return Info{}, fmt.Errorf("no video stream or container information")
	}
	return info, nil
}
