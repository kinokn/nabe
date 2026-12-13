package media

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Action is "copy", "omit", or the requested codec for transcoding.
type Mapping struct {
	Stream
	Action string
}

// FFmpeg autorotates before the ASS filter. Only the canvas size is needed.
func (s Stream) Dimensions() (int, int) {
	for _, data := range s.SideData {
		if data.Rotation == 90 || data.Rotation == -90 {
			return s.Height, s.Width
		}
	}
	return s.Width, s.Height
}

// Some decoders (including HEVC) report the depth only in the pixel format.
func (s Stream) depth() int {
	if bits, _ := strconv.Atoi(s.Bits); bits > 0 {
		return bits
	}
	format := s.PixelFormat
	if len(format) >= 4 && (strings.HasSuffix(format, "le") || strings.HasSuffix(format, "be")) {
		bits, _ := strconv.Atoi(format[len(format)-4 : len(format)-2])
		return bits
	}
	return 0
}

func (s Stream) hdr() bool {
	return s.Transfer == "smpte2084" || s.Transfer == "arib-std-b67"
}

func (s Stream) CheckVideo(overlay bool) error {
	if s.Width <= 0 || s.Height <= 0 {
		return fmt.Errorf("unknown video dimensions")
	}
	if s.FieldOrder != "" && s.FieldOrder != "unknown" && s.FieldOrder != "progressive" {
		return fmt.Errorf("unsupported field order %s", s.FieldOrder)
	}
	for _, data := range s.SideData {
		if data.Type == "DOVI configuration record" {
			return fmt.Errorf("Dolby Vision is not supported")
		}
	}
	depth := s.depth()
	if depth > 10 || s.hdr() && depth != 10 {
		return fmt.Errorf("unsupported video depth for %s (%s)", s.PixelFormat, s.Transfer)
	}
	if overlay && depth > 8 {
		return fmt.Errorf("cannot render danmaku on HDR or high bit depth video")
	}
	return nil
}

func (m Info) CheckOutput(streams []Mapping, muxer string, duration float64) error {
	if !slices.Contains(strings.Split(m.Format.Name, ","), muxer) ||
		muxer == "mp4" && strings.TrimSpace(m.Format.Tags.Brand) == "qt" {
		return fmt.Errorf("expected %s, got %s (%s)", muxer, m.Format.Name, m.Format.Tags.Brand)
	}
	actual := m.Duration()
	tolerance := max(0.25, min(2, duration*0.005))
	if actual == 0 || duration <= 0 || math.Abs(duration-actual) > tolerance {
		return fmt.Errorf("output duration %.3fs differs from expected %.3fs", actual, duration)
	}

	// Covers and attachments can move. Match in order within each kind.
	// Muxers may add their own data tracks, for example for MP4 chapters.
	remaining := slices.Clone(m.Streams)
	for _, want := range streams {
		if want.Action == "omit" {
			continue
		}
		i := slices.IndexFunc(remaining, func(got Stream) bool {
			return got.Type == want.Type && got.IsVideo() == want.IsVideo()
		})
		if i < 0 {
			return fmt.Errorf("missing %s stream #%d", want.Type, want.Index)
		}
		got := remaining[i]
		remaining = slices.Delete(remaining, i, i+1)
		codec := want.Action
		if codec == "copy" {
			codec = want.Codec
		}
		if codec != "" && got.Codec != codec {
			return fmt.Errorf("stream #%d: expected %s, got %s", want.Index, codec, got.Codec)
		}
		if want.IsVideo() {
			w, h := want.Dimensions()
			if got.Width != w || got.Height != h {
				return fmt.Errorf("expected %dx%d video, got %dx%d", w, h, got.Width, got.Height)
			}
			if bits := want.depth(); bits > 8 && got.depth() < bits {
				return fmt.Errorf("video lost bit depth: expected %d bits, got %s", bits, got.PixelFormat)
			}
			if want.hdr() && got.Transfer != want.Transfer {
				return fmt.Errorf("lost HDR transfer %s", want.Transfer)
			}
		}
		if want.Type == "audio" && (got.Channels != want.Channels || want.SampleRate != "" && got.SampleRate != want.SampleRate) {
			return fmt.Errorf("audio channels or sample rate changed for #%d", want.Index)
		}
	}
	for _, extra := range remaining {
		if extra.Type != "data" {
			return fmt.Errorf("unexpected %s stream #%d", extra.Type, extra.Index)
		}
	}
	return nil
}
