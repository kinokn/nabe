package export

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

func TestPlanUsesOnlyCurrentMatchingSelections(t *testing.T) {
	base := t.TempDir()
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	ok := writeIndexed(t, one, "movie.mkv")
	ok.ProbeStatus = fileindex.Ready
	ok.Media = &media.Info{Streams: []media.Stream{{Type: "video", Codec: "av1"}}}
	cache := writeIndexed(t, two, "movie.mkv")
	cache.Confirmed = false
	unselected := writeIndexed(t, one, "unselected.mp4")
	unknown := writeIndexed(t, one, "unknown.mkv")
	changed := writeIndexed(t, one, "changed.mkv")
	r := testRequest([]string{one, two}, []fileindex.File{ok, cache, unselected, unknown, changed},
		ok, cache, unknown, changed)
	r.Filter, _ = (InputFilter{Include: []string{"*.mkv"}, Codec: []string{"av1"}}).Compile()
	before, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	if entry := entryFor(t, before, ok.Path); entry.Decision != Create {
		t.Fatalf("valid AV1 to AV1 preview: %+v", entry)
	}
	if entry := entryFor(t, before, cache.Path); entry.Decision != Skip || !strings.Contains(entry.Problem, "unconfirmed") {
		t.Fatalf("cached selection: %+v", entry)
	}
	if entry := entryFor(t, before, unknown.Path); entry.Decision != Skip || entry.Match.Status != Waiting {
		t.Fatalf("waiting selection: %+v", entry)
	}
	if len(before.Tasks) != 0 || len(before.Entries) != 4 {
		t.Fatalf("preview includes unselected tasks: %+v", before)
	}
	writeFile(t, changed.Path+".incoming", "replacement")
	if err := os.Rename(changed.Path+".incoming", changed.Path); err != nil {
		t.Fatal(err)
	}
	replacement := changed
	replacement.Stamp, err = filesystem.ReadStamp(changed.Path)
	if err != nil {
		t.Fatal(err)
	}
	replacement.ProbeStatus, replacement.Media = ok.ProbeStatus, ok.Media
	r.Workspace.Files = []fileindex.File{ok, cache, unselected, unknown, replacement, writeIndexed(t, one, "newly-discovered.mkv")}
	final, err := r.Finalize(before, Decisions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(final.Tasks) != 1 || final.Tasks[0].Input.Path != ok.Path || final.Tasks[0].OutputPath != filepath.Join(one, "movie.av1.mp4") {
		t.Fatalf("final tasks: %+v", final.Tasks)
	}
	if e := entryFor(t, final, changed.Path); !strings.Contains(e.Problem, "has changed") {
		t.Fatalf("old selection transferred to replacement: %+v", e)
	}
	r.Options.Codec = media.HEVC
	r.Options.Name = "other.mp4"
	if final.Tasks[0].Options.Codec != media.AV1 || final.Tasks[0].Options.Name != DefaultTemplate ||
		final.Tasks[0].Input.Stamp != ok.Stamp {
		t.Fatalf("task did not preserve its plan snapshot: %+v", final.Tasks[0])
	}
	if _, err := r.Finalize(before, Decisions{}); err == nil {
		t.Fatal("finalized a preview with obsolete settings")
	}
	assertMissing(t, final.Tasks[0].OutputPath)
}

func TestExistingTargetDecisionsAndStalePreview(t *testing.T) {
	base := t.TempDir()
	one, output := filepath.Join(base, "one"), filepath.Join(base, "outside")
	a := writeIndexed(t, one, "a.mkv")
	b := writeIndexed(t, one, "b.mkv")
	toA, toB := filepath.Join(output, "a.av1.mp4"), filepath.Join(output, "b.av1.mp4")
	writeFile(t, toA, "old a")
	writeFile(t, toB, "old b")
	r := testRequest([]string{one}, []fileindex.File{a, b}, b, a)
	r.Options.Directory = output
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range preview.Entries {
		if entry.Standard.State != Regular || entry.Decision != Skip || !slices.Equal(entry.Allowed, []Decision{Skip, Replace, KeepBoth}) {
			t.Fatalf("unindexed existing target: %+v", entry)
		}
	}
	if plan, err := r.Finalize(preview, Decisions{}); err != nil || len(plan.Tasks) != 0 {
		t.Fatalf("default unexpectedly overwrites a target: %+v", plan.Tasks)
	}
	choices := Decisions{Default: Replace, ByInput: map[Selection]Decision{Selection{Path: b.Path, Stamp: b.Stamp}: KeepBoth}}
	result, err := r.Finalize(preview, choices)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Tasks) != 2 || result.Tasks[0].OutputPath != toA || result.Tasks[0].Decision != Replace ||
		!sameTarget(result.Tasks[0].Output, preview.Entries[0].Standard) || result.Tasks[1].OutputPath != filepath.Join(output, "b.av1 (1).mp4") ||
		result.Tasks[1].Output.State != Missing || result.Tasks[1].Output.observed.Slot == "" || !sameTarget(result.Tasks[1].Standard, preview.Entries[1].Standard) {
		t.Fatalf("final targets: %+v", result)
	}
	assertContents(t, toA, "old a")
	assertContents(t, toB, "old b")
	assertMissing(t, result.Tasks[1].OutputPath)
	writeFile(t, toA, "new contents")
	stale, err := r.Finalize(preview, choices)
	if err != nil {
		t.Fatal(err)
	}
	if len(stale.Tasks) != 1 || stale.Tasks[0].Input.Path != b.Path ||
		!strings.Contains(entryFor(t, stale, a.Path).Problem, "changed since preview") {
		t.Fatalf("stale confirmation allowed replacement: %+v", stale)
	}
	assertContents(t, toA, "new contents")
}

