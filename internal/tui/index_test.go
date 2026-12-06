package tui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/scanner"
	"nabe/internal/store"

	tea "github.com/charmbracelet/bubbletea"
)

func TestPublishRequiresValidatedOutput(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		redo, overwrite, invalid bool
		occupiedDuringEncode     bool
	}{
		{name: "new output"},
		{name: "invalid replacement", redo: true, overwrite: true, invalid: true},
		{name: "approved replacement", redo: true, overwrite: true},
		{name: "numbered copy", redo: true},
		{name: "name occupied during encoding", occupiedDuringEncode: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, i := testIndex(t)
			c.OverwriteOutput = tc.overwrite
			source := filepath.Join(c.Source, "房间", "clip.flv")
			dir := filepath.Join(c.Output, "房间")
			output := filepath.Join(dir, "clip.mp4")
			expectedFiles := map[string]string{}
			testFile(t, source, "input", 48*time.Hour)
			request := encodeRequest{path: source}
			if tc.redo {
				testFile(t, output, "old output", 0)
				expectedFiles["clip.mp4"] = "old output"
				info, err := filesystem.Regular(output)
				if err != nil {
					t.Fatal(err)
				}
				request.result, request.previous = output, info
			}
			expectedDestination := output
			if tc.redo && !tc.overwrite {
				testFile(t, filepath.Join(dir, "CLIP (1).MP4"), "another copy", 0)
				expectedFiles["CLIP (1).MP4"] = "another copy"
				testFile(t, filepath.Join(filepath.Dir(source), "clip (2).flv"), "another recording", 48*time.Hour)
				expectedDestination = filepath.Join(dir, "clip (3).mp4")
			}
			ffmpeg := `#!/bin/sh
for output do :; done
printf '%s' 'new output' > "$output"
`
			if tc.occupiedDuringEncode {
				ffmpeg += `printf '%s' 'late arrival' > "${output%/*}/clip.mp4"` + "\n"
				expectedFiles["clip.mp4"] = "late arrival"
				expectedDestination = filepath.Join(dir, "clip (1).mp4")
			}
			testFile(t, c.Tool("ffmpeg"), ffmpeg, 0)
			if err := os.Chmod(c.Tool("ffmpeg"), 0700); err != nil {
				t.Fatal(err)
			}
			if tc.invalid {
				// Inspect the original and prior output normally, but return the wrong
				// dimensions for the staged replacement.
				testFile(t, c.Tool("ffprobe"), `#!/bin/sh
for path do :; done
case "$path" in *.partial.mp4) width=1280 ;; *) width=1920 ;; esac
printf '{"streams":[{"codec_type":"video","codec_name":"av1","width":%s,"height":1080}]}\n' "$width"
`, 0)
			}
			var cached bool
			destination, size, err := encodeRecording(context.Background(), c, i, request,
				c.Layout().Temp(), io.Discard, make(chan taskUpdate, 16), nil, func(_, _, _ filesystem.Stamp) { cached = true })
			if tc.invalid {
				if err == nil || !strings.Contains(err.Error(), "dimensions validation") || destination != "" || size != 0 {
					t.Fatalf("invalid output reported as published: %q %d %v", destination, size, err)
				}
			} else {
				if err != nil || destination != expectedDestination || size != int64(len("new output")) {
					t.Fatalf("publication failed: %q %d %v; want %q", destination, size, err, expectedDestination)
				}
				expectedFiles[filepath.Base(destination)] = "new output"
			}
			if cached != (!tc.invalid && expectedDestination == output) {
				t.Fatalf("unexpected canonical index update: %v", cached)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != len(expectedFiles) {
				t.Fatalf("publication left unexpected paths: %v %v", entries, err)
			}
			for file, want := range expectedFiles {
				if actual, err := os.ReadFile(filepath.Join(dir, file)); err != nil || string(actual) != want {
					t.Errorf("%s contents = %q, %v; want %q", file, actual, err, want)
				}
			}
		})
	}
}

