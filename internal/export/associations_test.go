package export

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"nabe/internal/fileindex"
	"nabe/internal/media"
)

func TestPossibleOutputsAndInputs(t *testing.T) {
	base := t.TempDir()
	anime, archive, enc := filepath.Join(base, "anime"), filepath.Join(base, "archive"), filepath.Join(base, "enc")
	source := indexed(anime, "Season/EP01.mkv")
	source.Stamp.Identity = "source"
	another := indexed(anime, "Other/EP01.flv")
	preserve := indexed(enc, "Season/EP01.av1.mp4")
	preserve.Confirmed = true
	preserve.Media = &media.Info{Streams: []media.Stream{{Type: "video", Codec: "h264"}}}
	flat := indexed(archive, "EP01.av1.mp4")
	number := indexed(archive, "EP01.av1 (1).mp4")
	beside := indexed(anime, "Season/EP01.av1.mp4")
	alias := indexed(archive, "EP01.av1 (2).mp4")
	alias.Stamp.Identity = source.Stamp.Identity
	outside := indexed(filepath.Join(base, "outside"), "EP01.av1.mp4")
	files := []fileindex.File{source, another, preserve, flat, number, beside, alias, outside}
	for _, name := range []string{"EP01.av1 (0).mp4", "EP01.av1 (01).mp4", "EP01.av1 (01).mp4.bak", "EP01.av1 (+1).mp4", "EP01.av1 copy.mp4", "EP01.av1 (3) note.mp4", "EP01.av1 (4) (1).mp4"} {
		files = append(files, indexed(archive, name))
	}
	roots := []string{anime, archive, enc}
	ws := NewWorkspace(roots, files)
	options := Options{Settings: Settings{Name: DefaultTemplate, Structure: Preserve}, Codec: media.AV1}
	links, err := NewAssociations(ws, options)
	if err != nil {
		t.Fatal(err)
	}
	assertFiles(t, links.PossibleOutputs(source.Path), preserve, flat, number, beside)
	assertFiles(t, links.PossibleInputs(number.Path), source, another)
	assertFiles(t, links.PossibleInputs(alias.Path), another)
	options.Codec = media.H264
	links, err = NewAssociations(ws, options)
	if err != nil {
		t.Fatal(err)
	}
	assertFiles(t, links.PossibleOutputs(source.Path))
	// The same output can be a literal match and a numbered copy.
	original := indexed(anime, "act.mkv")
	literal := indexed(anime, "act (1).mkv")
	output := indexed(archive, "act (1).mp4")
	ws = NewWorkspace(roots, append(files, original, literal, output))
	options.Name = "{name}.mp4"
	links, err = NewAssociations(ws, options)
	if err != nil {
		t.Fatal(err)
	}
	assertFiles(t, links.PossibleInputs(output.Path), original, literal)
}

func TestDanmakuAssociation(t *testing.T) {
	root := t.TempDir()
	video := indexed(root, "show/movie.mkv")
	xml := indexed(root, "show/movie.xml")
	files := []fileindex.File{
		video, xml, indexed(root, "other/movie.xml"), indexed(root, "show/unrelated.xml"),
	}
	ws := NewWorkspace([]string{root}, files)
	options := Options{Settings: Settings{Name: DefaultTemplate, Structure: Preserve}, Codec: media.AV1}
	links, err := NewAssociations(ws, options)
	if err != nil {
		t.Fatal(err)
	}
	one := links.Danmaku(video.Path)
	assertFiles(t, one.XML, xml)
	assertFiles(t, one.Videos, video)
	assertFiles(t, links.Danmaku(xml.Path).Videos, video)
	if one.Ambiguous() {
		t.Fatal("unique link reported as ambiguous")
	}
	plain := indexed(root, "plain.flv")
	files = append(files, plain, indexed(root, "show/movie.mp4"), indexed(root, "show/movie.XML"))
	many, err := NewAssociations(NewWorkspace([]string{root}, files), options)
	if err != nil {
		t.Fatal(err)
	}
	if group := many.Danmaku(video.Path); !group.Ambiguous() || len(group.XML) != 2 || len(group.Videos) != 2 {
		t.Fatalf("missing ambiguous candidates: %+v", group)
	}
	if group := many.Danmaku(plain.Path); group.Ambiguous() || len(group.XML) != 0 {
		t.Fatalf("video without XML: %+v", group)
	}
}

func assertFiles(t *testing.T, got []fileindex.File, want ...fileindex.File) {
	t.Helper()
	slices.SortFunc(want, func(a, b fileindex.File) int { return strings.Compare(a.Path, b.Path) })
	if !slices.Equal(got, want) {
		t.Fatalf("files = %+v, want %+v", got, want)
	}
}
