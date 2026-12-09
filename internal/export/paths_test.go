package export

import (
	"path/filepath"
	"testing"

	"nabe/internal/fileindex"
)

func TestOutputPathsAndTemplates(t *testing.T) {
	base := t.TempDir()
	other := filepath.Join(base, "other")
	input := indexed(filepath.Join(base, "anime"), "Season 01/集{codec}.mkv")
	settings := Options{Settings: Settings{
		Directory: other, Structure: Preserve, Name: "{name}.{ext}.{filename}.{codec}.mp4",
	}, Codec: AV1}
	check := func(o Options, file fileindex.File, want string) {
		t.Helper()
		out, err := o.Target(file)
		if err != nil || out != want {
			t.Fatalf("target = %q, %v, want %q", out, err, want)
		}
	}
	name := "集{codec}.mkv.集{codec}.mkv.av1.mp4"
	check(settings, input, filepath.Join(other, "Season 01", name))
	settings.Structure = Flat
	check(settings, input, filepath.Join(other, name))
	settings.Directory = ""
	check(settings, input, filepath.Join(filepath.Dir(input.Path), name))
	settings.Structure = Preserve
	check(settings, input, filepath.Join(filepath.Dir(input.Path), name))

	settings.Directory = other
	settings.Name = DefaultTemplate
	live := indexed(filepath.Join(base, "recordings"), "Room01/live.flv")
	check(settings, live, filepath.Join(other, "Room01", "live.av1.mp4"))
	for _, name := range []string{
		"", "{unknown}.mp4", "{name.mp4", "name}.mp4", "../{name}.mp4", "/{name}.mp4", `dir\name.mp4`,
		"file.txt", "CON.mp4", "LPT².mp4", "out:name.mp4", "trail.mp4 ", "a\x00.mp4",
	} {
		bad := settings
		bad.Name = name
		if _, err := bad.Target(input); err == nil {
			t.Errorf("accepted invalid template %q", name)
		}
	}
	settings.Name = "{filename}"
	check(settings, indexed(input.Directory, "nested/Video.MP4"), filepath.Join(other, "nested", "Video.MP4"))
	if _, err := settings.Target(input); err == nil {
		t.Fatal("accepted non-MP4 substitution")
	}
	settings.Name = "{name}4"
	check(settings, indexed(input.Directory, "nested/episode.mp.mkv"), filepath.Join(other, "nested", "episode.mp4"))
	settings.Name = "{name}.mp4"
	for _, bad := range []fileindex.File{
		indexed(input.Directory, "NUL.mkv"),
		indexed(input.Directory, "../outside.mkv"),
		{Path: input.Path, Directory: input.Directory, RelativePath: "other.mkv", Kind: fileindex.Video},
	} {
		if _, err := settings.Target(bad); err == nil {
			t.Errorf("accepted invalid input %+v", bad)
		}
	}
	settings.Directory = "relative"
	if _, err := settings.Target(input); err == nil {
		t.Fatal("accepted unresolved output directory")
	}
}

func indexed(root, relative string) fileindex.File {
	return fileindex.File{
		Directory: root, Path: filepath.Join(root, filepath.FromSlash(relative)), RelativePath: relative,
		Kind: fileindex.KindOf(relative), ProbeStatus: fileindex.Pending,
	}
}
