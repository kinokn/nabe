package export

import (
	"path/filepath"
	"slices"
	"testing"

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
	files := []media.File{source, another, preserve, flat, number, beside, alias, outside}
	for _, name := range []string{"EP01.av1 (0).mp4", "EP01.av1 (01).mp4", "EP01.av1 (01).mp4.bak", "EP01.av1 (+1).mp4", "EP01.av1 copy.mp4", "EP01.av1 (3) note.mp4", "EP01.av1 (4) (1).mp4"} {
		files = append(files, indexed(archive, name))
	}
	roots := []string{anime, archive, enc}

	options := testSettings()
	links := NewWorkspace(roots, files, options, nil).links
	assertFiles(t, links.Outputs[source.Path], beside, number, flat, preserve)
	assertFiles(t, links.Inputs[number.Path], another, source)
	assertFiles(t, links.Inputs[alias.Path], another)
	options.Encoding.Codec = media.H264
	links = NewWorkspace(roots, files, options, nil).links
	assertFiles(t, links.Outputs[source.Path])
	// The same output can be a literal match and a numbered copy.
	original := indexed(anime, "act.mkv")
	literal := indexed(anime, "act (1).mkv")
	output := indexed(archive, "act (1).mp4")
	files = append(files, original, literal, output)
	options.Export.Name = "{name}"
	links = NewWorkspace(roots, files, options, nil).links
	assertFiles(t, links.Inputs[output.Path], literal, original)
}

func TestDanmakuAssociation(t *testing.T) {
	root := t.TempDir()
	video := indexed(root, "show/movie.mkv")
	xml := indexed(root, "show/movie.xml")
	files := []media.File{
		video, xml, indexed(root, "other/movie.xml"), indexed(root, "show/unrelated.xml"),
	}
	ws := NewWorkspace([]string{root}, files, testSettings(), nil)
	assertFiles(t, ws.links.XML[video.Path], xml)
	assertFiles(t, ws.links.Videos[xml.Path], video)
	plain := indexed(root, "plain.flv")
	files = append(files, plain, indexed(root, "show/movie.mp4"), indexed(root, "show/movie.XML"))
	ws = NewWorkspace([]string{root}, files, testSettings(), nil)
	if len(ws.links.XML[video.Path]) != 2 || len(ws.links.Videos[xml.Path]) != 2 {
		t.Fatalf("missing ambiguous candidates: %+v", ws.links)
	}
	assertFiles(t, ws.links.XML[plain.Path])
}

func assertFiles(t *testing.T, got []string, want ...media.File) {
	t.Helper()
	var paths []string
	for _, f := range want {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(got, paths) {
		t.Fatalf("paths = %v, want %v", got, paths)
	}
}

func TestMKVNumberedNameAndLiteralSuffix(t *testing.T) {
	root := t.TempDir()
	input := indexed(root, "EP01.mov")
	standard := indexed(root, "EP01.av1.mkv")
	copy := indexed(root, "EP01.av1 (1).mkv")
	mp4 := indexed(root, "EP01.av1.mp4")
	literal := indexed(root, "EP01.mp4.mkv")
	files := []media.File{input, standard, copy, mp4, literal}
	s := testSettings()
	s.Export.Container = "mkv"
	links := NewWorkspace([]string{root}, files, s, nil).links
	assertFiles(t, links.Outputs[input.Path], copy, standard)
	assertFiles(t, links.Inputs[copy.Path], input)
	s.Export.Name = "{name}.mp4"
	links = NewWorkspace([]string{root}, files, s, nil).links
	assertFiles(t, links.Outputs[input.Path], literal)
}
