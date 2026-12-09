package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"nabe/internal/export"
	"nabe/internal/media"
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
}

func TestConfigRejectsOldFieldsAndInvalidTypes(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	for _, input := range []string{
		"source_dir = 'input'",
		"working_dirs = 'input'",
		"working_dirs = ['']",
		"language = 'invalid'",
		"target_codec = 'vp9'",
		"[input_filter]\ninclude = ['*[']",
		"[export]\nstructure = 'nested'",
		"[export]\nname = '{input}.mp4'",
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

func TestSaveConfiguration(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	if err := os.WriteFile(path, []byte("ffmpeg_path = 'tools/ffmpeg'\n"), 0640); err != nil {
		t.Fatal(err)
	}
	before, err := Load(base, path)
	if err != nil {
		t.Fatal(err)
	}
	if before.TargetCodec != media.AV1 || before.Export.Name != export.DefaultTemplate ||
		before.Export.Structure != export.Preserve || !before.Export.AddToWorkspace {
		t.Fatalf("export defaults: %+v", before)
	}

	dir := filepath.Join(base, "media")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	next := before
	next.WorkingDirs = []string{"media"}
	next.Language = "zh"
	next.Export.Name = "{filename}.{codec}.mp4"
	next.Export.AddToWorkspace = false
	saved, err := Save(before, next)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved.WorkingDirs, []string{dir}) || saved.Language != next.Language ||
		saved.Export.Name != next.Export.Name || saved.Export.AddToWorkspace || saved.FFmpegPath != before.FFmpegPath {
		t.Fatalf("saved settings: %+v", saved)
	}
	if onDisk, err := Load(base, path); err != nil || !reflect.DeepEqual(onDisk, saved) {
		t.Fatalf("configuration on disk differs from save result: %+v, %v", onDisk, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("configuration permissions changed: %v, %v", info, err)
	}

	invalid := saved
	invalid.Export.Name = "../movie.mp4"
	if _, err := Save(saved, invalid); err == nil {
		t.Fatal("accepted an invalid template")
	}
	if onDisk, err := Load(base, path); err != nil || !reflect.DeepEqual(onDisk, saved) {
		t.Fatalf("invalid save changed configuration: %+v, %v", onDisk, err)
	}

	next = saved
	next.WorkingDirs = nil
	if empty, err := Save(saved, next); err != nil || len(empty.WorkingDirs) != 0 {
		t.Fatalf("could not persist an empty workspace: %+v, %v", empty, err)
	}
}

func TestSaveRejectsExternalChanges(t *testing.T) {
	for _, change := range []struct {
		name, content string
		replace       bool
	}{
		{name: "unrelated setting", content: "ffmpeg_path = 'external/ffmpeg'\n"},
		{name: "format only", content: "language = 'en' # keep this comment\n"},
		{name: "invalid TOML", content: "language = ["},
		{name: "same content with new identity", content: "language = 'en'\n", replace: true},
	} {
		t.Run(change.name, func(t *testing.T) {
			base := t.TempDir()
			path := filepath.Join(base, "nabe.toml")
			if err := os.WriteFile(path, []byte("language = 'en'\n"), 0600); err != nil {
				t.Fatal(err)
			}
			before, err := Load(base, path)
			if err != nil {
				t.Fatal(err)
			}
			edited := path
			if change.replace {
				edited = filepath.Join(base, "replacement.toml")
			}
			if err := os.WriteFile(edited, []byte(change.content), 0600); err != nil {
				t.Fatal(err)
			}
			if change.replace {
				if err := os.Rename(edited, path); err != nil {
					t.Fatal(err)
				}
			}
			next := before
			next.Language = "zh"
			if _, err := Save(before, next); err == nil || !strings.Contains(err.Error(), "reload or restart") {
				t.Fatalf("expected reload or restart after external edit, got %v", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != change.content {
				t.Fatalf("external configuration changed: %q, %v", data, err)
			}
		})
	}
}

func TestLinkedConfigCanBeReadButCannotBeReplaced(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	alias := filepath.Join(base, "linked.toml")
	const contents = "language = 'en'\n"
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	before, err := Load(base, alias)
	if err != nil {
		t.Fatal(err)
	}
	next := before
	next.Language = "zh"
	if _, err := Save(before, next); err == nil {
		t.Fatal("saving through a symbolic link should be refused")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != contents {
		t.Fatalf("linked configuration was changed: %q, %v", data, err)
	}
	if target, err := os.Readlink(alias); err != nil || target != path {
		t.Fatalf("configuration link was changed: %q, %v", target, err)
	}
}
