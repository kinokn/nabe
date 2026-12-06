package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nabe/internal/filesystem"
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
	if err != nil || c.Source != layout.Path("input") || c.Tools != layout.Tools() || c.DatabaseFile != layout.Database() || c.OverwriteOutput {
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

func TestOutputPathKeepsSourceRelativeDirectories(t *testing.T) {
	base := t.TempDir()
	c := Settings{Source: filepath.Join(base, "input"), Output: filepath.Join(base, "output")}
	subtree := filepath.Join(c.Source, "房间", "直播")
	scoped, directory, err := c.Scope(subtree)
	if err != nil || directory != subtree || scoped.Source != c.Source {
		t.Fatalf("unexpected subtree scope: %+v %q %v", scoped, directory, err)
	}
	out, err := scoped.OutputPath(filepath.Join(subtree, "recording.FLV"))
	if want := filepath.Join(c.Output, "房间", "直播", "recording.mp4"); err != nil || out != want {
		t.Fatalf("subtree output = %q, %v; want %q", out, err, want)
	}
	for _, source := range []string{
		c.Source,
		filepath.Join(base, "input-other", "clip.flv"),
		filepath.Join(c.Source, filesystem.RootNamespace, "clip.flv"),
	} {
		if out, err := c.OutputPath(source); err == nil {
			t.Errorf("accepted %q with output %q", source, out)
		}
	}

	first, _, err := c.Scope(filepath.Join(base, "external-a"))
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := c.Scope(first.Source)
	if err != nil || again.Output != first.Output {
		t.Fatalf("external namespace is unstable: %q %q %v", first.Output, again.Output, err)
	}
	second, _, err := c.Scope(filepath.Join(base, "external-b"))
	if err != nil || first.Output == second.Output {
		t.Fatalf("external roots share an output: %q %q %v", first.Output, second.Output, err)
	}
	out, err = first.OutputPath(filepath.Join(first.Source, "clip.flv"))
	if err != nil || !filesystem.Contains(filepath.Join(c.Output, filesystem.RootNamespace), out) ||
		out != filepath.Join(first.Output, "clip.mp4") {
		t.Fatalf("external output escaped its namespace: %q %v", out, err)
	}
	for _, overlapping := range []string{base, c.Output, filepath.Join(c.Output, "room")} {
		if _, _, err := c.Scope(overlapping); err == nil {
			t.Errorf("accepted overlapping source and output: %s", overlapping)
		}
	}
}

func TestSameDirectoryConfigReservesOutputNames(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	if err := os.WriteFile(path, []byte("source_dir = 'media'\noutput_dir = './media'\nscan_dir = 'media/room'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(base, path)
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.OutputPath(filepath.Join(c.Initial, "recording.MP4"))
	if err != nil || !c.Paths().InPlace() || out != filepath.Join(c.Initial, "recording.nabe.mp4") {
		t.Fatalf("same-directory mapping produced %q, %v", out, err)
	}
	if err := os.WriteFile(path, []byte("source_dir = 'media'\noutput_dir = 'media/output'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(base, path); err == nil {
		t.Fatal("nested roots must still be rejected")
	}
}
