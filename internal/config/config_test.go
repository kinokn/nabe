package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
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
	updated, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(updated), data) {
		t.Fatalf("unchanged config lines were rewritten: %q, %v", updated, err)
	}
	next.WorkingDirs = []string{c.WorkingDirs[1], layout.Path("other"), c.WorkingDirs[0]}
	if err := Save(path, c, next); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(string(layout), path)
	if err != nil || !reflect.DeepEqual(saved, next) {
		t.Fatalf("saved settings: %+v, %v", saved, err)
	}
	updated, err = os.ReadFile(path)
	if err != nil || !strings.Contains(string(updated), "] # keep this\nffprobe_path = 'tools/ffprobe'") {
		t.Fatalf("adjacent config was rewritten: %q, %v", updated, err)
	}
	if err := Save(path, c, Settings{WorkingDirs: []string{layout.Path("changed")}, Language: "zh"}); err == nil ||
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
