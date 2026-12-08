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

const probeJSON = `{"streams":[
	{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"avg_frame_rate":"30000/1001"},
	{"index":1,"codec_type":"audio","codec_name":"aac","sample_rate":"48000","channels":2,"channel_layout":"stereo","bit_rate":"128000"}],
	"format":{"format_name":"matroska,webm","duration":"3.5","bit_rate":"512000"}}`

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
	f.fakeProbe(t, "")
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
		"case \"$path\" in */broken.*) echo 'Invalid data found when processing input' >&2; exit 1;; esac\n" +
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

func (f *fixture) refresh(t *testing.T, tool string, updates Updates) map[string]fileindex.File {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	files, err := f.index.Refresh(ctx, f.root, tool, updates)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (f *fixture) snapshot(t *testing.T) store.Snapshot {
	t.Helper()
	snapshot, err := f.db.Load(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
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
	old := f.refresh(t, "", Updates{
		Cached: func(snapshot store.Snapshot) {
			if len(snapshot.Files) != 0 {
				t.Errorf("new index had cached files: %v", snapshot.Files)
			}
		},
	})
	if len(old) != len(keys) {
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
	f.refresh(t, "", Updates{Cached: func(snapshot store.Snapshot) {
		if !reflect.DeepEqual(snapshot.Files, cachedFiles(old)) {
			t.Errorf("cache mismatch: %+v", snapshot.Files)
		}
	}})
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.dbPath); err != nil {
		t.Fatal(err)
	}
	f.open(t)
	if files := f.refresh(t, "", Updates{}); !reflect.DeepEqual(files, old) {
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
	discovered := make(map[string]bool)
	probed := 0
	files := f.refresh(t, f.tool, Updates{
		Discovered: func(file fileindex.File) {
			discovered[file.RelativePath] = true
			if file.Media != nil || file.Kind == fileindex.Video && file.ProbeStatus != fileindex.Pending {
				t.Errorf("premature metadata: %+v", file)
			}
			if calls := f.calls(t); len(calls) != 0 {
				t.Errorf("probe blocked the walk: %v", calls)
			}
		},
		Probed: func(file fileindex.File) {
			probed++
			if len(discovered) != 3 || file.ProbeStatus != fileindex.Ready || file.Media == nil {
				t.Errorf("probe before discovery or without metadata: %+v", file)
			}
			if probed == 1 {
				snapshot := f.snapshot(t)
				if file.RelativePath != "b-fast.mp4" || snapshot.Files["b-fast.mp4"].ProbeStatus != fileindex.Ready ||
					snapshot.Files["a-gated.mp4"].ProbeStatus != fileindex.Pending {
					t.Errorf("first probe was not applied independently: %+v", snapshot.Files)
				}
				if err := os.WriteFile(gate, nil, 0600); err != nil {
					t.Error(err)
				}
			}
		},
	})
	if probed != 2 {
		t.Fatalf("got %d probe updates", probed)
	}
	info := files["a-gated.mp4"].Media
	video := info.Video()
	if info.Format.Name != "matroska,webm" || info.Format.Bitrate != "512000" || info.Duration() != 3.5 ||
		video.Codec != "h264" || video.Width != 1920 || video.Height != 1080 || video.FPS != "30000/1001" ||
		len(info.Streams) != 2 || info.Streams[1].Type != "audio" || info.Streams[1].Codec != "aac" ||
		info.Streams[1].SampleRate != "48000" || info.Streams[1].Channels != 2 {
		t.Fatalf("incomplete A/V metadata: %+v", info)
	}
	calls := len(f.calls(t))
	f.refresh(t, f.tool, Updates{Probed: func(file fileindex.File) { t.Errorf("re-probed unchanged file %s", file.Path) }})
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
	old := f.refresh(t, f.tool, Updates{})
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
	files := f.refresh(t, f.tool, Updates{Probed: func(file fileindex.File) { probed[file.RelativePath] = true }})
	if !reflect.DeepEqual(probed, map[string]bool{"modify.mp4": true, "replace.mp4": true, "new.mov": true}) {
		t.Fatalf("probed %v", probed)
	}
	before, after := old["replace.mp4"].Stamp, files["replace.mp4"].Stamp
	if before.Size != after.Size || before.MTime != after.MTime || before.Identity == after.Identity {
		t.Fatalf("replacement fixture: old %+v, new %+v", before, after)
	}
	if len(files) != 4 || !reflect.DeepEqual(cachedFiles(files), f.snapshot(t).Files) {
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
	f.write(t, "audio-only.mp4", "audio")
	f.write(t, "clip.xml", "xml")
	f.fakeProbe(t, `case "$path" in */audio-only.mp4) printf '%s' '{"streams":[{"codec_type":"audio"}],"format":{"format_name":"mp4"}}'; exit 0;; esac`)
	files := f.refresh(t, filepath.Join(f.root, "no-ffprobe"), Updates{})
	if calls := f.calls(t); len(calls) != 0 || len(files) != 4 || files["good.mp4"].ProbeStatus != fileindex.Pending {
		t.Fatalf("scan without ffprobe: %v, %+v", calls, files)
	}

	files = f.refresh(t, f.tool, Updates{})
	if files["good.mp4"].ProbeStatus != fileindex.Ready || files["clip.xml"].ProbeStatus != "" {
		t.Fatalf("unrelated files were affected: %+v", files)
	}
	for _, key := range []string{"broken.mp4", "audio-only.mp4"} {
		if file := files[key]; file.ProbeStatus != fileindex.Failed || file.ProbeError == "" || file.Media != nil {
			t.Errorf("%s: %+v", key, file)
		}
	}
	if cached := f.snapshot(t).Files; !reflect.DeepEqual(cached, cachedFiles(files)) {
		t.Fatalf("probe status was not persisted: %+v", cached)
	}
	if cached := f.refresh(t, "", Updates{}); !reflect.DeepEqual(cached, files) {
		t.Fatal("missing ffprobe changed the cached probe states")
	}
}

func TestAbortedScansKeepUnobservedCache(t *testing.T) {
	t.Run("cancel during discovery", func(t *testing.T) {
		f := newFixture(t)
		stale := f.write(t, "stale.xml", "stale")
		live := f.write(t, "live.xml", "live")
		old := f.refresh(t, "", Updates{})
		if err := os.Remove(stale); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, err := f.index.Refresh(ctx, f.root, "", Updates{Discovered: func(file fileindex.File) {
			if file.Path == live {
				cancel()
			}
		}})
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(f.snapshot(t).Files, cachedFiles(old)) {
			t.Fatalf("cancelled discovery did not preserve the cache: %v", err)
		}
	})

	t.Run("cancel during probes", func(t *testing.T) {
		f := newFixture(t)
		stale := f.write(t, "stale.xml", "stale")
		f.refresh(t, "", Updates{})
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
		files := f.snapshot(t).Files
		if !errors.Is(err, context.Canceled) || files["stale.xml"].Kind != fileindex.XML ||
			files["a-fast.mp4"].ProbeStatus != fileindex.Ready || files["b-slow.mp4"].ProbeStatus != fileindex.Pending {
			t.Fatalf("cancelled probe cache: %+v, %v", files, err)
		}
	})

	t.Run("missing working directory", func(t *testing.T) {
		f := newFixture(t)
		f.write(t, "cached.mp4", "video")
		old := f.refresh(t, f.tool, Updates{})
		if err := os.Rename(f.root, f.root+"-away"); err != nil {
			t.Fatal(err)
		}
		loaded := false
		_, err := f.index.Refresh(t.Context(), f.root, "", Updates{Cached: func(snapshot store.Snapshot) {
			loaded = reflect.DeepEqual(snapshot.Files, cachedFiles(old))
		}})
		if !errors.Is(err, fs.ErrNotExist) || !loaded || !reflect.DeepEqual(f.snapshot(t).Files, cachedFiles(old)) {
			t.Fatalf("unavailable directory did not preserve the cache: %v", err)
		}
	})

	t.Run("directory read error", func(t *testing.T) {
		f := newFixture(t)
		f.write(t, "a-trigger.xml", "trigger")
		blocked := f.write(t, "z-blocked/cached.mp4", "video")
		old := f.refresh(t, f.tool, Updates{})
		dir := filepath.Dir(blocked)
		_, err := f.index.Refresh(t.Context(), f.root, "", Updates{Discovered: func(file fileindex.File) {
			if file.RelativePath == "a-trigger.xml" {
				// WalkDir already has a DirEntry for z-blocked, whose read
				// must fail when the path disappears.
				if err := os.Rename(dir, dir+"-away"); err != nil {
					t.Error(err)
				}
			}
		}})
		if err == nil || !reflect.DeepEqual(f.snapshot(t).Files, cachedFiles(old)) {
			t.Fatalf("directory I/O error did not preserve the cache: %v", err)
		}
	})

	t.Run("working directory mount mismatch", func(t *testing.T) {
		f := newFixture(t)
		f.write(t, "cached.xml", "cached")
		f.refresh(t, "", Updates{})
		old := f.snapshot(t)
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

func TestProbeDefersChangedVideoAndCompletesOtherFiles(t *testing.T) {
	f := newFixture(t)
	stale := f.write(t, "stale.xml", "cached")
	f.write(t, "changed.mp4", "video")
	f.fakeProbe(t, `echo 'Invalid data found when processing input' >&2; exit 1`)
	before := f.refresh(t, f.tool, Updates{})["changed.mp4"]
	if before.ProbeStatus != fileindex.Failed {
		t.Fatalf("expected a cached failure before retry: %+v", before)
	}
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	f.write(t, "stable.mp4", "video")
	f.fakeProbe(t, `case "$path" in */changed.mp4) printf '%s' '_changed_' >> "$path";; esac`)
	updates := make(map[string]fileindex.File)
	files := f.refresh(t, f.tool, Updates{Probed: func(file fileindex.File) {
		updates[file.RelativePath] = file
	}})
	changed := files["changed.mp4"]
	if changed.Confirmed || changed.ProbeStatus != fileindex.Pending || changed.Media != nil || changed.ProbeError != "" || changed.Stamp != before.Stamp {
		t.Fatalf("changed video retained a stale probe result: %+v", changed)
	}
	if !files["stable.mp4"].Confirmed || files["stable.mp4"].ProbeStatus != fileindex.Ready || len(files) != 2 ||
		!reflect.DeepEqual(files, updates) || !reflect.DeepEqual(cachedFiles(files), f.snapshot(t).Files) {
		t.Fatalf("scan did not finish and save both updates: files %+v, updates %+v", files, updates)
	}

	f.fakeProbe(t, "")
	calls := len(f.calls(t))
	retried := f.refresh(t, f.tool, Updates{})["changed.mp4"]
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
	f.refresh(t, "", Updates{})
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
	cached := f.snapshot(t).Files
	if cached["stale.xml"].Kind != fileindex.XML || cached["stable.mp4"].Media == nil {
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
	f.refresh(t, f.tool, Updates{})
	if err := os.Remove(stale); err != nil {
		t.Fatal(err)
	}
	files := f.refresh(t, f.tool, Updates{})
	if len(files) != 1 || files["clip.webm"].ProbeStatus != fileindex.Ready {
		t.Fatalf("unexpected files: %+v", files)
	}
}
