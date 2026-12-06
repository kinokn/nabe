package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultAndCustomConfigPaths(t *testing.T) {
	layout := Layout(t.TempDir())
	if _, err := layout.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := CreateDefault(layout.Config()); err != nil {
		t.Fatal(err)
	}
	c, err := Load(string(layout), layout.Config())
	if err != nil || c.Source != layout.Path("input") || c.Tools != layout.Tools() || c.DatabaseFile != layout.Database() {
		t.Fatalf("default settings: %+v, %v", c, err)
	}
	custom := "source_dir = 'recordings' # comment\noutput_dir = 'encoded'\nfont_file = 'fonts/custom.ttf'\n"
	if err := os.WriteFile(layout.Config(), []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CreateDefault(layout.Config()); err != nil {
		t.Fatal(err)
	}
	c, err = Load(string(layout), layout.Config())
	if err != nil || c.Source != layout.Path("recordings") || c.FontFile != layout.Path("fonts/custom.ttf") {
		t.Fatalf("personal settings: %+v, %v", c, err)
	}
}

func TestLegacyImportPreservesSettings(t *testing.T) {
	old := Layout(t.TempDir())
	path := old.Path("nabe.conf")
	legacy := `source_dir='录制'
scan_dir="$source_dir/直播间"
output_dir='output'
tool_dir="$base/bin"
font_file='assets/my font.ttf'
font_name='My Font'
scroll_seconds=8.5
`
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	layout := Layout(t.TempDir())
	if _, err := layout.Prepare(); err != nil {
		t.Fatal(err)
	}
	data, db, err := LegacyTOML(string(layout), path)
	if err != nil {
		t.Fatal(err)
	}
	if db != filepath.Join(old.Tools(), "nabe.sqlite3") {
		t.Fatal(db)
	}
	if err := CreateFile(layout.Config(), data); err != nil {
		t.Fatal(err)
	}
	c, err := Load(string(layout), layout.Config())
	if err != nil || c.Initial != old.Path("录制/直播间") || c.Output != old.Path("output") ||
		c.FontFile != old.Path("assets/my font.ttf") || c.FontName != "My Font" || c.ScrollSeconds != "8.5" ||
		c.Tools != layout.Tools() || c.DatabaseFile != layout.Database() {
		t.Fatalf("migrated settings: %+v, %v", c, err)
	}
	if strings.Contains(string(data), "$source_dir") {
		t.Fatal("legacy interpolation was not resolved")
	}
}
