package export

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"
)

func TestPreviewUsesTheIndexAndFinalizeRechecksVideoInputs(t *testing.T) {
	root := t.TempDir()
	ready := writeIndexed(t, root, "movie.mkv")
	changed := writeIndexed(t, root, "changed.mkv")
	ready.Media = &media.Info{Streams: []media.Stream{{Type: "video", Codec: "av1"}}}
	changed.Media = ready.Media
	cached := writeIndexed(t, root, "cached.mkv")
	cached.Confirmed = false
	waiting := writeIndexed(t, root, "waiting.mkv")
	xml := writeIndexed(t, root, "movie.xml")
	unselected := writeIndexed(t, root, "unselected.mkv")
	r := testRequest(ready, changed, cached, waiting, xml, unselected)
	delete(r.Selected, xml.Path)
	delete(r.Selected, unselected.Path)
	r.Export.Directory = filepath.Join(root, "export")
	var err error
	r.Filter, err = (workspace.Rules{Codec: []string{"av1"}}).Compile()
	if err != nil {
		t.Fatal(err)
	}

	// The index still describes the old files. Preview can show them even now.
	if err := os.Remove(xml.Path); err != nil {
		t.Fatal(err)
	}
	writeFile(t, changed.Path+".new", "replacement")
	if err := os.Rename(changed.Path+".new", changed.Path); err != nil {
		t.Fatal(err)
	}
	preview, err := r.Preview(t.Context(), nil)
	if err != nil || len(preview.entries) != 4 {
		t.Fatalf("preview should show only selected index entries: %+v, %v", preview, err)
	}
	if got := preview.entries[1]; got.Input.Path != changed.Path || got.Decision != Create {
		t.Fatalf("preview unexpectedly rechecked the video: %+v", got)
	}
	if err := os.Mkdir(r.Export.Directory, 0700); err != nil {
		t.Fatal(err)
	}
	plan, err := r.Finalize(t.Context(), preview, testProbe(t))
	if err != nil || len(plan.review.Skipped) != 3 || len(plan.review.Tasks) != 1 || plan.review.Tasks[0].Input.Path != ready.Path ||
		plan.review.Tasks[0].Input.Stamp != ready.Stamp || plan.review.Tasks[0].Decision != Create {
		t.Fatalf("finalize should use only the current, matching video: %+v, %v", plan, err)
	}
	out := plan.review.Tasks[0].Output
	if old := preview.entries[2]; old.Input.Path != ready.Path || len(old.Output.ParentSlots) != 1 ||
		out.Slot == old.Output.Slot || len(out.ParentSlots) != 0 {
		t.Fatalf("new parent was not rechecked: %+v", out)
	}
	assertMissing(t, out.Path)
	delete(r.Selected, ready.Path)
	if _, err := r.Finalize(t.Context(), preview, testProbe(t)); err == nil {
		t.Fatal("finalized a different selection")
	}
	r.Selected[ready.Path] = changed.Stamp
	if _, err := r.Finalize(t.Context(), preview, testProbe(t)); err == nil {
		t.Fatal("finalized a different file version at the same path")
	}
	r.Selected[ready.Path] = ready.Stamp
	r.Encoding.Codec = media.HEVC
	if _, err := r.Finalize(t.Context(), preview, testProbe(t)); err == nil {
		t.Fatal("finalized a preview with obsolete settings")
	}
}

