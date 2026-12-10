package config

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"nabe/configs"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"

	"github.com/pelletier/go-toml/v2"
)

type Settings struct {
	WorkingDirs        []string `toml:"working_dirs"`
	Tools              string   `toml:"tool_dir"`
	FFmpegPath         string   `toml:"ffmpeg_path"`
	FFprobePath        string   `toml:"ffprobe_path"`
	DanmakuFactoryPath string   `toml:"danmaku_factory_path"`
	DatabaseFile       string   `toml:"database_file"`
	Language           string   `toml:"language"`
	ThemeFile          string   `toml:"theme_file"`

	InputFilter export.InputFilter `toml:"input_filter"`
	TargetCodec media.VideoCodec   `toml:"target_codec"`
	Export      ExportSettings     `toml:"export"`

	Base    string `toml:"-"`
	path    string
	version [sha256.Size]byte
}

type ExportSettings struct {
	export.Settings
	AddToWorkspace bool `toml:"add_to_workspace"`
}

func Load(base, path string) (Settings, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Settings{}, err
	}
	// Read through a link if supplied, but keep the original path for Save
	// so a link never becomes authority to replace its destination.
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return Settings{}, err
	}
	if _, err := filesystem.Regular(resolved); err != nil {
		return Settings{}, err
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return Settings{}, err
	}
	c, err := decode(base, path, data)
	c.path, c.version = path, sha256.Sum256(data)
	return c, err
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
	for i, dir := range c.WorkingDirs {
		if dir == "" {
			return c, fmt.Errorf("%s: working_dirs contains an empty path", path)
		}
		absolute, err := filepath.Abs(layout.Path(dir))
		if err != nil {
			return c, err
		}
		c.WorkingDirs[i] = absolute
	}
	if err := filesystem.CheckDistinctDirectories(c.WorkingDirs); err != nil {
		return c, fmt.Errorf("%s: working_dirs: %w", path, err)
	}
	for _, value := range []*string{&c.Tools, &c.FFmpegPath, &c.FFprobePath,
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
	if c.Export.Directory != "" {
		if filepath.VolumeName(c.Export.Directory) != "" && !filepath.IsAbs(c.Export.Directory) {
			return c, fmt.Errorf("%s: export.directory must not be drive-relative", path)
		}
		absolute, err := filepath.Abs(layout.Path(c.Export.Directory))
		if err != nil {
			return c, fmt.Errorf("%s: export.directory: %w", path, err)
		}
		c.Export.Directory = absolute
	}
	if _, err := c.InputFilter.Compile(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.ExportOptions().Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c Settings) Layout() Layout { return Layout(c.Base) }

func (c Settings) ToolOverrides() map[string]string {
	return map[string]string{"ffmpeg": c.FFmpegPath, "ffprobe": c.FFprobePath, "DanmakuFactory": c.DanmakuFactoryPath}
}

func (c Settings) ExportOptions() export.Options {
	return export.Options{Settings: c.Export.Settings, Codec: c.TargetCodec}
}
