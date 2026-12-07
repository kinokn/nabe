package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"nabe/configs"

	"github.com/pelletier/go-toml/v2"
)

type Settings struct {
	WorkingDir         string `toml:"working_dir"`
	Tools              string `toml:"tool_dir"`
	FFmpegPath         string `toml:"ffmpeg_path"`
	FFprobePath        string `toml:"ffprobe_path"`
	DanmakuFactoryPath string `toml:"danmaku_factory_path"`
	DatabaseFile       string `toml:"database_file"`
	Language           string `toml:"language"`
	ThemeFile          string `toml:"theme_file"`

	Base string `toml:"-"`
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
	for _, value := range []*string{&c.WorkingDir, &c.Tools, &c.FFmpegPath, &c.FFprobePath,
		&c.DanmakuFactoryPath, &c.DatabaseFile, &c.ThemeFile} {
		*value = layout.Path(*value)
		if *value != "" {
			*value = filepath.Clean(*value)
		}
	}
	if c.DatabaseFile == "" {
		c.DatabaseFile = layout.Database()
	}
	if c.Tools == "" {
		return c, fmt.Errorf("%s: tool_dir is required", path)
	}
	if c.Language != "en" && c.Language != "zh" {
		return c, fmt.Errorf("%s: language must be en or zh", path)
	}
	return c, nil
}

func (c Settings) Layout() Layout { return Layout(c.Base) }

func (c Settings) ToolOverrides() map[string]string {
	return map[string]string{"ffmpeg": c.FFmpegPath, "ffprobe": c.FFprobePath, "DanmakuFactory": c.DanmakuFactoryPath}
}