func TestIndexOpenRecoversTasksAfterBatchLockIsReleased(t *testing.T) {
	ctx := context.Background()
	c, i := testIndex(t)
	db := i.Store()
	roots := scanner.Roots(c)
	ids, err := db.Queue(ctx, roots, []store.Task{{Path: "running.flv"}, {Path: "queued.flv"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.StartTask(ctx, ids[0], "attempt.log", time.Now()); err != nil {
		t.Fatal(err)
	}
	assertReopenedStatuses := func(want map[string]string) {
		t.Helper()
		reopened, err := scanner.Open(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		tasks, err := reopened.Store().Latest(ctx, roots, "")
		if err != nil || len(tasks) != len(want) {
			t.Fatalf("reopened tasks: %+v %v", tasks, err)
		}
		for _, task := range tasks {
			if task.Status != want[task.Path] {
				t.Errorf("%s: status = %q; want %q", task.Path, task.Status, want[task.Path])
			}
		}
	}
	func() {
		lock, err := filesystem.LockBatch(c.Layout().Temp())
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		assertReopenedStatuses(map[string]string{"running.flv": "running", "queued.flv": "queued"})
	}()
	assertReopenedStatuses(map[string]string{"running.flv": "interrupted", "queued.flv": "interrupted"})
}

func testIndex(t *testing.T) (config.Settings, *scanner.Index) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses Linux shell tools")
	}
	c := testWorkspace(t)
	c.Tools = filepath.Join(c.Base, "tools")
	c.DatabaseFile = filepath.Join(c.Tools, "cache #录制?.sqlite3")
	probe := `#!/bin/sh
printf '%s\n' probe >> '` + filepath.Join(c.Base, "probe.count") + `'
if [ -f '` + filepath.Join(c.Base, "probe.fail") + `' ]; then
  printf '%s\n' 'Input/output error' >&2
  exit 1
fi
printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1","width":1920,"height":1080,"avg_frame_rate":"60/1"}],"format":{"duration":"10"}}'
`
	testFile(t, c.Tool("ffprobe"), probe, 0)
	if err := os.Chmod(c.Tool("ffprobe"), 0700); err != nil {
		t.Fatal(err)
	}
	i := openTestIndex(t, c)
	return c, i
}

func openTestIndex(t *testing.T, c config.Settings) *scanner.Index {
	t.Helper()
	index, err := scanner.Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.Close() })
	return index
}

func scanIndex(t *testing.T, i *scanner.Index, c config.Settings, directory string, rebuild bool) (scanMsg, scanMsg) {
	t.Helper()
	ch := make(chan scanMsg, 8)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go scanDirectory(ctx, i, c, directory, rebuild, ch)
	cached, ok := <-ch
	if !ok || cached.tree == nil || cached.done || cached.cacheErr != nil {
		t.Fatalf("expected cached snapshot first: %+v", cached)
	}
	for msg := range ch {
		if msg.done {
			if msg.cacheErr != nil {
				t.Fatal(msg.cacheErr)
			}
			return cached, msg
		}
	}
	t.Fatal("missing scan result")
	return scanMsg{}, scanMsg{}
}

func probesRun(t *testing.T, c config.Settings) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(c.Base, "probe.count"))
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "probe\n")
}

