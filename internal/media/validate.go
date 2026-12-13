package media

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Codec is the required output codec. A dropped stream has only a reason.
type Mapping struct {
	Index      int
	Codec      string
	DropReason string `json:",omitempty"`
}

// Reject formats for which automatic pixel negotiation or the ASS filter
// could silently lose color information.
func (s Stream) CheckVideo(overlay bool) error {
	if s.Width <= 0 || s.Height <= 0 {
		return fmt.Errorf("unknown video dimensions")
	}
	switch s.PixelFormat {
	case "yuv420p", "yuvj420p", "yuv420p10le":
	default:
		return fmt.Errorf("unsupported pixel format %q", s.PixelFormat)
	}
	if s.FieldOrder != "" && s.FieldOrder != "unknown" && s.FieldOrder != "progressive" {
		return fmt.Errorf("unsupported field order %s", s.FieldOrder)
	}
	hdr := s.Transfer == "smpte2084" || s.Transfer == "arib-std-b67"
	if hdr && (s.PixelFormat != "yuv420p10le" || s.Primaries == "" || s.Space == "") {
		return fmt.Errorf("incomplete HDR video properties")
	}
	if overlay && (hdr || s.PixelFormat == "yuv420p10le") {
		return fmt.Errorf("cannot safely render danmaku on HDR or 10-bit video")
	}
	for _, data := range s.SideData {
		switch data.Type {
		case "Display Matrix":
			if !data.simpleRotation() {
				return fmt.Errorf("unsupported display transform for this task")
			}
		case "CPB properties":
		default:
			return fmt.Errorf("cannot guarantee preservation of video side data: %s", data.Type)
		}
	}
	return nil
}

func (m Info) CheckOutput(source Info, mappings []Mapping, container string, processed float64) error {
	format := container
	if format == "mkv" {
		format = "matroska"
	}
	if !slices.Contains(strings.Split(m.Format.Name, ","), format) {
		return fmt.Errorf("expected %s, got %s", container, m.Format.Name)
	}
	if format == "mp4" && strings.TrimSpace(m.Format.Tags.Brand) == "qt" {
		return fmt.Errorf("expected MP4, got QuickTime")
	}
	duration, actual := source.Duration(), m.Duration()
	// With no source duration, require the muxed duration to agree with
	// FFmpeg's last output timestamp. This is not a source length estimate.
	if duration == 0 {
		duration = processed
	}
	tolerance := max(0.25, min(2, duration*0.005))
	if actual == 0 || duration <= 0 || math.Abs(duration-actual) > tolerance {
		return fmt.Errorf("output duration %.3fs differs from original %.3fs", actual, duration)
	}
	if len(m.Chapters) != len(source.Chapters) {
		return fmt.Errorf("chapter count changed")
	}
	for i, c := range source.Chapters {
		got := m.Chapters[i]
		if c.Tags.Title != "" && c.Tags.Title != got.Tags.Title || !closeTime(c.Start, got.Start) || !closeTime(c.End, got.End) {
			return fmt.Errorf("chapter %d changed", i)
		}
	}
	// Compare in order within each kind. Containers may put covers last or
	// synthesize a text data track to store MP4 chapters.
	remaining := slices.Clone(m.Streams)
	for i, plan := range mappings {
		if plan.DropReason != "" {
			continue
		}
		want := source.Streams[i]
		j := slices.IndexFunc(remaining, func(got Stream) bool { return got.Type == want.Type && got.IsVideo() == want.IsVideo() })
		if j < 0 {
			return fmt.Errorf("missing %s stream #%d", want.Type, want.Index)
		}
		got := remaining[j]
		remaining = slices.Delete(remaining, j, j+1)
		if got.Codec != plan.Codec {
			return fmt.Errorf("stream #%d: expected %s, got %s", want.Index, plan.Codec, got.Codec)
		}
		if want.IsVideo() {
			if err := got.checkPicture(want); err != nil {
				return err
			}
		}
		if want.Type == "audio" && (got.Channels != want.Channels || want.SampleRate != "" && got.SampleRate != want.SampleRate) {
			return fmt.Errorf("audio channels or sample rate changed for #%d", want.Index)
		}
		if want.Type == "attachment" && (want.Tags.Filename != got.Tags.Filename || want.Tags.Mimetype != got.Tags.Mimetype) {
			return fmt.Errorf("attachment metadata changed for #%d", want.Index)
		}
		if lang := want.Tags.Language; lang != "" && lang != "und" && lang != got.Tags.Language {
			return fmt.Errorf("language changed for stream #%d", want.Index)
		}
		if want.Tags.Title != "" && want.Tags.Title != got.Tags.Title && (container != "mp4" || got.Tags.Handler != want.Tags.Title) {
			return fmt.Errorf("title changed for stream #%d", want.Index)
		}
		for key, value := range want.Disposition {
			if value != 0 && got.Disposition[key] != value {
				return fmt.Errorf("lost %s disposition for stream #%d", key, want.Index)
			}
		}
	}
	if len(remaining) == 1 && container == "mp4" && len(m.Chapters) > 0 && remaining[0].Type == "data" && remaining[0].Codec == "bin_data" {
		return nil
	}
	if len(remaining) != 0 {
		return fmt.Errorf("unexpected output streams: %d", len(remaining))
	}
	return nil
}

