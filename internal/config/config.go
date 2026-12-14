package config

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"nabe/configs"
	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"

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

	Filter   workspace.Rules     `toml:"filter"`
	Links    workspace.Overrides `toml:"links"`
	Encoding export.Encoding     `toml:"encoding"`
	Danmaku  export.Danmaku      `toml:"danmaku"`
	Export   struct {
		export.Options
		AddToWorkspace bool `toml:"add_to_workspace"`
	} `toml:"export"`

	Base    string `toml:"-"`
	path    string
	version [sha256.Size]byte
}

// Registering a directory is a workspace preference, outside the media plan.
func (c Settings) MediaSettings() export.Settings {
	return export.Settings{Encoding: c.Encoding, Export: c.Export.Options, Danmaku: c.Danmaku}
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
	c.Filter.Extensions = slices.Clone(media.Extensions)
	if err := toml.Unmarshal([]byte(configs.Example), &c); err != nil {
		return c, fmt.Errorf("invalid embedded configuration: %w", err)
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&c); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	c.Base = base
	layout := Layout(base)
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
		&c.DanmakuFactoryPath, &c.DatabaseFile, &c.ThemeFile, &c.Danmaku.FontFile} {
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
	if _, err := c.Filter.Compile(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.Links.Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.MediaSettings().Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}
