package export

import (
	"path/filepath"
	"testing"

	"nabe/internal/media"
)

func TestOutputPathsAndTemplates(t *testing.T) {
	base := t.TempDir()
	other := filepath.Join(base, "other")
	root := filepath.Join(base, "anime")
	input := writeIndexed(t, root, "Season 01/集{codec}.mkv")
	r := testRequest(input)
	r.Options.Name = "{name}.{ext}.{filename}.{codec}.mp4"
	name := "集{codec}.mkv.集{codec}.mkv.av1.mp4"
	for _, test := range []struct {
		dir       string
		structure Structure
		want      string
	}{
		{other, Preserve, filepath.Join(other, "Season 01", name)},
		{other, Flat, filepath.Join(other, name)},
		{"", Flat, filepath.Join(filepath.Dir(input.Path), name)},
	} {
		r.Options.Directory, r.Options.Structure = test.dir, test.structure
		preview, err := r.Preview()
		if err != nil || len(preview.Entries) != 1 || preview.Entries[0].Decision != Create || preview.Entries[0].Output.Path != test.want {
			t.Fatalf("expected %q, got %+v, %v", test.want, preview, err)
		}
	}
	for _, name := range []string{
		"", "{unknown}.mp4", "{name.mp4", "name}.mp4", "../{name}.mp4", "/{name}.mp4", `dir\name.mp4`,
		"file.txt", "{filename}", "{name}4", "movie.MP4", "CON.mp4", "LPT².mp4", "out:name.mp4", "trail.mp4 ", "a\x00.mp4",
	} {
		r.Options.Name = name
		if err := r.Options.Validate(); err == nil {
			t.Errorf("accepted invalid template %q", name)
		}
	}
	r.Options.Name = "{name}.mp4"
	r.Options.Directory = "relative"
	if err := r.Options.Validate(); err == nil {
		t.Fatal("accepted unresolved output directory")
	}

	// Both a reserved rendered name and an input outside its root must fail.
	reserved := writeIndexed(t, root, "NUL.mkv")
	outside := writeIndexed(t, root, "../outside.mkv")
	preview, err := testRequest(reserved, outside).Preview()
	if err != nil || len(preview.Entries) != 2 {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	for _, entry := range preview.Entries {
		if entry.Problem == nil || entry.Decision != Skip {
			t.Fatalf("accepted unsafe path: %+v", entry)
		}
	}
}

func indexed(root, relative string) media.File {
	return media.File{
		Directory: root, Path: filepath.Join(root, filepath.FromSlash(relative)),
	}
}
