package export

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/media"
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
	files := []fileindex.File{ready, changed, cached, waiting, xml, unselected}
	r := testRequest([]string{root}, files, ready, changed, cached, waiting)
	var err error
	r.Filter, err = (InputFilter{Codec: []string{"av1"}}).Compile()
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
	preview, err := r.Preview()
	if err != nil || len(preview.Entries) != 4 {
		t.Fatalf("preview should show only selected index entries: %+v, %v", preview, err)
	}
	if got := preview.Entries[1]; got.Input.Path != changed.Path || got.Decision != Create {
		t.Fatalf("preview unexpectedly rechecked the video: %+v", got)
	}
	plan, err := r.Finalize(preview, Decisions{})
	if err != nil || len(plan.Tasks) != 1 || plan.Tasks[0].Input.Path != ready.Path ||
		plan.Tasks[0].Input.Stamp != ready.Stamp || plan.Tasks[0].Decision != Create {
		t.Fatalf("finalize should use only the current, matching video: %+v, %v", plan, err)
	}
	assertMissing(t, plan.Tasks[0].Output.Path)
	delete(r.Selected, ready.Path)
	if _, err := r.Finalize(preview, Decisions{}); err == nil {
		t.Fatal("finalized a different selection")
	}
	r.Selected[ready.Path] = changed.Stamp
	if _, err := r.Finalize(preview, Decisions{}); err == nil {
		t.Fatal("finalized a different file version at the same path")
	}
	r.Selected[ready.Path] = ready.Stamp
	r.Options.Codec = media.HEVC
	if _, err := r.Finalize(preview, Decisions{}); err == nil {
		t.Fatal("finalized a preview with obsolete settings")
	}
}

func TestOverwriteApprovalDoesNotTransferToNewFiles(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "input"), filepath.Join(base, "out")
	a, b := writeIndexed(t, root, "a.mkv"), writeIndexed(t, root, "b.mkv")
	toA, toB := filepath.Join(out, "a.av1.mp4"), filepath.Join(out, "b.av1.mp4")
	writeFile(t, toA, "before")
	r := testRequest([]string{root}, []fileindex.File{a, b}, a, b)
	r.Options.Directory = out
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := r.Finalize(preview, Decisions{}); err != nil || len(plan.Tasks) != 1 || plan.Tasks[0].Decision != Create {
		t.Fatalf("the default must leave existing output alone: %+v, %v", plan, err)
	}
	overwrite := Decisions{Default: Replace}
	plan, err := r.Finalize(preview, overwrite)
	if err != nil || len(plan.Tasks) != 2 || plan.Tasks[0].Decision != Replace ||
		plan.Tasks[0].Output.Path != toA || plan.Tasks[0].Output.Stamp != preview.Entries[0].Output.Stamp {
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
	stale, err := r.Finalize(preview, overwrite)
	if err != nil || len(stale.Tasks) != 0 {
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
	r := testRequest([]string{one, two, out}, []fileindex.File{a, b, c, d}, b, c, a, d)
	r.Options.Directory, r.Options.Name, r.Options.Structure = out, "{name}.mp4", Flat
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := r.Finalize(preview, Decisions{Default: Replace}); err != nil || len(plan.Tasks) != 1 ||
		plan.Tasks[0].Input.Path != c.Path {
		t.Fatalf("batch Replace bypassed a restriction: %+v, %v", plan, err)
	}
	choices := Decisions{Default: KeepBoth}
	plan, err := r.Finalize(preview, choices)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{a.Path: "movie (4).mp4", b.Path: "movie (5).mp4", c.Path: "movie (3).mp4"}
	if len(plan.Tasks) != len(want) {
		t.Fatalf("final tasks: %+v", plan.Tasks)
	}
	for _, task := range plan.Tasks {
		if task.Output.Path != filepath.Join(out, want[task.Input.Path]) {
			t.Errorf("incorrect numbered target: %+v", task)
		}
		assertMissing(t, task.Output.Path)
	}
	skipped := Decisions{ByInput: map[Selection]Decision{{Path: b.Path, Stamp: b.Stamp}: Skip}}
	plan, err = r.Finalize(preview, skipped)
	if err != nil || len(plan.Tasks) != 1 || plan.Tasks[0].Input.Path != c.Path {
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
			var extra []fileindex.File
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
				extra = append(extra, writeIndexed(t, root, "video.mp4"))
			}
			r := testRequest([]string{root}, append(slices.Clone(extra), input), input)
			r.Options.Name = "{name}.mp4"
			choices := Decisions{Default: KeepBoth, ByInput: make(map[Selection]Decision)}
			if mode == "other selected input" {
				s := Selection{Path: extra[0].Path, Stamp: extra[0].Stamp}
				r.Selected[s.Path] = s.Stamp
				choices.ByInput[s] = Skip
			}
			preview, err := r.Preview()
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range preview.Entries {
				if !slices.Contains(entry.Conflicts, InputTarget) || entry.CanReplace() {
					t.Fatalf("input protection missing: %+v", entry)
				}
			}
			plan, err := r.Finalize(preview, choices)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Tasks) != 1 || plan.Tasks[0].Output.Path != filepath.Join(root, "video (1).mp4") {
				t.Fatalf("could not choose safe numbered path: %+v", plan)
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
	r := testRequest([]string{one}, []fileindex.File{a, b}, a, b)
	r.Options.Directory, r.Options.Name = out, "{name}.mp4"
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range preview.Entries {
		if !slices.Contains(entry.Conflicts, BatchTarget) {
			t.Fatalf("missing file/directory collision: %+v", entry)
		}
	}
	plan, err := r.Finalize(preview, Decisions{Default: KeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tasks) != 2 || plan.Tasks[0].Output.Path != filepath.Join(out, "archive (1).mp4") ||
		plan.Tasks[1].Output.Path != filepath.Join(out, "archive.mp4", "inner (1).mp4") {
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
			r := testRequest([]string{root}, []fileindex.File{input}, input)
			r.Options.Directory = out
			switch mode {
			case "dangling output symlink":
				if err := os.Symlink("absent.mp4", filepath.Join(out, "movie.av1.mp4")); err != nil {
					t.Fatal(err)
				}
			case "symlink parent":
				r.Options.Directory = filepath.Join(out, "link")
				if err := os.Symlink(root, r.Options.Directory); err != nil {
					t.Fatal(err)
				}
			case "file parent":
				r.Options.Directory = filepath.Join(out, "file")
				writeFile(t, r.Options.Directory, "file")
			case "read-only directory":
				if err := os.Chmod(out, 0500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(out, 0700) })
				if filesystem.DirectoryAccess(out, false) == nil {
					t.Skip("current user can write to the read-only directory")
				}
			}
			preview, err := r.Preview()
			if err != nil {
				t.Fatal(err)
			}
			if mode == "read-only directory" && (preview.Entries[0].Output.Exists || preview.Entries[0].Problem != nil) {
				t.Fatalf("preview should report occupancy without checking write access: %+v", preview)
			}
			if plan, err := r.Finalize(preview, Decisions{Default: KeepBoth}); err != nil || len(plan.Tasks) != 0 {
				t.Fatalf("unusable destination was bypassed: %+v, %v", plan, err)
			}
		})
	}
}

