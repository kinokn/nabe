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
	Disposition struct {
		AttachedPic int `json:"attached_pic"`
	} `json:"disposition,omitzero"`
	// Identify tracks and attachments when reviewing omissions.
	Tags struct {
		Language, Title, Filename string
	} `json:"tags,omitzero"`
	SideData []struct {
		Type     string `json:"side_data_type"`
		Rotation int
	} `json:"side_data_list,omitempty"`
	PixelFormat string `json:"pix_fmt,omitempty"`
	Bits        string `json:"bits_per_raw_sample,omitempty"`
	Transfer    string `json:"color_transfer,omitempty"`
	FieldOrder  string `json:"field_order,omitempty"`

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

func (s Stream) IsVideo() bool { return s.Type == "video" && s.Disposition.AttachedPic == 0 }

type Info struct {
	Streams []Stream
	Format  Format
}

type Format struct {
	Duration string
	Name     string `json:"format_name"`
	Bitrate  string `json:"bit_rate"`
	Tags     struct {
		Brand string `json:"major_brand"`
	} `json:",omitzero"`
}

func (m Info) Video() Stream {
	for _, stream := range m.Streams {
		if stream.IsVideo() {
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
	return probe(ctx, tool, path, false)
}

// ProbeForExport requests the metadata needed only for selected files and staged outputs.
func ProbeForExport(ctx context.Context, tool, path string) (Info, error) {
	return probe(ctx, tool, path, true)
}

func probe(ctx context.Context, tool, path string, detailed bool) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	entries := "stream=index,codec_type,codec_name,width,height,avg_frame_rate,sample_rate,channels,channel_layout,bit_rate"
	if detailed {
		entries += ",pix_fmt,bits_per_raw_sample,color_transfer,field_order" +
			":stream_side_data=side_data_type,rotation:stream_tags=language,title,filename:format_tags=major_brand"
	}
	entries += ":stream_disposition=attached_pic:format=duration,format_name,bit_rate"
	cmd := exec.CommandContext(ctx, tool, "-v", "error", "-protocol_whitelist", "file", "-show_entries", entries, "-of", "json", path)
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