func TestOverwriteApprovalDoesNotTransferToNewFiles(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "input"), filepath.Join(base, "out")
	a, b := writeIndexed(t, root, "a.mkv"), writeIndexed(t, root, "b.mkv")
	toA, toB := filepath.Join(out, "a.av1.mp4"), filepath.Join(out, "b.av1.mp4")
	writeFile(t, toA, "before")
	r := testRequest(a, b)
	r.Export.Directory = out
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := r.Finalize(t.Context(), preview, testProbe(t)); err != nil || len(plan.review.Tasks) != 1 || plan.review.Tasks[0].Decision != Create {
		t.Fatalf("the default must leave existing output alone: %+v, %v", plan, err)
	}
	copies, err := r.Finalize(t.Context(), conflicts(t, r, preview, KeepBoth), testProbe(t))
	if err != nil || len(copies.review.Tasks) != 2 || copies.review.Tasks[0].Output.Path != filepath.Join(out, "a.av1 (1).mp4") ||
		len(copies.review.Tasks[0].Conflicts) != 0 || copies.review.Tasks[0].CanReplace() || !preview.entries[0].CanReplace() {
		t.Fatalf("numbered output inherited the original conflict: %+v, %v", copies, err)
	}
	overwrite := conflicts(t, r, preview, Replace)
	plan, err := r.Finalize(t.Context(), overwrite, testProbe(t))
	if err != nil || len(plan.review.Tasks) != 2 || plan.review.Tasks[0].Decision != Replace ||
		plan.review.Tasks[0].Output.Path != toA || plan.review.Tasks[0].Output.Stamp != preview.entries[0].Output.Stamp {
		t.Fatalf("the reviewed output should be replaceable: %+v, %v", plan, err)
	}

	info, err := os.Stat(toA)
	if err != nil {
		t.Fatal(err)
	}
	replacement := toA + ".new"
	writeFile(t, replacement, "after!")
	if err := os.Chtimes(replacement, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, toA); err != nil {
		t.Fatal(err)
	}
	writeFile(t, toB, "appeared")
	stale, err := r.Finalize(t.Context(), overwrite, testProbe(t))
	if err != nil || len(stale.review.Tasks) != 0 {
		t.Fatalf("approval transferred to a new occupant: %+v, %v", stale, err)
	}
	assertContents(t, toA, "after!")
	assertContents(t, toB, "appeared")
}

func TestKeepBothReservesDiskInputsAndStandardTargets(t *testing.T) {
	base := t.TempDir()
	one, two, out := filepath.Join(base, "one"), filepath.Join(base, "two"), filepath.Join(base, "out")
	a := writeIndexed(t, one, "movie.mkv")
	b := writeIndexed(t, two, "movie.mkv")
	c := writeIndexed(t, one, "movie (3).mkv")
	d := writeIndexed(t, out, "movie (2).mp4")
	d.Confirmed = false
	if err := os.Symlink("missing.mp4", filepath.Join(out, "movie (1).mp4")); err != nil {
		t.Fatal(err)
	}
	r := testRequest(b, c, a, d)
	r.Export.Directory, r.Export.Name, r.Export.Structure = out, "{name}", Flat
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := r.Finalize(t.Context(), conflicts(t, r, preview, Replace), testProbe(t)); err != nil || len(plan.review.Tasks) != 1 ||
		plan.review.Tasks[0].Input.Path != c.Path {
		t.Fatalf("batch Replace bypassed a restriction: %+v, %v", plan, err)
	}
	choices := conflicts(t, r, preview, KeepBoth)
	plan, err := r.Finalize(t.Context(), choices, testProbe(t))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{a.Path: "movie (4).mp4", b.Path: "movie (5).mp4", c.Path: "movie (3).mp4"}
	if len(plan.review.Tasks) != len(want) {
		t.Fatalf("final tasks: %+v", plan.review.Tasks)
	}
	for _, task := range plan.review.Tasks {
		if task.Output.Path != filepath.Join(out, want[task.Input.Path]) {
			t.Errorf("incorrect numbered target: %+v", task)
		}
		assertMissing(t, task.Output.Path)
	}
	skipped := Decisions{{Path: b.Path, Stamp: b.Stamp}: {Decision: Skip}}
	plan, err = r.Finalize(t.Context(), withChoices(t, r, skipped), testProbe(t))
	if err != nil || len(plan.review.Tasks) != 1 || plan.review.Tasks[0].Input.Path != c.Path {
		t.Fatalf("skips should leave the original target slots reserved: %+v, %v", plan, err)
	}
	assertContents(t, d.Path, "media")
}