func TestKeepBothReservesDiskInputsAndStandardTargets(t *testing.T) {
	base := t.TempDir()
	one, two, out := filepath.Join(base, "one"), filepath.Join(base, "two"), filepath.Join(base, "out")
	a := writeIndexed(t, one, "movie.mkv")
	b := writeIndexed(t, two, "movie.mkv")
	c := writeIndexed(t, one, "movie (3).mkv")
	d := writeIndexed(t, out, "movie (2).mp4")
	d.Confirmed = false
	writeFile(t, filepath.Join(out, "movie (1).mp4"), "already on disk")
	r := testRequest([]string{one, two, out}, []fileindex.File{a, b, c, d}, b, c, a, d)
	r.Options.Directory, r.Options.Name, r.Options.Structure = out, "{name}.mp4", Flat
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []fileindex.File{a, b} {
		entry := entryFor(t, preview, file.Path)
		if !slices.Equal(entry.Conflicts, []Conflict{BatchTarget}) || !slices.Equal(entry.Allowed, []Decision{Skip, KeepBoth}) {
			t.Fatalf("duplicate standard target: %+v", entry)
		}
	}
	if plan, err := r.Finalize(preview, Decisions{Default: Replace}); err != nil || len(plan.Tasks) != 1 ||
		!strings.Contains(entryFor(t, plan, a.Path).Problem, "unavailable") {
		t.Fatalf("batch Replace bypassed a restriction: %+v", plan)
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
		if task.OutputPath != filepath.Join(out, want[task.Input.Path]) {
			t.Errorf("incorrect numbered target: %+v", task)
		}
		assertMissing(t, task.OutputPath)
	}
	slices.Reverse(r.Selected)
	reordered, err := r.Finalize(preview, choices)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.Tasks, reordered.Tasks) {
		t.Fatalf("numbering depends on selection order: %+v vs %+v", plan.Tasks, reordered.Tasks)
	}
	skipped := Decisions{ByInput: map[Selection]Decision{Selection{Path: b.Path, Stamp: b.Stamp}: Skip}}
	plan, err = r.Finalize(preview, skipped)
	if err != nil {
		t.Fatal(err)
	}
	if entry := entryFor(t, plan, a.Path); entry.Decision != Create || entry.OutputPath != filepath.Join(out, "movie.mp4") {
		t.Fatalf("explicit skip failed to release standard path: %+v", entry)
	}
	assertContents(t, d.Path, "media")
	assertContents(t, filepath.Join(out, "movie (1).mp4"), "already on disk")
}