func TestIndexIncrementalAndLazyMetadata(t *testing.T) {
	ctx := context.Background()
	c, i := testIndex(t)
	a := filepath.Join(c.Source, "录制", "a.flv")
	b := filepath.Join(c.Source, "other", "b.flv")
	out, _ := c.OutputPath(a)
	for _, path := range []string{a, b, out} {
		testFile(t, path, "original bytes", 48*time.Hour)
	}
	cached, live := scanIndex(t, i, c, c.Source, false)
	if cached.tree.stats.total != 0 || live.err != nil || live.tree.stats.done != 1 || probesRun(t, c) != 1 {
		t.Fatalf("cold scan should probe only the output: %+v, %+v", cached, live)
	}
	r := *live.index[a].file
	for range 2 {
		info, err := i.SourceMedia(ctx, c, r.Source, true)
		if err != nil || info.Video().FPS != "60/1" {
			t.Fatalf("video metadata: %+v %v", info, err)
		}
	}
	if probesRun(t, c) != 2 {
		t.Fatal("metadata should have been probed once")
	}
	reopen := openTestIndex(t, c)
	cached, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || cached.tree.stats.done != 1 || live.tree.stats.total != 1 || probesRun(t, c) != 2 {
		t.Fatalf("warm subtree scan should reuse the verdict: %+v, %+v", cached, live)
	}
	if info, err := reopen.SourceMedia(ctx, c, cached.index[a].file.Source, false); err != nil || info.Video().Width != 1920 {
		t.Fatalf("offline metadata cache miss: %+v %v", info, err)
	}
	// Same-size source rewrite changes mtime and invalidates details, with no effect on the output verdict.
	testFile(t, a, "updated bytes!", 72*time.Hour)
	_, live = scanIndex(t, reopen, c, c.Source, false)
	if live.err != nil || live.tree.stats.done != 1 || probesRun(t, c) != 2 {
		t.Fatal("changed input triggered an output probe")
	}
	current := *live.index[a].file
	data, err := reopen.Store().Metadata(ctx, scanner.Roots(c), filesystem.RelativeKey(c.Source, a), r.Source.Stamp)
	if err != nil || data != nil || current.Source.Stamp == r.Source.Stamp {
		t.Fatalf("source metadata should be invalidated: %q %v", data, err)
	}
	if _, err := reopen.SourceMedia(ctx, c, current.Source, true); err != nil || probesRun(t, c) != 3 {
		t.Fatalf("changed source should be probed on demand: %v", err)
	}
	testFile(t, out, "new output file", 48*time.Hour)
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || live.tree.stats.done != 1 || probesRun(t, c) != 4 {
		t.Fatal("changed output did not trigger a probe")
	}
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), true)
	data, err = reopen.Store().Metadata(ctx, scanner.Roots(c), filesystem.RelativeKey(c.Source, a), current.Source.Stamp)
	if live.err != nil || err != nil || data != nil || probesRun(t, c) != 5 {
		t.Fatalf("rebuild should revalidate output and clear lazy details: %q %v", data, err)
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	newSource := filepath.Join(filepath.Dir(a), "new.flv")
	testFile(t, newSource, "new video", 48*time.Hour)
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || live.index[a] != nil || live.index[newSource] == nil || live.tree.stats.done != 0 {
		t.Fatal("deletion and discovery were not applied")
	}
	saved, err := reopen.Store().Load(ctx, scanner.Roots(c), "")
	if err != nil || len(saved.Files) != 2 || saved.Files[filesystem.RelativeKey(c.Source, b)].Path == "" {
		t.Fatalf("subtree reconciliation changed the sibling room: %+v %v", saved, err)
	}
	if _, err := os.Stat(c.DatabaseFile); err != nil {
		t.Fatal(err)
	}
}