func closeTime(a, b string) bool {
	x, err := strconv.ParseFloat(a, 64)
	y, err2 := strconv.ParseFloat(b, 64)
	return err == nil && err2 == nil && math.Abs(x-y) <= 0.25
}

func (s Stream) checkPicture(want Stream) error {
	if err := s.CheckVideo(false); err != nil {
		return err
	}
	width, height, aspect := want.Display()
	if displayMatrix(s).Rotation != 0 || s.Width != width || s.Height != height || pixelAspect(s) != aspect {
		return fmt.Errorf("video dimensions or aspect ratio changed")
	}
	if (s.PixelFormat == "yuv420p10le") != (want.PixelFormat == "yuv420p10le") {
		return fmt.Errorf("video bit depth changed")
	}
	if want.Range != "" && want.Range != s.Range ||
		want.PixelFormat == "yuvj420p" && s.PixelFormat != "yuvj420p" && s.Range != "pc" ||
		want.Space != "" && want.Space != s.Space ||
		want.Transfer != "" && want.Transfer != s.Transfer ||
		want.Primaries != "" && want.Primaries != s.Primaries {
		return fmt.Errorf("video color properties changed")
	}
	// Average rates can shift slightly with timestamp rounding, especially
	// for short clips. Catch clear cadence changes without assuming CFR.
	if fps := frameRate(want.FPS); fps > 0 {
		if actual := frameRate(s.FPS); math.Abs(actual-fps) > fps*0.02 {
			return fmt.Errorf("video frame rate changed from %s to %s", want.FPS, s.FPS)
		}
	}

	return nil
}

// The locked FFmpeg drops rotation metadata during transcoding with
// -noautorotate. Accept only pure quarter turns, let it orient the pixels,
// then verify the displayed geometry and absence of a second rotation.
func (d SideData) simpleRotation() bool {
	var a, b, c, e int
	n, err := fmt.Sscanf(strings.TrimSpace(d.Matrix), "00000000: %d %d 0\n00000001: %d %d 0\n00000002: 0 0 1073741824", &a, &b, &c, &e)
	if err != nil || n != 4 || a != e || b != -c {
		return false
	}
	switch d.Rotation {
	case 0:
		return a == 65536 && b == 0
	case 90:
		return a == 0 && b == -65536
	case -90:
		return a == 0 && b == 65536
	case 180, -180:
		return a == -65536 && b == 0
	}
	return false
}

func (s Stream) Display() (width, height int, aspect string) {
	aspect = pixelAspect(s)
	if rotation := displayMatrix(s).Rotation; rotation == 90 || rotation == -90 {
		x, y, _ := strings.Cut(aspect, ":")
		return s.Height, s.Width, y + ":" + x
	}
	return s.Width, s.Height, aspect
}

func pixelAspect(s Stream) string {
	switch s.Aspect {
	case "", "N/A", "0:1":
		return "1:1"
	}
	return s.Aspect
}

func displayMatrix(s Stream) SideData {
	for _, d := range s.SideData {
		if d.Type == "Display Matrix" {
			return d
		}
	}
	return SideData{}
}

func frameRate(rate string) float64 {
	n, d, _ := strings.Cut(rate, "/")
	a, _ := strconv.Atoi(n)
	b, _ := strconv.Atoi(d)
	if a <= 0 || b <= 0 {
		return 0
	}
	return float64(a) / float64(b)
}