func TestInputAndHardLinkConflicts(t *testing.T) {
	for _, mode := range []string{"self", "hard-link-self", "other selected input"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			input := writeIndexed(t, root, "video.mkv")
			out := filepath.Join(root, "video.mp4")
			var extra []fileindex.File
			want := SameInput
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
				want = OtherInput
			}
			r := testRequest([]string{root}, append(slices.Clone(extra), input), input)
			r.Options.Name = "{name}.mp4"
			choices := Decisions{Default: KeepBoth, ByInput: make(map[Selection]Decision)}
			if mode == "other selected input" {
				s := Selection{Path: extra[0].Path, Stamp: extra[0].Stamp}
				r.Selected = append(r.Selected, s)
				choices.ByInput[s] = Skip
			}
			preview, err := r.Preview()
			if err != nil {
				t.Fatal(err)
			}
			entry := entryFor(t, preview, input.Path)
			if !slices.Contains(entry.Conflicts, want) || slices.Contains(entry.Allowed, Replace) {
				t.Fatalf("input protection missing: %+v", entry)
			}
			plan, err := r.Finalize(preview, choices)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Tasks) != 1 || plan.Tasks[0].OutputPath != filepath.Join(root, "video (1).mp4") {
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
	if len(plan.Tasks) != 2 || entryFor(t, plan, a.Path).OutputPath != filepath.Join(out, "archive (1).mp4") ||
		entryFor(t, plan, b.Path).OutputPath != filepath.Join(out, "archive.mp4", "inner (1).mp4") {
		t.Fatalf("could not resolve file/directory collision: %+v", plan)
	}
	assertMissing(t, out)
}

func TestUnsafeOutputAndNumberedOccupancy(t *testing.T) {
	for _, mode := range []string{"directory target", "symlink target", "dangling target", "parent file", "parent symlink", "denied", "unsafe numbered leaf"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			one, out := filepath.Join(base, "in"), filepath.Join(base, "out")
			input := writeIndexed(t, one, "movie.mkv")
			target := filepath.Join(out, "movie.av1.mp4")
			if err := os.MkdirAll(out, 0700); err != nil {
				t.Fatal(err)
			}
			r := testRequest([]string{one}, []fileindex.File{input}, input)
			r.Options.Directory = out
			var earlier filesystem.Stamp
			switch mode {
			case "directory target":
				if err := os.Mkdir(target, 0700); err != nil {
					t.Fatal(err)
				}
			case "symlink target":
				if err := os.Symlink(input.Path, target); err != nil {
					t.Fatal(err)
				}
				stamp, err := filesystem.ReadStamp(input.Path)
				if err != nil {
					t.Fatal(err)
				}
				earlier = stamp
			case "dangling target":
				if err := os.Symlink(filepath.Join(out, "missing.mp4"), target); err != nil {
					t.Fatal(err)
				}
			case "parent file":
				r.Options.Directory = filepath.Join(out, "occupant", "below")
				writeFile(t, filepath.Join(out, "occupant"), "file, not folder")
			case "parent symlink":
				alias := filepath.Join(out, "link")
				if err := os.Symlink(one, alias); err != nil {
					t.Fatal(err)
				}
				r.Options.Directory = alias
			case "denied":
				if err := os.Chmod(out, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(out, 0700) })
				if _, err := os.Lstat(target); !errors.Is(err, fs.ErrPermission) {
					t.Skip("current user can inspect a directory with no permissions")
				}
			case "unsafe numbered leaf":
				writeFile(t, target, "existing")
				if err := os.Mkdir(filepath.Join(out, "movie.av1 (1).mp4"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(input.Path, filepath.Join(out, "movie.av1 (2).mp4")); err != nil {
					t.Fatal(err)
				}
			}
			preview, err := r.Preview()
			if err != nil {
				t.Fatal(err)
			}
			plan, err := r.Finalize(preview, Decisions{Default: KeepBoth})
			if err != nil {
				t.Fatal(err)
			}
			entry := entryFor(t, plan, input.Path)
			switch mode {
			case "unsafe numbered leaf":
				if got := entry.OutputPath; got != filepath.Join(out, "movie.av1 (3).mp4") {
					t.Fatalf("failed to avoid occupied numbered targets: %+v", entry)
				}
			case "denied":
				if entry.Standard.State != Unknown || len(plan.Tasks) != 0 || !slices.Equal(entry.Allowed, []Decision{Skip}) {
					t.Fatalf("access failure treated as available: %+v", entry)
				}
			default:
				if entry.Standard.State != Unsafe || len(plan.Tasks) != 0 || !slices.Equal(entry.Allowed, []Decision{Skip}) {
					t.Fatalf("unsafe target was bypassed: %+v", entry)
				}
			}
			if earlier.Identity != "" {
				stamp, err := filesystem.ReadStamp(input.Path)
				if err != nil || stamp != earlier {
					t.Fatalf("planning changed the input behind a symlink: %v", err)
				}
			}
		})
	}
}