func TestInputAndHardLinkConflicts(t *testing.T) {
	for _, mode := range []string{"self", "hard-link-self", "other selected input"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			input := writeIndexed(t, root, "video.mkv")
			out := filepath.Join(root, "video.mp4")
			var selected []media.File
			choices := Decisions{}
			switch mode {
			case "self":
				input = writeIndexed(t, root, "video.mp4")
			case "hard-link-self":
				if err := os.Link(input.Path, out); err != nil {
					t.Fatal(err)
				}
				stamp, err := filesystem.ReadStamp(input.Path)
				if err != nil {
					t.Fatal(err)
				}
				input.Stamp = stamp
			case "other selected input":
				other := writeIndexed(t, root, "video.mp4")
				selected = append(selected, other)
				choices[Selection{other.Path, other.Stamp}] = Choice{Decision: Skip}
			}
			r := testRequest(append(selected, input)...)
			r.Export.Name = "{name}"
			preview, err := r.Preview(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range preview.entries {
				if !slices.Contains(entry.Conflicts, InputTarget) || entry.CanReplace() {
					t.Fatalf("input protection missing: %+v", entry)
				}
			}
			for _, e := range preview.entries {
				if e.Input.Path == input.Path {
					choices[e.Input] = Choice{Decision: KeepBoth, Target: e.Output}
				}
			}
			plan, err := r.Finalize(t.Context(), withChoices(t, r, choices), testProbe(t))
			if err != nil || len(plan.review.Tasks) != 1 || plan.review.Tasks[0].Output.Path != filepath.Join(root, "video (1).mp4") {
				t.Fatalf("could not choose safe numbered path: %+v, %v", plan, err)
			}
			assertContents(t, out, "media")
		})
	}
}

func TestPlannedFileAndDirectoryConflict(t *testing.T) {
	base := t.TempDir()
	one, out := filepath.Join(base, "library"), filepath.Join(base, "out")
	a := writeIndexed(t, one, "archive.mkv")
	b := writeIndexed(t, one, "archive.mp4/inner.mkv")
	r := testRequest(a, b)
	r.Export.Directory, r.Export.Name = out, "{name}"
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range preview.entries {
		if !slices.Contains(entry.Conflicts, BatchTarget) {
			t.Fatalf("missing file/directory collision: %+v", entry)
		}
	}
	plan, err := r.Finalize(t.Context(), conflicts(t, r, preview, KeepBoth), testProbe(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.review.Tasks) != 2 || plan.review.Tasks[0].Output.Path != filepath.Join(out, "archive (1).mp4") ||
		plan.review.Tasks[1].Output.Path != filepath.Join(out, "archive.mp4", "inner (1).mp4") {
		t.Fatalf("could not resolve file/directory collision: %+v", plan)
	}
	assertMissing(t, out)
}

func TestFinalizeRejectsUnsafeDestinations(t *testing.T) {
	for _, mode := range []string{"dangling output symlink", "symlink parent", "file parent", "read-only directory"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			root, out := filepath.Join(base, "in"), filepath.Join(base, "out")
			input := writeIndexed(t, root, "movie.mkv")
			if err := os.Mkdir(out, 0700); err != nil {
				t.Fatal(err)
			}
			r := testRequest(input)
			r.Export.Directory = out
			switch mode {
			case "dangling output symlink":
				if err := os.Symlink("absent.mp4", filepath.Join(out, "movie.av1.mp4")); err != nil {
					t.Fatal(err)
				}
			case "symlink parent":
				r.Export.Directory = filepath.Join(out, "link")
				if err := os.Symlink(root, r.Export.Directory); err != nil {
					t.Fatal(err)
				}
			case "file parent":
				r.Export.Directory = filepath.Join(out, "file")
				writeFile(t, r.Export.Directory, "file")
			case "read-only directory":
				if err := os.Chmod(out, 0500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(out, 0700) })
				if filesystem.DirectoryAccess(out, false) == nil {
					t.Skip("current user can write to the read-only directory")
				}
			}
			preview, err := r.Preview(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "read-only directory" && (preview.entries[0].Output.Exists || preview.entries[0].Problem != nil) {
				t.Fatalf("preview should report occupancy without checking write access: %+v", preview)
			}
			if plan, err := r.Finalize(t.Context(), conflicts(t, r, preview, KeepBoth), testProbe(t)); err != nil || len(plan.review.Tasks) != 0 {
				t.Fatalf("unusable destination was bypassed: %+v, %v", plan, err)
			}
		})
	}
}

