package export

import (
	"fmt"
	"math"
	"strings"

	"nabe/internal/filesystem"
	"nabe/internal/media"
)

type Settings struct {
	Encoding Encoding `toml:"encoding"`
	Export   Options  `toml:"export"`
	Danmaku  Danmaku  `toml:"danmaku"`
}

type Encoding struct {
	Codec                       media.VideoCodec `toml:"codec"`
	CQ                          int              `toml:"cq"`
	Preset                      string           `toml:"preset"`
	Audio                       string           `toml:"audio"`
	AllowDropUnsupportedStreams bool             `toml:"allow_drop_unsupported_streams"`
}

type Danmaku struct {
	Enabled         bool    `toml:"enabled"`
	FontFile        string  `toml:"font_file"`
	FontName        string  `toml:"font_name"`
	FontSize        int     `toml:"font_size"`
	ReferenceHeight int     `toml:"font_reference_height"`
	Opacity         float64 `toml:"opacity"`
	DisplayArea     float64 `toml:"display_area"`
	ScrollArea      float64 `toml:"scroll_area"`
	Outline         float64 `toml:"outline"`
	Shadow          float64 `toml:"shadow"`
	ScrollSeconds   float64 `toml:"scroll_seconds"`
}

func (s Settings) Validate() error {
	e := s.Encoding
	if !e.Codec.Valid() {
		return fmt.Errorf("encoding.codec must be av1, hevc or h264: %q", e.Codec)
	}
	limit := 51
	if e.Codec == media.AV1 {
		limit = 63
	}
	if e.CQ < 0 || e.CQ > limit {
		return fmt.Errorf("encoding.cq must be 0..%d for %s", limit, e.Codec)
	}
	if e.Preset != "default" && (len(e.Preset) != 2 || e.Preset[0] != 'p' || e.Preset[1] < '1' || e.Preset[1] > '7') {
		return fmt.Errorf("encoding.preset must be default or p1..p7")
	}
	if e.Audio != "copy" && e.Audio != "aac" {
		return fmt.Errorf("encoding.audio must be copy or aac")
	}
	d := s.Danmaku
	if d.FontFile != "" {
		if err := filesystem.ValidateAbsolutePath(d.FontFile); err != nil {
			return fmt.Errorf("danmaku.font_file: %w", err)
		}
	}
	if strings.TrimSpace(d.FontName) == "" || strings.ContainsAny(d.FontName, "\x00\r\n,") {
		return fmt.Errorf("invalid danmaku.font_name")
	}
	if d.FontSize < 1 || d.FontSize > 10000 {
		return fmt.Errorf("invalid danmaku.font_size")
	}
	if d.ReferenceHeight < 1 || d.ReferenceHeight > 100000 {
		return fmt.Errorf("invalid danmaku.font_reference_height")
	}
	for _, number := range []struct {
		key        string
		value, max float64
	}{
		{"opacity", d.Opacity, 255}, {"display_area", d.DisplayArea, 1}, {"scroll_area", d.ScrollArea, 1},
		{"outline", d.Outline, math.MaxFloat64}, {"shadow", d.Shadow, math.MaxFloat64}, {"scroll_seconds", d.ScrollSeconds, math.MaxFloat64},
	} {
		if math.IsNaN(number.value) || number.value < 0 || number.value > number.max || number.key == "scroll_seconds" && number.value == 0 {
			return fmt.Errorf("invalid danmaku.%s", number.key)
		}
	}
	return s.Export.Validate()
}
