package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"nabe/internal/export"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

func TestWorkingDirectoriesConfiguration(t *testing.T) {
	layout := Layout(t.TempDir())
	if err := layout.Prepare(); err != nil {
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
	data := `working_dirs = ["素材", "素材-extra"]
ffprobe_path = "tools/ffprobe"
database_file = "data/index.db"
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(string(layout), path)
	if err != nil || !slices.Equal(c.WorkingDirs, []string{layout.Path("素材"), layout.Path("素材-extra")}) ||
		c.FFprobePath != layout.Path("tools/ffprobe") ||
		c.DatabaseFile != layout.Path("data/index.db") {
		t.Fatalf("explicit configuration: %+v, %v", c, err)
	}
}

func TestLoadRejectsInvalidSettings(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	for _, input := range []string{
		"unknown = true",
		"working_dirs = 'input'",
		"working_dirs = ['']",
		"language = 'invalid'",
		"[export]\ncodec = 'vp9'",
		"[encoding]\ncodec = 'vp9'", "[encoding]\ncq = 64", "[encoding]\ncodec = 'hevc'\ncq = 52",
		"[encoding]\npreset = 'p0'", "[encoding]\naudio = 'mp3'", "[export]\ncontainer = 'mov'",
		"[danmaku]\nscroll_seconds = nan", "[danmaku]\nfont_reference_height = 0",
		"[filter]\ninclude = ['*[']", "[links]\n'relative.xml' = ''", "[input_filter]\ncodec=['av1']",
		"[export]\nstructure = 'nested'",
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
	path := filepath.Join(base, "nabe.toml")
	for _, list := range []string{
		"['media', './media/']",
		"['media/child', 'media']",
		"['media', 'alias']",
		"['media', 'child-alias']",
		"['media', 'alias/child']",
		"['offline', 'offline/child']",
	} {
		if err := os.WriteFile(path, []byte("working_dirs = "+list), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(base, path)
		if err == nil || !strings.Contains(err.Error(), "overlapping working directories") {
			t.Errorf("working_dirs = %s: %v", list, err)
		}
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
	if before.Encoding.Codec != media.AV1 || before.Export.Name != "{name}.{codec}" ||
		before.Export.Container != "mp4" || before.Encoding.Audio != "copy" || before.Export.Structure != export.Preserve || !before.Export.AddToWorkspace {
		t.Fatalf("export defaults: %+v", before)
	}

	dir := filepath.Join(base, "media")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	next := before
	next.WorkingDirs = []string{"media"}
	next.Language = "zh"
	next.Encoding.Codec = media.HEVC
	next.Export.Name = "{filename}.{codec}"
	next.Export.AddToWorkspace = false
	lock, err := filesystem.LockBatch(Layout(base).Temp())
	if err != nil {
		t.Fatal(err)
	}
	_, err = Save(before, next)
	lock.Close()
	if err == nil || !strings.Contains(err.Error(), "batch lock") {
		t.Fatalf("changed working directories during a batch: %v", err)
	}
	saved, err := Save(before, next)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(saved.WorkingDirs, []string{dir}) || saved.Language != next.Language ||
		saved.MediaSettings() != next.MediaSettings() || saved.Export.AddToWorkspace || saved.FFmpegPath != before.FFmpegPath {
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
}

func TestSaveUsesTheLoadedContentVersion(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "nabe.toml")
	const original = "language = 'en'\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := Load(base, path)
	if err != nil {
		t.Fatal(err)
	}
	const edited = original + "# external comment\n"
	if err := os.WriteFile(path, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	next := before
	next.Language = "zh"
	if _, err := Save(before, next); err == nil || !strings.Contains(err.Error(), "reload or restart") {
		t.Fatalf("expected reload or restart after external edit, got %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != edited {
		t.Fatalf("external configuration changed: %q, %v", data, err)
	}

	replacement := filepath.Join(base, "replacement.toml")
	if err := os.WriteFile(replacement, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if saved, err := Save(before, next); err != nil || saved.Language != "zh" {
		t.Fatalf("identical bytes should allow saving: %+v, %v", saved, err)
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