func withChoices(t *testing.T, r Request, d Decisions) Preview {
	t.Helper()
	p, err := r.Preview(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func conflicts(t *testing.T, r Request, p Preview, action Decision) Preview {
	t.Helper()
	d := Decisions{}
	for _, e := range p.entries {
		if len(e.Conflicts) > 0 && (action != Replace || e.CanReplace()) {
			d[e.Input] = Choice{Decision: action, Target: e.Output}
		}
	}
	return withChoices(t, r, d)
}

func testRequest(files ...media.File) Request {
	var roots []string
	r := Request{
		Selected: make(map[string]filesystem.Stamp),
		Settings: testSettings(),
	}
	for _, file := range files {
		roots = append(roots, file.Directory)
		r.Selected[file.Path] = file.Stamp
	}
	r.Workspace = NewWorkspace(roots, files, r.Settings, nil)
	return r
}

func writeIndexed(t *testing.T, root, rel string) media.File {
	t.Helper()
	file := indexed(root, rel)
	writeFile(t, file.Path, "media")
	stamp, err := filesystem.ReadStamp(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	file.Stamp, file.Confirmed = stamp, true
	return file
}

func writeFile(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s should not exist: %v", path, err)
	}
}

func assertContents(t *testing.T, path, expected string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != expected {
		t.Fatalf("%s changed: %q, %v", path, data, err)
	}
}

func TestTargetFilesystemCaseSemantics(t *testing.T) {
	base := t.TempDir()
	one, two, out := filepath.Join(base, "one"), filepath.Join(base, "two"), filepath.Join(base, "out")
	a := writeIndexed(t, one, "Movie.mkv")
	b := writeIndexed(t, two, "movie.mkv")
	writeFile(t, filepath.Join(out, "CaseProbe"), "case")
	_, err := os.Lstat(filepath.Join(out, "caseprobe"))
	folded := err == nil
	if !folded && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	r := testRequest(a, b)
	r.Export.Directory = out
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range preview.entries {
		if slices.Contains(e.Conflicts, BatchTarget) != folded {
			t.Fatalf("target collision disagrees with the output filesystem: %+v", e)
		}
	}
	if final, err := r.Finalize(t.Context(), conflicts(t, r, preview, KeepBoth), testProbe(t)); err != nil || len(final.review.Tasks) != 2 {
		t.Fatalf("case variants could not be planned safely: %+v", final)
	}
}

func TestExistingTargetsWithSharedIdentity(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "input"), filepath.Join(base, "out")
	a := writeIndexed(t, root, "one.mkv")
	b := writeIndexed(t, root, "two.mkv")
	toA, toB := filepath.Join(out, "one.av1.mp4"), filepath.Join(out, "two.av1.mp4")
	writeFile(t, toA, "same destination file")
	if err := os.Link(toA, toB); err != nil {
		t.Fatal(err)
	}
	r := testRequest(a, b)
	r.Export.Directory = out
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range preview.entries {
		if !slices.Contains(entry.Conflicts, BatchTarget) || entry.CanReplace() {
			t.Fatalf("hard-linked targets accepted replacement: %+v", entry)
		}
	}
	if plan, err := r.Finalize(t.Context(), conflicts(t, r, preview, KeepBoth), testProbe(t)); err != nil || len(plan.review.Tasks) != 2 {
		t.Fatalf("could not plan distinct targets: %+v", plan)
	}
}

func TestOverwriteCannotCrossAReplacedParent(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "input"), filepath.Join(base, "out")
	video := writeIndexed(t, root, "movie.mkv")
	target := filepath.Join(out, "movie.av1.mp4")
	other := filepath.Join(base, "alternate")
	writeFile(t, target, "same inode")
	if err := os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(other, "movie.av1.mp4")); err != nil {
		t.Fatal(err)
	}
	r := testRequest(video)
	r.Export.Directory = out
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	approved := conflicts(t, r, preview, Replace)
	if err := os.Rename(out, filepath.Join(base, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, out); err != nil {
		t.Fatal(err)
	}
	if plan, err := r.Finalize(t.Context(), approved, testProbe(t)); err != nil || len(plan.review.Tasks) != 0 ||
		len(plan.review.Skipped) != 1 || plan.review.Skipped[0].Problem == nil || !strings.Contains(plan.review.Skipped[0].Problem.Error(), "changed since preview") {
		t.Fatalf("existing approval crossed directories: %+v, %v", plan, err)
	}
}

