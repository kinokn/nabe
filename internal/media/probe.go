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

type SideData struct {
	Type     string `json:"side_data_type"`
	Rotation int
	Matrix   string `json:"displaymatrix,omitempty"`
}

type Stream struct {
	Disposition map[string]int `json:"disposition,omitempty"`
	Tags        struct {
		Language, Title, Filename, Mimetype string
		Handler                             string `json:"handler_name,omitempty"`
	} `json:",omitzero"`
	SideData    []SideData `json:"side_data_list,omitempty"`
	PixelFormat string     `json:"pix_fmt,omitempty"`
	Aspect      string     `json:"sample_aspect_ratio,omitempty"`
	Range       string     `json:"color_range,omitempty"`
	Space       string     `json:"color_space,omitempty"`
	Transfer    string     `json:"color_transfer,omitempty"`
	Primaries   string     `json:"color_primaries,omitempty"`
	FieldOrder  string     `json:"field_order,omitempty"`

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

func (s Stream) IsVideo() bool { return s.Type == "video" && s.Disposition["attached_pic"] == 0 }

type Chapter struct {
	Start string `json:"start_time"`
	End   string `json:"end_time"`
	Tags  struct{ Title string }
}

type Info struct {
	Chapters []Chapter `json:"chapters,omitempty"`
	Streams  []Stream
	Format   struct {
		Duration string
		Name     string `json:"format_name"`
		Bitrate  string `json:"bit_rate"`
		Tags     struct {
			Brand string `json:"major_brand"`
		} `json:",omitzero"`
	}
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
		entries += ",pix_fmt,sample_aspect_ratio,color_range,color_space,color_transfer,color_primaries,field_order" +
			":stream_disposition:stream_tags=language,title,filename,mimetype,handler_name" +
			":stream_side_data=side_data_type,rotation,displaymatrix" +
			":chapter=start_time,end_time:chapter_tags=title:format_tags=major_brand"
	} else {
		entries += ":stream_disposition=attached_pic"
	}
	entries += ":format=duration,format_name,bit_rate"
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
