package config

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"nabe/configs"
	"nabe/internal/deps"
	"nabe/internal/filesystem"

	"github.com/pelletier/go-toml/v2"
)

type Settings struct {
	Source             string          `toml:"source_dir"`
	Output             string          `toml:"output_dir"`
	Tools              string          `toml:"tool_dir"`
	FFmpegPath         string          `toml:"ffmpeg_path"`
	FFprobePath        string          `toml:"ffprobe_path"`
	DanmakuFactoryPath string          `toml:"danmaku_factory_path"`
	DatabaseFile       string          `toml:"database_file"`
	Language           string          `toml:"language"`
	ThemeFile          string          `toml:"theme_file"`
	FontFile           string          `toml:"font_file"`
	FontName           string          `toml:"font_name"`
	FontSize           int             `toml:"font_size"`
	ReferenceHeight    int             `toml:"font_reference_height"`
	Opacity            float64         `toml:"opacity"`
	DisplayArea        float64         `toml:"display_area"`
	ScrollArea         float64         `toml:"scroll_area"`
	Outline            float64         `toml:"outline"`
	Shadow             float64         `toml:"shadow"`
	ScrollSeconds      float64         `toml:"scroll_seconds"`
	MinimumAgeSeconds  int64           `toml:"minimum_age"`
	Codec              deps.VideoCodec `toml:"codec"`
	Quality            int             `toml:"quality"`
	Danmaku            bool            `toml:"danmaku"`
	OverwriteOutput    bool            `toml:"overwrite_output"`

	Base          string            `toml:"-"`
	ResolvedTools map[string]string `toml:"-"`
}

func Load(base, path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Settings{}, err
	}
	return decode(base, path, data)
}

func decode(base, path string, data []byte) (Settings, error) {
	var c Settings
	if err := toml.Unmarshal([]byte(configs.Example), &c); err != nil {
		return c, fmt.Errorf("invalid embedded configuration: %w", err)
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	c.Base = base
	layout := c.Layout()
	for _, value := range []*string{&c.Source, &c.Output, &c.Tools, &c.FFmpegPath, &c.FFprobePath, &c.DanmakuFactoryPath,
		&c.DatabaseFile, &c.ThemeFile, &c.FontFile} {
		*value = layout.Path(*value)
		if *value != "" {
			*value = filepath.Clean(*value)
		}
	}
	if c.Output == "" {
		c.Output = c.Source
	}
	if c.DatabaseFile == "" {
		c.DatabaseFile = layout.Database()
	}
	if err := c.validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c Settings) validate() error {
	if c.Tools == "" {
		return fmt.Errorf("tool_dir is required")
	}
	if c.Source != "" {
		if err := c.Paths().Validate(); err != nil {
			return err
		}
	}
	if c.Codec.Encoder() == "" || c.Quality < 1 || c.Quality > MaxQuality(c.Codec) {
		return fmt.Errorf("invalid codec or quality")
	}
	if c.Language != "en" && c.Language != "zh" {
		return fmt.Errorf("language must be en or zh")
	}
	if c.FontSize < 1 || c.FontSize > 10000 {
		return fmt.Errorf("invalid font_size")
	}
	if c.ReferenceHeight < 1 || c.ReferenceHeight > 100000 {
		return fmt.Errorf("invalid font_reference_height")
	}
	if c.MinimumAgeSeconds < 0 || c.MinimumAgeSeconds > math.MaxInt64/int64(time.Second) {
		return fmt.Errorf("invalid minimum_age")
	}
	for _, number := range []struct {
		key        string
		value, max float64
	}{
		{"opacity", c.Opacity, 255},
		{"display_area", c.DisplayArea, 1},
		{"scroll_area", c.ScrollArea, 1},
		{"outline", c.Outline, math.MaxFloat64},
		{"shadow", c.Shadow, math.MaxFloat64},
		{"scroll_seconds", c.ScrollSeconds, math.MaxFloat64},
	} {
		if math.IsNaN(number.value) || number.value < 0 || number.value > number.max || (number.key == "scroll_seconds" && number.value == 0) {
			return fmt.Errorf("invalid %s", number.key)
		}
	}
	return nil
}

func (c Settings) Paths() filesystem.Mapping {
	return filesystem.Mapping{Source: c.Source, Output: c.Output}
}

func (c Settings) OutputPath(source string) (string, error) {
	return c.Paths().OutputPath(source)
}

func (c Settings) Layout() Layout { return Layout(c.Base) }

func (c Settings) MinimumAge() time.Duration {
	return time.Duration(c.MinimumAgeSeconds) * time.Second
}

func (c Settings) ToolOverrides() map[string]string {
	return map[string]string{"ffmpeg": c.FFmpegPath, "ffprobe": c.FFprobePath, "DanmakuFactory": c.DanmakuFactoryPath}
}

func (c Settings) Tool(name string) string {
	return c.ResolvedTools[name]
}

func MaxQuality(codec deps.VideoCodec) int {
	if codec == deps.AV1 {
		return 63
	}
	return 51
}
