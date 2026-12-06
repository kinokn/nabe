package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"nabe/internal/config"
	"nabe/internal/store"
)

func testIndex(t *testing.T) (config.Settings, *fileIndex) {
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
	i := &fileIndex{settings: c, probes: make(chan struct{}, 1)}
	t.Cleanup(func() {
		if i.db != nil {
			i.db.Close()
		}
	})
	return c, i
}

func scanIndex(t *testing.T, i *fileIndex, c config.Settings, directory string, rebuild bool) (scanMsg, scanMsg) {
	t.Helper()
	ch := make(chan scanMsg, 8)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go i.scan(ctx, c, directory, rebuild, ch)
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
		info, err := i.sourceMedia(ctx, c, r, true)
		if err != nil || info.video().FPS != "60/1" {
			t.Fatalf("video metadata: %+v %v", info, err)
		}
	}
	if probesRun(t, c) != 2 {
		t.Fatal("metadata should have been probed once")
	}
	reopen := &fileIndex{settings: c, probes: make(chan struct{}, 1)}
	defer func() { reopen.db.Close() }()
	cached, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || cached.tree.stats.done != 1 || live.tree.stats.total != 1 || probesRun(t, c) != 2 {
		t.Fatalf("warm subtree scan should reuse the verdict: %+v, %+v", cached, live)
	}
	if info, err := reopen.sourceMedia(ctx, c, *cached.index[a].file, false); err != nil || info.video().Width != 1920 {
		t.Fatalf("offline metadata cache miss: %+v %v", info, err)
	}
	// Same-size source rewrite changes mtime and invalidates details, with no effect on the output verdict.
	testFile(t, a, "updated bytes!", 72*time.Hour)
	_, live = scanIndex(t, reopen, c, c.Source, false)
	if live.err != nil || live.tree.stats.done != 1 || probesRun(t, c) != 2 {
		t.Fatal("changed input triggered an output probe")
	}
	current := *live.index[a].file
	data, err := reopen.db.Metadata(ctx, scopeRoots(c), relativeKey(c.Source, a), r.fingerprint)
	if err != nil || data != nil || current.fingerprint == r.fingerprint {
		t.Fatalf("source metadata should be invalidated: %q %v", data, err)
	}
	if _, err := reopen.sourceMedia(ctx, c, current, true); err != nil || probesRun(t, c) != 3 {
		t.Fatalf("changed source should be probed on demand: %v", err)
	}
	testFile(t, out, "new output file", 48*time.Hour)
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || live.tree.stats.done != 1 || probesRun(t, c) != 4 {
		t.Fatal("changed output did not trigger a probe")
	}
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), true)
	data, err = reopen.db.Metadata(ctx, scopeRoots(c), relativeKey(c.Source, a), current.fingerprint)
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
	saved, err := reopen.db.Load(ctx, scopeRoots(c), "")
	if err != nil || len(saved.Files) != 2 || saved.Files[relativeKey(c.Source, b)].Path == "" {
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
	if live.err != nil || live.index[known].file.Status != "done" || live.index[unknown].file.Status != "blocked" || probesRun(t, c) != 1 {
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
	ids, err := i.db.Queue(ctx, scopeRoots(c), []store.Task{{Path: "a.flv", Parameters: "av1_nvenc"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := i.db.FinishTask(ctx, ids[0], store.Task{Status: "done", OutputSize: 14}); err != nil {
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
	snapshot, err := i.db.Load(ctx, scopeRoots(c), "")
	if err != nil || len(snapshot.Files) != 2 {
		t.Fatalf("failed scan must retain rows: %+v %v", snapshot, err)
	}
	_, err = walkRecordings(ctx, c, c.Source, store.Snapshot{Volume: "missing NAS mount"}, false, nil, nil)
	if err != store.ErrVolumeChanged {
		t.Fatalf("volume change should stop reconciliation: %v", err)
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
	if live.err != nil || live.tree.stats.total != 1 || live.tree.stats.done != 0 || !live.index[a].file.selectable() {
		t.Fatal("a deleted output must not count as done based on its history")
	}
	cached, _ = scanIndex(t, i, c, c.Source, false)
	m := newModel()
	m.config, m.scanTarget, m.persistence = c, c.Source, i
	m.restoreJobs(cached.history)
	m.applyTree(cached)
	if m.jobs[a] == nil || m.jobs[a].status != "done" || m.recordingStatus(m.index[a].file) == "done" {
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
	if _, err := i.open(); err != nil {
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
	tasks, err := i.db.History(ctx, scopeRoots(c), "a.flv")
	if err != nil || len(tasks) != 2 || tasks[0].Status != "failed" || !strings.Contains(tasks[0].Error, "intentional encode failure") ||
		!strings.Contains(tasks[0].Parameters, "faststart") || tasks[0].Started == 0 || tasks[0].End == 0 ||
		tasks[1].Status != "failed" || tasks[1].Started != 0 || !strings.Contains(tasks[1].Error, "NVENC") {
		t.Fatalf("unexpected task history: %+v %v", tasks, err)
	}
}