func testRequest(roots []string, files []fileindex.File, selected ...fileindex.File) Request {
	r := Request{
		Workspace: NewWorkspace(roots, files),
		Selected:  make(map[string]filesystem.Stamp),
		Options:   Options{Settings: Settings{Name: DefaultTemplate, Structure: Preserve}, Codec: media.AV1},
	}
	for _, file := range selected {
		r.Selected[file.Path] = file.Stamp
	}
	return r
}

func writeIndexed(t *testing.T, root, rel string) fileindex.File {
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
	r := testRequest([]string{one, two}, []fileindex.File{a, b}, a, b)
	r.Options.Directory = out
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range preview.Entries {
		if slices.Contains(e.Conflicts, BatchTarget) != folded {
			t.Fatalf("target collision disagrees with the output filesystem: %+v", e)
		}
	}
	if final, err := r.Finalize(preview, Decisions{Default: KeepBoth}); err != nil || len(final.Tasks) != 2 {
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
	r := testRequest([]string{root}, []fileindex.File{a, b}, a, b)
	r.Options.Directory = out
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range preview.Entries {
		if !slices.Contains(entry.Conflicts, BatchTarget) || entry.CanReplace() {
			t.Fatalf("hard-linked targets accepted replacement: %+v", entry)
		}
	}
	if plan, err := r.Finalize(preview, Decisions{Default: KeepBoth}); err != nil || len(plan.Tasks) != 2 {
		t.Fatalf("could not plan distinct targets: %+v", plan)
	}
}

func TestNewOutputUsesTheCurrentParent(t *testing.T) {
	base := t.TempDir()
	root, out := filepath.Join(base, "input"), filepath.Join(base, "out")
	video := writeIndexed(t, root, "movie.mkv")
	r := testRequest([]string{root}, []fileindex.File{video}, video)
	r.Options.Directory = out
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(out, 0700); err != nil {
		t.Fatal(err)
	}
	plan, err := r.Finalize(preview, Decisions{})
	if err != nil || len(plan.Tasks) != 1 || plan.Tasks[0].Decision != Create ||
		plan.Tasks[0].Output.Slot == preview.Entries[0].Output.Slot || len(plan.Tasks[0].Output.ParentSlots) != 0 {
		t.Fatalf("final plan did not use the newly created parent: %+v, %v", plan, err)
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
	r := testRequest([]string{root}, []fileindex.File{video}, video)
	r.Options.Directory = out
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(out, filepath.Join(base, "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, out); err != nil {
		t.Fatal(err)
	}
	if plan, err := r.Finalize(preview, Decisions{Default: Replace}); err != nil || len(plan.Tasks) != 0 ||
		len(plan.Skipped) != 1 || plan.Skipped[0].Problem == nil || !strings.Contains(plan.Skipped[0].Problem.Error(), "changed since preview") {
		t.Fatalf("existing approval crossed directories: %+v, %v", plan, err)
	}
}