func testRequest(roots []string, files []fileindex.File, selected ...fileindex.File) Request {
	r := Request{
		Workspace: Workspace{Directories: roots, Files: files},
		Options:   Options{Settings: Settings{Name: DefaultTemplate, Structure: Preserve}, Codec: media.AV1},
	}
	for _, file := range selected {
		r.Selected = append(r.Selected, Selection{Path: file.Path, Stamp: file.Stamp})
	}
	return r
}

func entryFor(t *testing.T, plan Plan, path string) Entry {
	t.Helper()
	for _, entry := range plan.Entries {
		if entry.Selection.Path == path {
			return entry
		}
	}
	t.Fatalf("missing entry for %s", path)
	return Entry{}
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
		if !slices.Contains(entry.Conflicts, BatchTarget) || slices.Contains(entry.Allowed, Replace) {
			t.Fatalf("hard-linked targets accepted replacement: %+v", entry)
		}
	}
	if plan, err := r.Finalize(preview, Decisions{Default: KeepBoth}); err != nil || len(plan.Tasks) != 2 {
		t.Fatalf("could not plan distinct targets: %+v", plan)
	}
}

func TestOrdinaryExportIgnoresPotentialXML(t *testing.T) {
	root := t.TempDir()
	video := writeIndexed(t, root, "movie.mkv")
	xml := writeIndexed(t, root, "movie.xml")
	r := testRequest([]string{root}, []fileindex.File{video, xml}, video)
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(xml.Path); err != nil {
		t.Fatal(err)
	}
	// The index still sees the original XML. A plain export only uses the video.
	plan, err := r.Finalize(preview, Decisions{})
	if err != nil || len(plan.Tasks) != 1 || plan.Tasks[0].Input.Path != video.Path {
		t.Fatalf("potential XML blocked the ordinary export: %+v, %v", plan, err)
	}
}

func TestPreviewDetectsOutputDirectoryChanges(t *testing.T) {
	for _, scenario := range []string{"directory replaced", "missing directory created"} {
		t.Run(scenario, func(t *testing.T) {
			base := t.TempDir()
			root, out := filepath.Join(base, "input"), filepath.Join(base, "out")
			video := writeIndexed(t, root, "movie.mkv")
			if scenario == "directory replaced" {
				if err := os.Mkdir(out, 0700); err != nil {
					t.Fatal(err)
				}
			}

			r := testRequest([]string{root}, []fileindex.File{video}, video)
			r.Options.Directory = out
			preview, err := r.Preview()
			if err != nil || len(preview.Entries) != 1 || preview.Entries[0].Decision != Create {
				t.Fatalf("expected a new output at preview: %+v, %v", preview, err)
			}
			if scenario == "directory replaced" {
				if err := os.Rename(out, filepath.Join(base, "old-out")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(out, 0700); err != nil {
				t.Fatal(err)
			}
			if final, err := r.Finalize(preview, Decisions{}); err != nil || len(final.Tasks) != 0 ||
				!strings.Contains(final.Entries[0].Problem, "changed since preview") {
				t.Fatalf("review carried over to a new directory: %+v, %v", final, err)
			}
		})
	}
}