func testSettings() Settings {
	return Settings{Encoding: Encoding{Codec: media.AV1, Preset: "default", Audio: "copy"}, Export: Options{Name: "{name}.{codec}", Container: "mp4", Structure: Preserve}, Danmaku: Danmaku{FontName: "sans-serif", FontSize: 36, ReferenceHeight: 1080, ScrollSeconds: 12}}
}

func testProbe(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "ffprobe")
	writeFile(t, path, `#!/bin/sh
echo '{"streams":[{"index":0,"codec_type":"video","codec_name":"av1","width":640,"height":360,"pix_fmt":"yuv420p"}],"format":{"format_name":"matroska","duration":"3"}}'
`)
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDanmakuRequiresConfirmedChoice(t *testing.T) {
	root := t.TempDir()
	input := writeIndexed(t, root, "show.mkv")
	other := writeIndexed(t, root, "show.flv")
	xml := writeIndexed(t, root, "show.xml")
	r := testRequest(input)
	r.Selected[xml.Path] = xml.Stamp
	r.Workspace = NewWorkspace([]string{root}, []media.File{input, xml, other}, r.Settings, nil)
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	probe := testProbe(t)
	plan, err := r.Finalize(t.Context(), preview, probe)
	if err != nil || len(plan.Review().Skipped) != 1 || plan.Review().Skipped[0].Problem == nil {
		t.Fatalf("ambiguous XML: %+v %v", plan, err)
	}
	for _, choice := range []Selection{{}, {Path: xml.Path, Stamp: xml.Stamp}} {
		d := Decisions{preview.Entries()[0].Input: {XML: &choice}}
		plan, err = r.Finalize(t.Context(), withChoices(t, r, d), probe)
		if err != nil || len(plan.Review().Tasks) != 1 || plan.Review().Tasks[0].XML != choice {
			t.Fatalf("explicit XML: %+v %v", plan, err)
		}
	}
	r.Workspace = NewWorkspace([]string{root}, []media.File{input, xml}, r.Settings, nil)
	preview, err = r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	xml.Confirmed = false
	for _, entries := range [][]media.File{{input, xml}, {input}} {
		r.Workspace = NewWorkspace([]string{root}, entries, r.Settings, nil)
		plan, err = r.Finalize(t.Context(), preview, probe)
		if err != nil || len(plan.Review().Tasks) != 0 {
			t.Fatalf("used stale XML choice: %+v %v", plan, err)
		}
	}
}

func TestStreamReview(t *testing.T) {
	input := writeIndexed(t, t.TempDir(), "movie.mkv")
	r := testRequest(input)
	tool := testProbe(t)
	writeFile(t, tool, `#!/bin/sh
echo '{"streams":[
{"index":0,"codec_type":"video","codec_name":"mjpeg","disposition":{"attached_pic":1}},
{"index":1,"codec_type":"video","codec_name":"hevc","width":640,"height":360,"pix_fmt":"yuv422p","side_data_list":[{"side_data_type":"other"}]},
{"index":2,"codec_type":"audio","codec_name":"aac","channels":2},
{"index":3,"codec_type":"subtitle","codec_name":"ass"}],"format":{"format_name":"matroska"}}'`)
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	video := preview.entries[0].Input
	d := Decisions{video: {Omit: []int{3}}}
	plan, err := r.Finalize(t.Context(), withChoices(t, r, d), tool)
	if err != nil || len(plan.review.Tasks) != 1 {
		t.Fatalf("extra stream choice: %+v %v", plan, err)
	}
	streams := plan.review.Tasks[0].Streams
	if streams[0].Action != "copy" || streams[1].Action != "av1" || streams[2].Action != "copy" || streams[3].Action != "omit" {
		t.Fatalf("unexpected mapping: %+v", streams)
	}
	for _, index := range []int{1, 2, 4} {
		d[video] = Choice{Omit: []int{index}}
		plan, err := r.Finalize(t.Context(), withChoices(t, r, d), tool)
		if err != nil || len(plan.review.Skipped) != 1 || plan.review.Skipped[0].Problem == nil {
			t.Fatalf("invalid omission of stream #%d: %+v %v", index, plan, err)
		}
	}
}

