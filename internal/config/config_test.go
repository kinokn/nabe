package config

import (
	"os"
	"path/filepath"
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
	if err != nil || c.Source != layout.Path("input") || c.Output != c.Source || c.Tools != layout.Tools() || c.DatabaseFile != layout.Database() || c.OverwriteOutput {
		t.Fatalf("default settings: %+v, %v", c, err)
	}
	custom := "source_dir = 'recordings' # comment\noutput_dir = 'encoded'\nfont_file = 'fonts/custom.ttf'\noverwrite_output = true\n"
	if err := os.WriteFile(layout.Config(), []byte(custom), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CreateDefault(layout.Config()); err != nil {
		t.Fatal(err)
	}
	c, err = Load(string(layout), layout.Config())
	if err != nil || c.Source != layout.Path("recordings") || c.FontFile != layout.Path("fonts/custom.ttf") || !c.OverwriteOutput {
		t.Fatalf("personal settings: %+v, %v", c, err)
	}
}

func TestExplicitConfigUsesApplicationPaths(t *testing.T) {
	layout := Layout(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	data := `source_dir = '录制'
output_dir = 'output'
tool_dir = 'tools'
font_file = 'assets/my font.ttf'
font_name = 'My Font'
scroll_seconds = 8.5
database_file = 'data/custom.db'
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(string(layout), path)
	if err != nil || c.Source != layout.Path("录制") || c.Output != layout.Path("output") ||
		c.FontFile != layout.Path("assets/my font.ttf") || c.FontName != "My Font" || c.ScrollSeconds != 8.5 ||
		c.Tools != layout.Path("tools") || c.DatabaseFile != layout.Path("data/custom.db") {
		t.Fatalf("explicit configuration: %+v, %v", c, err)
	}
}

func TestOutputPathKeepsSourceRelativeDirectories(t *testing.T) {
	base := t.TempDir()
	c := Settings{Source: filepath.Join(base, "input"), Output: filepath.Join(base, "output")}
	subtree := filepath.Join(c.Source, "房间", "直播")
	directory, err := c.Paths().ScanDirectory(subtree)
	if err != nil || directory != subtree {
		t.Fatalf("unexpected subtree: %q, %v", directory, err)
	}
	out, err := c.OutputPath(filepath.Join(subtree, "recording.FLV"))
	if want := filepath.Join(c.Output, "房间", "直播", "recording.mp4"); err != nil || out != want {
		t.Fatalf("subtree output = %q, %v; want %q", out, err, want)
	}
	for _, source := range []string{
		c.Source,
		filepath.Join(base, "input-other", "clip.flv"),
	} {
		if out, err := c.OutputPath(source); err == nil {
			t.Errorf("accepted %q with output %q", source, out)
		}
	}

	for _, outside := range []string{base, c.Output, filepath.Join(base, "outside")} {
		if _, err := c.Paths().ScanDirectory(outside); err == nil {
			t.Errorf("accepted a scan outside the source: %s", outside)
		}
	}
}

func TestSameDirectoryConfigReservesOutputNames(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	if err := os.WriteFile(path, []byte("source_dir = 'media'\noutput_dir = ''\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(base, path)
	if err != nil {
		t.Fatal(err)
	}
	room := filepath.Join(c.Source, "room")
	out, err := c.OutputPath(filepath.Join(room, "recording.MP4"))
	if err != nil || !c.Paths().InPlace() || out != filepath.Join(room, "recording.nabe.mp4") {
		t.Fatalf("same-directory mapping produced %q, %v", out, err)
	}
	if err := os.WriteFile(path, []byte("source_dir = 'media'\noutput_dir = 'media/output'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(base, path); err == nil {
		t.Fatal("nested roots must still be rejected")
	}
}

func TestConfigRejectsUnknownKeysAndInvalidTypes(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	for _, input := range []string{
		"scan_dir = 'input/room'",
		"overwrite_output = 'true'",
		"font_size = 36.5",
		"minimum_age = -1",
		"scroll_seconds = 0",
		"opacity = inf",
	} {
		if err := os.WriteFile(path, []byte(input+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(base, path); err == nil {
			t.Errorf("accepted invalid setting %q", input)
		}
	}
}