func TestScanRecoversUnverifiedOutputsWhenProbeReturns(t *testing.T) {
	c, i := testIndex(t)
	known, unknown := filepath.Join(c.Source, "known.flv"), filepath.Join(c.Source, "unknown.flv")
	knownOutput, _ := c.OutputPath(known)
	unknownOutput, _ := c.OutputPath(unknown)
	for _, path := range []string{known, knownOutput} {
		testFile(t, path, "recording bytes", 48*time.Hour)
	}
	_, live := scanIndex(t, i, c, c.Source, false)
	if live.err != nil || live.tree.stats.done != 1 {
		t.Fatalf("initial scan: %+v", live)
	}
	for _, path := range []string{unknown, unknownOutput} {
		testFile(t, path, "new recording", 48*time.Hour)
	}
	limited := c
	limited.ResolvedTools = map[string]string{}
	_, live = scanIndex(t, i, limited, c.Source, false)
	if live.err != nil || fileStatus(*live.index[known].file) != "done" || fileStatus(*live.index[unknown].file) != "blocked" || probesRun(t, c) != 1 {
		t.Fatalf("limited scan: %+v", live)
	}
	cached, live := scanIndex(t, i, c, c.Source, false)
	if live.err != nil || cached.tree.stats.total != 2 || live.tree.stats.done != 2 || probesRun(t, c) != 2 {
		t.Fatalf("recovered scan: %+v, %+v", cached, live)
	}
}

func TestScanFailurePreservesCacheAndHistoryDoesNotMarkDone(t *testing.T) {
	ctx := context.Background()
	c, i := testIndex(t)
	a, b := filepath.Join(c.Source, "a.flv"), filepath.Join(c.Source, "b.flv")
	out, _ := c.OutputPath(a)
	for _, path := range []string{a, b, out} {
		testFile(t, path, "recorded bytes", 48*time.Hour)
	}
	_, live := scanIndex(t, i, c, c.Source, false)
	if live.err != nil {
		t.Fatal(live.err)
	}
	ids, err := i.Store().Queue(ctx, scanner.Roots(c), []store.Task{{Path: "a.flv", Parameters: `{"Encoder":"av1_nvenc"}`}})
	if err != nil {
		t.Fatal(err)
	}
	if err := i.Store().FinishTask(ctx, ids[0], store.Task{Status: "done", OutputSize: 14}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	testFile(t, out, "changed output", 48*time.Hour)
	testFile(t, filepath.Join(c.Base, "probe.fail"), "", 0)
	cached, failure := scanIndex(t, i, c, c.Source, true)
	if failure.err == nil || cached.tree.stats.total != 2 || cached.tree.stats.done != 1 {
		t.Fatalf("failed scan must retain previous tree: %+v, %+v", cached, failure)
	}
	snapshot, err := i.Store().Load(ctx, scanner.Roots(c), "")
	if err != nil || len(snapshot.Files) != 2 {
		t.Fatalf("failed scan must retain rows: %+v %v", snapshot, err)
	}
	if err := os.Rename(c.Source, c.Source+".offline"); err != nil {
		t.Fatal(err)
	}
	cached, failure = scanIndex(t, i, c, c.Source, false)
	if failure.err == nil || cached.tree.stats.total != 2 {
		t.Fatal("missing source should preserve the cache")
	}
	if err := os.Rename(c.Source+".offline", c.Source); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	_, live = scanIndex(t, i, c, c.Source, false)
	if live.err != nil || live.tree.stats.total != 1 || live.tree.stats.done != 0 || !live.index[a].file.Selectable() {
		t.Fatal("a deleted output must not count as done based on its history")
	}
	cached, _ = scanIndex(t, i, c, c.Source, false)
	m := newModel()
	m.config, m.scanTarget, m.persistence = c, c.Source, i
	m.restoreJobs(cached.history)
	m.applyTree(cached)
	if m.jobs[a] == nil || m.jobs[a].status != "done" || string(m.jobs[a].request.codec) != "av1" || m.recordingStatus(m.index[a].file) == "done" {
		t.Fatal("queue history did not remain distinct from recording state")
	}
	m.project(a)
	reply := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("H")})()
	if history, ok := reply.(historyMsg); !ok || len(history.tasks) != 1 {
		t.Fatalf("history shortcut did not load persisted attempts: %+v", reply)
	}
}

