package encoder

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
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
	Format  struct{ Duration string }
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
		"stream=codec_type,codec_name,width,height,avg_frame_rate:format=duration", "-of", "json", path).Output()
	if err == nil {
		err = json.Unmarshal(out, &info)
	} else if failure, ok := err.(*exec.ExitError); ok && len(failure.Stderr) > 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(failure.Stderr)))
	}
	return info, err
}
