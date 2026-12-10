package export

import (
	"path/filepath"
	"slices"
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
	ws := Workspace{Directories: []string{anime, archive, enc}, Files: files}
	template, err := CompileTemplate(DefaultTemplate, media.AV1)
	if err != nil {
		t.Fatal(err)
	}

	links := NewAssociations(ws, template)
	assertFiles(t, links.PossibleOutputs(source.Path), preserve, flat, number, beside)
	assertFiles(t, links.PossibleInputs(number.Path), source, another)
	if matches := links.PossibleInputs(alias.Path); len(matches) != 1 || matches[0] != another {
		t.Fatalf("identity alias matched as its own input: %+v", matches)
	}
	actual := links.PossibleInputs(flat.Path)
	if actual[0].Confirmed || links.PossibleOutputs(source.Path)[3].Media.Video().Codec != "h264" {
		t.Fatal("association changed confirmation or actual media metadata")
	}
	changed, err := CompileTemplate(DefaultTemplate, media.H264)
	if err != nil {
		t.Fatal(err)
	}
	assertFiles(t, NewAssociations(ws, changed).PossibleOutputs(source.Path))
	// A source name can already end in the numbering form.
	numberedSource := indexed(anime, "act (1).mkv")
	numberedOutput := indexed(archive, "act (1).av1.mp4")
	ws.Files = append(ws.Files, numberedSource, numberedOutput)
	assertFiles(t, NewAssociations(ws, template).PossibleInputs(numberedOutput.Path), numberedSource)
}

func TestDanmakuAssociation(t *testing.T) {
	root := t.TempDir()
	video := indexed(root, "show/movie.mkv")
	xml := indexed(root, "show/movie.xml")
	ws := Workspace{Directories: []string{root}, Files: []fileindex.File{
		video, xml, indexed(root, "other/movie.xml"), indexed(root, "show/unrelated.xml"),
	}}
	template, _ := CompileTemplate(DefaultTemplate, media.AV1)
	links := NewAssociations(ws, template)
	one := links.Danmaku(video.Path)
	assertFiles(t, one.XML, xml)
	assertFiles(t, one.Videos, video)
	assertFiles(t, links.Danmaku(xml.Path).Videos, video)
	if one.Ambiguous() {
		t.Fatal("unique link reported as ambiguous")
	}
	plain := indexed(root, "plain.flv")
	ws.Files = append(ws.Files, plain, indexed(root, "show/movie.mp4"), indexed(root, "show/movie.XML"))
	many := NewAssociations(ws, template)
	if group := many.Danmaku(video.Path); !group.Ambiguous() || len(group.XML) != 2 || len(group.Videos) != 2 {
		t.Fatalf("missing ambiguous candidates: %+v", group)
	}
	if group := many.Danmaku(plain.Path); group.Ambiguous() || len(group.XML) != 0 {
		t.Fatalf("video without XML: %+v", group)
	}
}

func assertFiles(t *testing.T, got []fileindex.File, want ...fileindex.File) {
	t.Helper()
	sortFiles(want)
	if !slices.Equal(got, want) {
		t.Fatalf("files = %+v, want %+v", got, want)
	}
}