func TestBatchPersistsAttemptsAfterPreflightAndEncodingFailures(t *testing.T) {
	c, i := testIndex(t)
	source := filepath.Join(c.Source, "a.flv")
	testFile(t, source, "input", 48*time.Hour)
	preflight := `#!/bin/sh
printf '%s\n' 'no GPU' >&2
exit 1
`
	testFile(t, c.Tool("ffmpeg"), preflight, 0)
	if err := os.Chmod(c.Tool("ffmpeg"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	requests := []encodeRequest{{path: source}}
	updates := make(chan taskUpdate, 16)
	err, cacheErr := encodeBatch(ctx, c, i, requests, updates)
	if err == nil || cacheErr != nil {
		t.Fatalf("unexpected preflight result: %v %v", err, cacheErr)
	}
	encodeFailure := `#!/bin/sh
for arg do
  case "$arg" in
    *.partial.mp4) printf '%s\n' 'intentional encode failure' >&2; exit 1 ;;
  esac
done
`
	testFile(t, c.Tool("ffmpeg"), encodeFailure, 0)
	err, cacheErr = encodeBatch(ctx, c, i, requests, updates)
	if err != errTaskFailures || cacheErr != nil {
		t.Fatalf("unexpected encoding result: %v %v", err, cacheErr)
	}
	tasks, err := i.Store().History(ctx, scanner.Roots(c), "a.flv")
	if err != nil || len(tasks) != 2 || tasks[0].Status != "failed" || !strings.Contains(tasks[0].Error, "intentional encode failure") ||
		!strings.Contains(tasks[0].Parameters, "faststart") || tasks[0].Started == 0 || tasks[0].End == 0 ||
		tasks[1].Status != "failed" || tasks[1].Started != 0 || !strings.Contains(tasks[1].Error, "NVENC") {
		t.Fatalf("unexpected task history: %+v %v", tasks, err)
	}
}

func TestInPlacePublicationKeepsNumberedCopiesOutOfSources(t *testing.T) {
	c, index := testIndex(t)
	c.Output = c.Source
	source := filepath.Join(c.Source, "clip.mp4")
	baseOutput := filepath.Join(c.Source, "clip.nabe.mp4")
	otherSource := filepath.Join(c.Source, "clip (1).flv")
	testFile(t, source, "original bytes", 48*time.Hour)
	testFile(t, baseOutput, "prior encode", 48*time.Hour)
	testFile(t, otherSource, "another recording", 48*time.Hour)
	testFile(t, c.Tool("ffmpeg"), `#!/bin/sh
for output do :; done
printf '%s' 'new output' > "$output"
`, 0)
	if err := os.Chmod(c.Tool("ffmpeg"), 0700); err != nil {
		t.Fatal(err)
	}
	existing, err := filesystem.Regular(baseOutput)
	if err != nil {
		t.Fatal(err)
	}
	request := encodeRequest{path: source, result: baseOutput, previous: existing}
	output, _, err := encodeRecording(context.Background(), c, index, request,
		c.Layout().Temp(), io.Discard, make(chan taskUpdate, 16), nil, nil)
	if err != nil || output != filepath.Join(c.Source, "clip.nabe (1).mp4") {
		t.Fatalf("numbered output = %q, %v", output, err)
	}
	_, live := scanIndex(t, index, c, c.Source, false)
	if live.err != nil || live.tree.stats.total != 2 || live.tree.stats.done != 1 {
		t.Fatalf("same-directory scan misplaced a source or output: %+v", live)
	}
	file := live.index[output].file
	if !file.OutputOnly() || file.Selectable() {
		t.Fatalf("numbered output was treated as another source: %+v", file)
	}
	targets, err := availableTargets(c, *file)
	if err != nil || len(targets) != 1 || targets[0].path != output || targets[0].kind != deleteOutput {
		t.Fatalf("numbered output had unexpected cleanup targets: %+v, %v", targets, err)
	}
	if contents, err := os.ReadFile(source); err != nil || string(contents) != "original bytes" {
		t.Fatalf("publication touched the source: %s, %v", contents, err)
	}
}
