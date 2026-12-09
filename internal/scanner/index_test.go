package scanner

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"nabe/internal/fileindex"
	"nabe/internal/store"
)

const probeJSON = `{"streams":[{"codec_type":"video","codec_name":"h264"}],"format":{"format_name":"mp4"}}`

type fixture struct {
	root, dbPath, tool, log string
	db                      *store.Store
	index                   *Index
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	f := &fixture{
		root: filepath.Join(base, "work"), dbPath: filepath.Join(base, "index.db"),
		tool: filepath.Join(base, "ffprobe"), log: filepath.Join(base, "probes"),
	}
	if err := os.Mkdir(f.root, 0700); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	t.Cleanup(func() { f.db.Close() })
	return f
}

func (f *fixture) open(t *testing.T) {
	t.Helper()
	var err error
	f.db, err = store.Open(t.Context(), f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	f.index = NewIndex(f.db)
}

func (f *fixture) fakeProbe(t *testing.T, override string) {
	t.Helper()
	script := "#!/bin/sh\nfor arg do path=$arg; done\n" +
		"printf '%s\\n' \"$path\" >> " + shellQuote(f.log) + "\n" + override + "\n" +
		"printf '%s' " + shellQuote(probeJSON) + "\n"
	if err := os.WriteFile(f.tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

func (f *fixture) write(t *testing.T, key, content string) string {
	t.Helper()
	path := filepath.Join(f.root, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *fixture) calls(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(f.log)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.FieldsFunc(string(data), func(r rune) bool { return r == '\n' })
}

func cachedFiles(files map[string]fileindex.File) map[string]fileindex.File {
	snapshot := make(map[string]fileindex.File, len(files))
	for path, file := range files {
		file.Confirmed = false
		snapshot[path] = file
	}
	return snapshot
}

func TestRecursiveFileDiscoveryAndCacheRebuild(t *testing.T) {
	f := newFixture(t)
	keys := []string{"clip.MP4", "clip.mkv", "clip.xml", "clip.nabe.mp4", "nested/take.flv",
		"nested/deep/take.MOV", "nested/a.avi", "nested/b.webm", "nested/c.ts", "nested/d.m4v", "nested/empty.xml"}
	for _, key := range keys {
		f.write(t, key, "")
	}
	f.write(t, "nested/ignore.txt", "ignore")
	if err := os.Symlink(filepath.Join(f.root, "clip.MP4"), filepath.Join(f.root, "alias.mp4")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "outside.mp4"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.root, "linked")); err != nil {
		t.Fatal(err)
	}
	old, err := f.index.Refresh(t.Context(), f.root, "", Updates{
		Cached: func(cached map[string]fileindex.File) {
			if len(cached) != 0 {
				t.Errorf("new index had cached files: %v", cached)
			}
		},
	})
	if err != nil || len(old) != len(keys) {
		t.Fatalf("files = %v", old)
	}
	for _, key := range keys {
		kind, status := fileindex.Video, fileindex.Pending
		if strings.HasSuffix(key, ".xml") {
			kind, status = fileindex.XML, ""
		}
		if file := old[key]; file.Kind != kind || file.ProbeStatus != status || file.RelativePath != key ||
			file.Path != filepath.Join(f.root, filepath.FromSlash(key)) || file.Stamp.Identity == "" || file.Stamp.Size != 0 {
			t.Errorf("%s: %+v", key, file)
		}
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	if _, err := f.index.Refresh(t.Context(), f.root, "", Updates{Cached: func(cached map[string]fileindex.File) {
		if !reflect.DeepEqual(cached, cachedFiles(old)) {
			t.Errorf("cache mismatch: %+v", cached)
		}
	}}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.dbPath); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	if files, err := f.index.Refresh(t.Context(), f.root, "", Updates{}); err != nil || !reflect.DeepEqual(files, old) {
		t.Errorf("recreated index differs: %v", files)
	}
}

func TestDiscoveryAndProbeUpdatesAreIndependentAndIncremental(t *testing.T) {
	f := newFixture(t)
	f.write(t, "a-gated.mp4", "video")
	f.write(t, "b-fast.mp4", "video")
	f.write(t, "c.xml", "<xml/>")
	gate := filepath.Join(t.TempDir(), "allow")
	f.fakeProbe(t, "case \"$path\" in */a-gated.mp4) while [ ! -e "+shellQuote(gate)+" ]; do sleep 0.02; done;; esac")
	var discovery map[string]fileindex.File
	probed := 0
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	f.write(t, "empty/.keep", "")
	files, err := f.index.Refresh(ctx, f.root, f.tool, Updates{
		Discovered: func(files map[string]fileindex.File, folders []string) {
			discovery = files
			if len(files) != 3 || files["a-gated.mp4"].ProbeStatus != fileindex.Pending ||
				!reflect.DeepEqual(folders, []string{filepath.Join(f.root, "empty")}) {
				t.Errorf("unexpected discovery snapshot: %+v, %v", files, folders)
			}
			if calls := f.calls(t); len(calls) != 0 {
				t.Errorf("probe started before discovery completed: %v", calls)
			}
		},
		Probed: func(file fileindex.File) {
			probed++
			if discovery == nil || file.ProbeStatus != fileindex.Ready || file.Media == nil {
				t.Errorf("probe before discovery or without metadata: %+v", file)
			}
			if probed == 1 {
				snapshot, err := f.db.Load(ctx, f.root)
				if err != nil || file.RelativePath != "b-fast.mp4" ||
					snapshot.Files["b-fast.mp4"].ProbeStatus != fileindex.Ready || snapshot.Files["a-gated.mp4"].ProbeStatus != fileindex.Pending {
					t.Errorf("first probe was not applied independently: %+v, %v", snapshot.Files, err)
				}
				if err := os.WriteFile(gate, nil, 0600); err != nil {
					t.Error(err)
				}
			}
		},
	})
	if err != nil || probed != 2 || files["a-gated.mp4"].ProbeStatus != fileindex.Ready {
		t.Fatalf("final scan: %d probe updates, %+v, %v", probed, files, err)
	}
	if discovery["b-fast.mp4"].ProbeStatus != fileindex.Pending {
		t.Fatal("later probe mutated the discovery snapshot")
	}
	calls := len(f.calls(t))
	if _, err := f.index.Refresh(ctx, f.root, f.tool, Updates{}); err != nil {
		t.Fatal(err)
	}
	if got := len(f.calls(t)); got != calls {
		t.Fatalf("ffprobe ran %d extra times", got-calls)
	}
}

func TestChangedFilesInvalidateMetadataAndDeletedFilesArePruned(t *testing.T) {
	f := newFixture(t)
	f.write(t, "modify.mp4", "old")
	replaced := f.write(t, "replace.mp4", "old")
	f.write(t, "delete.mp4", "old")
	f.write(t, "keep.mp4", "keep")
	f.fakeProbe(t, "")
	old, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(replaced)
	if err != nil {
		t.Fatal(err)
	}
	newPath := f.write(t, "replacement", "new")
	if err := os.Chtimes(newPath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(newPath, replaced); err != nil {
		t.Fatal(err)
	}
	f.write(t, "modify.mp4", "modified")
	f.write(t, "new.mov", "new")
	if err := os.Remove(old["delete.mp4"].Path); err != nil {
		t.Fatal(err)
	}
	probed := make(map[string]bool)
	files, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{Probed: func(file fileindex.File) { probed[file.RelativePath] = true }})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(probed, map[string]bool{"modify.mp4": true, "replace.mp4": true, "new.mov": true}) {
		t.Fatalf("probed %v", probed)
	}
	before, after := old["replace.mp4"].Stamp, files["replace.mp4"].Stamp
	if before.Size != after.Size || before.MTime != after.MTime || before.Identity == after.Identity {
		t.Fatalf("replacement fixture: old %+v, new %+v", before, after)
	}
	saved, err := f.db.Load(t.Context(), f.root)
	if err != nil || len(files) != 4 || !reflect.DeepEqual(cachedFiles(files), saved.Files) {
		t.Fatalf("reconciled files: %+v", files)
	}
	if _, exists := files["delete.mp4"]; exists {
		t.Fatal("deleted file is still indexed")
	}
}

func TestMissingProbeAndInvalidVideo(t *testing.T) {
	f := newFixture(t)
	f.write(t, "broken.mp4", "garbage")
	f.write(t, "good.mp4", "video")
	f.write(t, "clip.xml", "xml")
	f.fakeProbe(t, `case "$path" in */broken.mp4) echo 'Invalid data' >&2; exit 1;; esac`)
	files, err := f.index.Refresh(t.Context(), f.root, filepath.Join(f.root, "no-ffprobe"), Updates{})
	if err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(t); len(calls) != 0 || len(files) != 3 || files["good.mp4"].ProbeStatus != fileindex.Pending {
		t.Fatalf("scan without ffprobe: %v, %+v", calls, files)
	}

	files, err = f.index.Refresh(t.Context(), f.root, f.tool, Updates{})
	if err != nil {
		t.Fatal(err)
	}
	if files["good.mp4"].ProbeStatus != fileindex.Ready || files["clip.xml"].ProbeStatus != "" {
		t.Fatalf("unrelated files were affected: %+v", files)
	}
	if file := files["broken.mp4"]; file.ProbeStatus != fileindex.Failed || file.ProbeError == "" || file.Media != nil {
		t.Fatalf("failed probe: %+v", file)
	}
	saved, err := f.db.Load(t.Context(), f.root)
	if err != nil || !reflect.DeepEqual(saved.Files, cachedFiles(files)) {
		t.Fatalf("probe status was not persisted: %+v, %v", saved, err)
	}
	if cached, err := f.index.Refresh(t.Context(), f.root, "", Updates{}); err != nil || !reflect.DeepEqual(cached, files) {
		t.Fatal("missing ffprobe changed the cached probe states")
	}
}

func TestAbortedScansKeepUnobservedCache(t *testing.T) {
	t.Run("cancel after loading cache", func(t *testing.T) {
		f := newFixture(t)
		stale := f.write(t, "stale.xml", "stale")
		old, err := f.index.Refresh(t.Context(), f.root, "", Updates{})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(stale); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, err = f.index.Refresh(ctx, f.root, "", Updates{
			Cached: func(map[string]fileindex.File) { cancel() },
			Discovered: func(map[string]fileindex.File, []string) {
				t.Error("cancelled scan published discoveries")
			},
		})
		saved, loadErr := f.db.Load(t.Context(), f.root)
		if !errors.Is(err, context.Canceled) || loadErr != nil || !reflect.DeepEqual(saved.Files, cachedFiles(old)) {
			t.Fatalf("cancelled discovery did not preserve the cache: %v, %v", err, loadErr)
		}
	})

	t.Run("cancel during probes", func(t *testing.T) {
		f := newFixture(t)
		stale := f.write(t, "stale.xml", "stale")
		if _, err := f.index.Refresh(t.Context(), f.root, "", Updates{}); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(stale); err != nil {
			t.Fatal(err)
		}
		f.write(t, "a-fast.mp4", "fast")
		f.write(t, "b-slow.mp4", "slow")
		f.fakeProbe(t, `case "$path" in */b-slow.mp4) exec sleep 30;; esac`)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, err := f.index.Refresh(ctx, f.root, f.tool, Updates{Probed: func(file fileindex.File) {
			if file.RelativePath == "a-fast.mp4" {
				cancel()
			}
		}})
		saved, loadErr := f.db.Load(t.Context(), f.root)
		files := saved.Files
		if loadErr != nil || !errors.Is(err, context.Canceled) || files["stale.xml"].Kind != fileindex.XML ||
			files["a-fast.mp4"].ProbeStatus != fileindex.Ready || files["b-slow.mp4"].ProbeStatus != fileindex.Pending {
			t.Fatalf("cancelled probe cache: %+v, %v, %v", files, err, loadErr)
		}
	})

	t.Run("missing working directory", func(t *testing.T) {
		f := newFixture(t)
		f.write(t, "cached.mp4", "video")
		f.fakeProbe(t, "")
		old, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(f.root, f.root+"-away"); err != nil {
			t.Fatal(err)
		}
		loaded := false
		_, err = f.index.Refresh(t.Context(), f.root, "", Updates{Cached: func(cached map[string]fileindex.File) {
			loaded = reflect.DeepEqual(cached, cachedFiles(old))
		}})
		if !errors.Is(err, fs.ErrNotExist) || !loaded {
			t.Fatalf("unavailable directory did not preserve the cache: %v", err)
		}
	})

	t.Run("working directory mount mismatch", func(t *testing.T) {
		f := newFixture(t)
		f.write(t, "cached.xml", "cached")
		if _, err := f.index.Refresh(t.Context(), f.root, "", Updates{}); err != nil {
			t.Fatal(err)
		}
		old, err := f.db.Load(t.Context(), f.root)
		if err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(t.TempDir(), "other")
		if err := os.Mkdir(other, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.SaveDiscovery(t.Context(), other, "different volume", store.Snapshot{}, old.Files); err != nil {
			t.Fatal(err)
		}
		if _, err := f.index.Refresh(t.Context(), other, "", Updates{}); !errors.Is(err, ErrVolumeChanged) {
			t.Fatalf("mounted filesystem mismatch accepted: %v", err)
		}
		snapshot, err := f.db.Load(t.Context(), other)
		if err != nil || len(snapshot.Files) != 1 {
			t.Fatalf("volume mismatch removed cached files: %+v, %v", snapshot, err)
		}
	})
}

func TestWalkReportsInterruptedDiscovery(t *testing.T) {
	for _, failure := range []string{"cancelled", "directory disappeared"} {
		t.Run(failure, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "a-trigger.xml"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			child := filepath.Join(root, "z-more")
			if err := os.Mkdir(child, 0700); err != nil {
				t.Fatal(err)
			}
			start, err := os.Stat(root)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			w := walk{root: root, start: start}
			want := error(context.Canceled)
			err = w.discover(ctx, func(file fileindex.File) {
				if file.RelativePath != "a-trigger.xml" {
					t.Errorf("unexpected observation: %+v", file)
				}
				if failure == "cancelled" {
					cancel()
					return
				}
				want = fs.ErrNotExist
				// WalkDir already read the root and has a DirEntry for child.
				if err := os.Rename(child, child+"-away"); err != nil {
					t.Error(err)
				}
			})
			if !errors.Is(err, want) {
				t.Fatalf("expected %v during discovery, got %v", want, err)
			}
		})
	}
}

func TestProbeDefersChangedVideoAndCompletesOtherFiles(t *testing.T) {
	f := newFixture(t)
	stale := f.write(t, "stale.xml", "cached")
	f.write(t, "changed.mp4", "video")
	f.fakeProbe(t, `echo 'Invalid data found when processing input' >&2; exit 1`)
	initial, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{})
	if err != nil {
		t.Fatal(err)
	}
	before := initial["changed.mp4"]
	if before.ProbeStatus != fileindex.Failed {
		t.Fatalf("expected a cached failure before retry: %+v", before)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	f.write(t, "stable.mp4", "video")
	f.fakeProbe(t, `case "$path" in */changed.mp4) printf '%s' '_changed_' >> "$path";; esac`)
	updates := make(map[string]fileindex.File)
	files, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{Probed: func(file fileindex.File) {
		updates[file.RelativePath] = file
	}})
	if err != nil {
		t.Fatal(err)
	}
	changed := files["changed.mp4"]
	if changed.Confirmed || changed.ProbeStatus != fileindex.Pending || changed.Media != nil || changed.ProbeError != "" || changed.Stamp != before.Stamp {
		t.Fatalf("changed video retained a stale probe result: %+v", changed)
	}
	saved, err := f.db.Load(t.Context(), f.root)
	if err != nil || !files["stable.mp4"].Confirmed || files["stable.mp4"].ProbeStatus != fileindex.Ready || len(files) != 2 ||
		!reflect.DeepEqual(files, updates) || !reflect.DeepEqual(cachedFiles(files), saved.Files) {
		t.Fatalf("scan did not finish and save both updates: files %+v, updates %+v", files, updates)
	}

	f.fakeProbe(t, "")
	calls := len(f.calls(t))
	second, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{})
	if err != nil {
		t.Fatal(err)
	}
	retried := second["changed.mp4"]
	if retried.ProbeStatus != fileindex.Ready || retried.Media == nil || retried.Stamp.Size <= before.Stamp.Size {
		t.Fatalf("next scan did not probe the changed file: %+v", retried)
	}
	if extra := f.calls(t)[calls:]; !reflect.DeepEqual(extra, []string{changed.Path}) {
		t.Fatalf("unexpected repeat probes: %v", extra)
	}
}

func TestDisappearingVideoDoesNotCancelOtherProbes(t *testing.T) {
	f := newFixture(t)
	stale := f.write(t, "stale.xml", "cached")
	if _, err := f.index.Refresh(t.Context(), f.root, "", Updates{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	f.write(t, "vanishing.mp4", "video")
	f.write(t, "stable.mp4", "video")
	f.fakeProbe(t, `case "$path" in */vanishing.mp4) rm -- "$path";; esac`)
	probed := make(map[string]fileindex.File)
	_, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{Probed: func(file fileindex.File) {
		probed[file.RelativePath] = file
	}})
	if err == nil || probed["vanishing.mp4"].Confirmed || probed["vanishing.mp4"].ProbeStatus != fileindex.Pending ||
		probed["stable.mp4"].ProbeStatus != fileindex.Ready {
		t.Fatalf("changed directory entries should preserve cache and let probes finish: %+v, %v", probed, err)
	}
	saved, err := f.db.Load(t.Context(), f.root)
	cached := saved.Files
	if err != nil || cached["stale.xml"].Kind != fileindex.XML || cached["stable.mp4"].Media == nil {
		t.Fatalf("changed directory entries lost cached files or a valid probe: %+v", cached)
	}
}

func TestConcurrentDirectoryScansShareProbeSlots(t *testing.T) {
	f := newFixture(t)
	release := filepath.Join(filepath.Dir(f.tool), "release-probes")
	f.fakeProbe(t, "while [ ! -f "+shellQuote(release)+" ]; do sleep 0.01; done")
	const dirCount = probeConcurrency + 2
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	results := make(chan error, dirCount)
	running := 0
	defer func() {
		cancel()
		for range running {
			<-results
		}
	}()
	for range dirCount {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "same.mp4"), []byte("video"), 0600); err != nil {
			t.Fatal(err)
		}
		running++
		go func() {
			files, err := f.index.Refresh(ctx, root, f.tool, Updates{})
			if err == nil && files["same.mp4"].ProbeStatus != fileindex.Ready {
				err = errors.New("probe did not finish")
			}
			results <- err
		}()
	}
	deadline := time.After(5 * time.Second)
	for len(f.calls(t)) < probeConcurrency {
		select {
		case <-deadline:
			t.Fatal("scans did not use the available probe slots")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// The first probes stay blocked while the other directory scans reach the limiter.
	time.Sleep(150 * time.Millisecond)
	if calls := f.calls(t); len(calls) != probeConcurrency {
		t.Fatalf("started %d probes while only %d slots were available", len(calls), probeConcurrency)
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for running > 0 {
		err := <-results
		running--
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls := f.calls(t); len(calls) != dirCount {
		t.Fatalf("expected one probe for each directory: %v", calls)
	}
}

func TestSQLiteJournalInsideWorkingDirectoryDoesNotInterruptScan(t *testing.T) {
	f := newFixture(t)
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	f.dbPath = filepath.Join(f.root, "index.db")
	f.open(t)
	stale := f.write(t, "stale.xml", "xml")
	f.write(t, "clip.webm", "video")
	f.fakeProbe(t, "")
	if _, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	files, err := f.index.Refresh(t.Context(), f.root, f.tool, Updates{})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files["clip.webm"].ProbeStatus != fileindex.Ready {
		t.Fatalf("unexpected files: %+v", files)
	}
}
