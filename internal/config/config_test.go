package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkingDirectoryConfiguration(t *testing.T) {
	layout := Layout(t.TempDir())
	if _, err := layout.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := CreateDefault(layout.Config()); err != nil {
		t.Fatal(err)
	}
	c, err := Load(string(layout), layout.Config())
	if err != nil || c.WorkingDir != "" || c.Tools != layout.Tools() || c.DatabaseFile != layout.Database() {
		t.Fatalf("default settings: %+v, %v", c, err)
	}

	path := filepath.Join(t.TempDir(), "nabe.toml")
	data := "# scan directory\nworking_dir = '素材' # keep this\nffprobe_path = 'tools/ffprobe'\ndatabase_file = 'data/index.db'\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(string(layout), path)
	if err != nil || c.WorkingDir != layout.Path("素材") || c.FFprobePath != layout.Path("tools/ffprobe") ||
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
	next.WorkingDir = layout.Path("other")
	if err := Save(path, c, next); err != nil {
		t.Fatal(err)
	}
	saved, err := Load(string(layout), path)
	if err != nil || saved != next {
		t.Fatalf("saved settings: %+v, %v", saved, err)
	}
}

func TestConfigRejectsOldFieldsAndInvalidTypes(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	for _, input := range []string{
		"source_dir = 'input'",
		"output_dir = 'output'",
		"working_dir = true",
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