func TestMultipleVideoStreamsAreSkipped(t *testing.T) {
	r := testRequest(writeIndexed(t, t.TempDir(), "movie.mkv"))
	tool := testProbe(t)
	writeFile(t, tool, `#!/bin/sh
echo '{"streams":[
{"index":0,"codec_type":"video","width":640,"height":360},
{"index":1,"codec_type":"video","width":640,"height":360}],"format":{"format_name":"matroska"}}'`)
	preview, err := r.Preview(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := r.Finalize(t.Context(), preview, tool)
	if err != nil || len(plan.review.Skipped) != 1 || plan.review.Skipped[0].Problem == nil {
		t.Fatalf("multiple video streams: %+v %v", plan, err)
	}
}

func TestDanmakuAliasDoesNotResolveAmbiguity(t *testing.T) {
	root := t.TempDir()
	input := writeIndexed(t, root, "show.mkv")
	xml := writeIndexed(t, root, "show.xml")
	alias := filepath.Join(root, "show.flv")
	if err := os.Link(xml.Path, alias); err != nil {
		t.Fatal(err)
	}
	var err error
	xml.Stamp, err = filesystem.ReadStamp(xml.Path)
	if err != nil {
		t.Fatal(err)
	}
	other := xml
	other.Path = alias
	probe := testProbe(t)
	for _, video := range []media.File{input, other} {
		r := testRequest(video)
		r.Selected[xml.Path] = xml.Stamp
		r.Workspace = NewWorkspace([]string{root}, []media.File{input, xml, other}, r.Settings, nil)
		preview, err := r.Preview(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var decisions Decisions
		if video.Path == alias {
			// Even an explicit choice cannot use the video itself as XML.
			decisions = Decisions{
				preview.Entries()[0].Input: {XML: &Selection{Path: xml.Path, Stamp: xml.Stamp}},
			}
		}
		plan, err := r.Finalize(t.Context(), withChoices(t, r, decisions), probe)
		if err != nil || len(plan.Review().Skipped) != 1 || plan.Review().Skipped[0].Problem == nil {
			t.Fatalf("accepted XML alias for %s: %v", video.Path, err)
		}
	}
}

func TestSelectedXMLAndExcludedInputs(t *testing.T) {
	root := t.TempDir()
	video := writeIndexed(t, root, "a.mkv")
	xml := writeIndexed(t, root, "a.xml")
	other := writeIndexed(t, root, "a.flv")
	r := testRequest(video, xml, other)
	r.Excluded = map[string]bool{other.Path: true}
	probe := testProbe(t)
	p := withChoices(t, r, nil)
	if len(p.entries) != 1 || p.entries[0].XMLProblem != ErrAmbiguousXML || len(p.entries[0].Conflicts) != 0 {
		t.Fatal("excluded video reserved an output or resolved XML ownership")
	}
	pick := Selection{xml.Path, xml.Stamp}
	d := Decisions{p.entries[0].Input: {XML: &pick}}
	p = withChoices(t, r, d)
	r.Excluded[xml.Path] = true
	if _, err := r.Finalize(t.Context(), p, probe); err == nil {
		t.Fatal("finalized an obsolete selection")
	}
	for _, choices := range []Decisions{nil, d} {
		plan, err := r.Finalize(t.Context(), withChoices(t, r, choices), probe)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.review.Tasks) != 1 || plan.review.Tasks[0].XML.Path != "" {
			t.Fatal("excluded XML was used")
		}
	}
	delete(r.Excluded, xml.Path)
	delete(r.Selected, xml.Path)
	if e := withChoices(t, r, d).entries[0]; e.XMLProblem == nil {
		t.Fatal("explicit choice bypassed initial selection")
	}
	r.Selected[xml.Path] = xml.Stamp
	r.Excluded[xml.Path] = true
	// Excluding files releases output slots but never authorizes replacing inputs.
	if err := os.Link(xml.Path, filepath.Join(root, "a.av1.mp4")); err != nil {
		t.Fatal(err)
	}
	e := withChoices(t, r, nil).entries[0]
	if e.CanReplace() || !slices.Contains(e.Conflicts, InputTarget) {
		t.Fatal("excluded XML lost input protection")
	}
}
