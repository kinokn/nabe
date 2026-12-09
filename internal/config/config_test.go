package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"nabe/internal/export"
)

func TestWorkingDirectoriesConfiguration(t *testing.T) {
	layout := Layout(t.TempDir())
	if _, err := layout.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := CreateDefault(layout.Config()); err != nil {
		t.Fatal(err)
	}
	c, err := Load(string(layout), layout.Config())
	if err != nil || len(c.WorkingDirs) != 0 || c.Tools != layout.Tools() || c.DatabaseFile != layout.Database() {
		t.Fatalf("default settings: %+v, %v", c, err)
	}

	path := filepath.Join(t.TempDir(), "nabe.toml")
	data := "# scan directories\n'working_dirs' = [\n  '素材]',\n  'gone', # bracket ] in a comment\n] # keep this\nffprobe_path = 'tools/ffprobe'\ndatabase_file = 'data/index.db'\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(string(layout), path)
	if err != nil || !slices.Equal(c.WorkingDirs, []string{layout.Path("素材]"), layout.Path("gone")}) ||
		c.FFprobePath != layout.Path("tools/ffprobe") ||
		c.DatabaseFile != layout.Path("data/index.db") {
		t.Fatalf("explicit configuration: %+v, %v", c, err)
	}
	next := c
	next.Language = "zh"
	if err := Save(path, c, next); err != nil {
		t.Fatal(err)
	}
	next.WorkingDirs = []string{c.WorkingDirs[1], layout.Path("other"), c.WorkingDirs[0]}
	if err := Save(path, c, next); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(string(layout), path)
	if err != nil || !reflect.DeepEqual(saved, next) {
		t.Fatalf("saved settings: %+v, %v", saved, err)
	}
	stale := next
	stale.WorkingDirs = []string{layout.Path("changed")}
	if err := Save(path, c, stale); err == nil ||
		!strings.Contains(err.Error(), "working_dirs changed on disk") {
		t.Fatalf("accepted stale change: %v", err)
	}
	next.WorkingDirs = nil
	if err := Save(path, saved, next); err != nil {
		t.Fatal(err)
	}
	if empty, err := Load(string(layout), path); err != nil || len(empty.WorkingDirs) != 0 {
		t.Fatalf("could not persist an empty workspace: %+v, %v", empty, err)
	}
}

func TestConfigRejectsOldFieldsAndInvalidTypes(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	for _, input := range []string{
		"source_dir = 'input'",
		"output_dir = 'output'",
		"working_dir = 'input'",
		"working_dirs = 'input'",
		"working_dirs = ['']",
		"minimum_age = 86400",
		"language = 'invalid'",
		"target_codec = 'vp9'",
		"[input_filter]\ninclude = ['*[']",
		"[input_filter]\nexclude = ['sub/*.mp4']",
		"[input_filter]\ncodec = ['h.265']",
		"[export]\nstructure = 'nested'",
		"[export]\nname = '{input}.mp4'",
		"[export]\nname = 'movie.mkv'",
		"[export]\nadd_to_workspace = 'false'",
	} {
		if err := os.WriteFile(path, []byte(input+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(base, path); err == nil {
			t.Errorf("accepted invalid setting %q", input)
		}
	}
}

func TestWorkingDirectoryOverlap(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "media", "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "media"), filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "media", "child"), filepath.Join(base, "child-alias")); err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{
		"['media', './media/']",
		"['media/child', 'media']",
		"['media', 'alias']",
		"['media', 'child-alias']",
		"['media', 'alias/child']",
		"['offline', 'offline/child']",
	} {
		_, err := decode(base, "test config", []byte("working_dirs = "+list))
		if err == nil || !strings.Contains(err.Error(), "overlapping working directories") {
			t.Errorf("working_dirs = %s: %v", list, err)
		}
	}
	if c, err := decode(base, "test config", []byte("working_dirs = ['media', 'media-other']")); err != nil || len(c.WorkingDirs) != 2 {
		t.Fatalf("distinct directories rejected: %+v, %v", c, err)
	}
}

func TestExportSettingsSaveMergesExternalChanges(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0640); err != nil {
			t.Fatal(err)
		}
	}
	load := func() Settings {
		t.Helper()
		c, err := Load(base, path)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	write("ffmpeg_path = 'tools/ffmpeg'\n")
	before := load()
	if before.TargetCodec != export.AV1 || before.Export.Name != export.DefaultTemplate ||
		before.Export.Structure != export.Preserve || !before.Export.AddToWorkspace {
		t.Fatalf("export defaults: %+v", before)
	}
	next := before
	next.TargetCodec = export.HEVC
	next.Export.Directory = filepath.Join(base, "成片")
	next.Export.Name = "{filename}.{codec}.mp4"
	next.Export.AddToWorkspace = false
	next.InputFilter.Include = []string{"*.FLV"}
	write("ffmpeg_path = 'external/ffmpeg'\ntheme_file = 'dark.json'\n[input_filter]\nexclude = ['*.small.mp4']\n[export]\nstructure = 'flat'\n")
	if err := Save(path, before, next); err != nil {
		t.Fatal(err)
	}
	current := load()
	if current.TargetCodec != export.HEVC || current.Export.Directory != next.Export.Directory ||
		current.Export.Name != next.Export.Name || current.Export.AddToWorkspace || current.Export.Structure != export.Flat ||
		current.FFmpegPath != filepath.Join(base, "external", "ffmpeg") || current.ThemeFile != filepath.Join(base, "dark.json") ||
		!slices.Equal(current.InputFilter.Include, next.InputFilter.Include) ||
		!slices.Equal(current.InputFilter.Exclude, []string{"*.small.mp4"}) {
		t.Fatalf("saved settings: %+v", current)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("configuration permissions changed: %v, %v", info, err)
	}
	stale := before
	stale.Export.Name = "other.mp4"
	if err := Save(path, before, stale); err == nil || !strings.Contains(err.Error(), "export.name changed on disk") {
		t.Fatalf("accepted stale template edit: %v", err)
	}
	invalid := current
	invalid.Export.Name = "../movie.mp4"
	if err := Save(path, current, invalid); err == nil || !reflect.DeepEqual(load(), current) {
		t.Fatalf("invalid save changed current settings: %v", err)
	}
}
