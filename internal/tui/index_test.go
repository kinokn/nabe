package tui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nabe/internal/cleanup"
	"nabe/internal/config"
	"nabe/internal/encoder"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/scanner"
	"nabe/internal/store"
	"nabe/internal/testfixture"

	tea "github.com/charmbracelet/bubbletea"
)

func testIndex(t *testing.T) (config.Settings, *scanner.Index, *store.Store) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses Linux shell tools")
	}
	c := testfixture.Workspace(t)
	c.Tools = filepath.Join(c.Base, "tools")
	c.DatabaseFile = filepath.Join(c.Tools, "cache #录制?.sqlite3")
	c.ResolvedTools = map[string]string{"ffprobe": filepath.Join(c.Tools, "ffprobe"), "ffmpeg": filepath.Join(c.Tools, "ffmpeg")}
	probe := `#!/bin/sh
printf '%s\n' probe >> '` + filepath.Join(c.Base, "probe.count") + `'
if [ -f '` + filepath.Join(c.Base, "probe.fail") + `' ]; then
  printf '%s\n' 'Input/output error' >&2
  exit 1
fi
printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1","width":1920,"height":1080,"avg_frame_rate":"60/1"}],"format":{"duration":"10"}}'
`
	testfixture.File(t, c.Tool("ffprobe"), probe, 0)
	if err := os.Chmod(c.Tool("ffprobe"), 0700); err != nil {
		t.Fatal(err)
	}
	i, db := openTestIndex(t, c)
	return c, i, db
}

func openTestIndex(t *testing.T, c config.Settings) (*scanner.Index, *store.Store) {
	t.Helper()
	db, err := store.Open(context.Background(), c.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return scanner.NewIndex(db), db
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
	c, i, _ := testIndex(t)
	a := filepath.Join(c.Source, "录制", "a.flv")
	b := filepath.Join(c.Source, "other", "b.flv")
	out, _ := c.OutputPath(a)
	for _, path := range []string{a, b, out} {
		testfixture.File(t, path, "original bytes", 48*time.Hour)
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
	reopen, db := openTestIndex(t, c)
	cached, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || cached.tree.stats.done != 1 || live.tree.stats.total != 1 || probesRun(t, c) != 2 {
		t.Fatalf("warm subtree scan should reuse the verdict: %+v, %+v", cached, live)
	}
	if info, err := reopen.SourceMedia(ctx, c, cached.index[a].file.Source, false); err != nil || info.Video().Width != 1920 {
		t.Fatalf("offline metadata cache miss: %+v %v", info, err)
	}
	// Same-size source rewrite changes mtime and invalidates details, with no effect on the output verdict.
	testfixture.File(t, a, "updated bytes!", 72*time.Hour)
	_, live = scanIndex(t, reopen, c, c.Source, false)
	if live.err != nil || live.tree.stats.done != 1 || probesRun(t, c) != 2 {
		t.Fatal("changed input triggered an output probe")
	}
	current := *live.index[a].file
	data, err := db.Metadata(ctx, store.Roots{Source: c.Source, Output: c.Output}, filesystem.RelativeKey(c.Source, a), r.Source.Stamp)
	if err != nil || data != nil || current.Source.Stamp == r.Source.Stamp {
		t.Fatalf("source metadata should be invalidated: %q %v", data, err)
	}
	if _, err := reopen.SourceMedia(ctx, c, current.Source, true); err != nil || probesRun(t, c) != 3 {
		t.Fatalf("changed source should be probed on demand: %v", err)
	}
	testfixture.File(t, out, "new output file", 48*time.Hour)
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || live.tree.stats.done != 1 || probesRun(t, c) != 4 {
		t.Fatal("changed output did not trigger a probe")
	}
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), true)
	data, err = db.Metadata(ctx, store.Roots{Source: c.Source, Output: c.Output}, filesystem.RelativeKey(c.Source, a), current.Source.Stamp)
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
	testfixture.File(t, newSource, "new video", 48*time.Hour)
	_, live = scanIndex(t, reopen, c, filepath.Dir(a), false)
	if live.err != nil || live.index[a] != nil || live.index[newSource] == nil || live.tree.stats.done != 0 {
		t.Fatal("deletion and discovery were not applied")
	}
	saved, err := db.Load(ctx, store.Roots{Source: c.Source, Output: c.Output}, "")
	if err != nil || len(saved.Files) != 2 || saved.Files[filesystem.RelativeKey(c.Source, b)].Path == "" {
		t.Fatalf("subtree reconciliation changed the sibling room: %+v %v", saved, err)
	}
	if _, err := os.Stat(c.DatabaseFile); err != nil {
		t.Fatal(err)
	}
}

func TestScanRecoversUnverifiedOutputsWhenProbeReturns(t *testing.T) {
	c, i, _ := testIndex(t)
	known, unknown := filepath.Join(c.Source, "known.flv"), filepath.Join(c.Source, "unknown.flv")
	knownOutput, _ := c.OutputPath(known)
	unknownOutput, _ := c.OutputPath(unknown)
	for _, path := range []string{known, knownOutput} {
		testfixture.File(t, path, "recording bytes", 48*time.Hour)
	}
	_, live := scanIndex(t, i, c, c.Source, false)
	if live.err != nil || live.tree.stats.done != 1 {
		t.Fatalf("initial scan: %+v", live)
	}
	for _, path := range []string{unknown, unknownOutput} {
		testfixture.File(t, path, "new recording", 48*time.Hour)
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
	c, i, db := testIndex(t)
	a, b := filepath.Join(c.Source, "a.flv"), filepath.Join(c.Source, "b.flv")
	out, _ := c.OutputPath(a)
	for _, path := range []string{a, b, out} {
		testfixture.File(t, path, "recorded bytes", 48*time.Hour)
	}
	_, live := scanIndex(t, i, c, c.Source, false)
	if live.err != nil {
		t.Fatal(live.err)
	}
	ids, err := db.Queue(ctx, store.Roots{Source: c.Source, Output: c.Output}, []store.Task{{Path: "a.flv", Parameters: `{"Encoder":"av1_nvenc"}`}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishTask(ctx, ids[0], store.Task{Status: "done", OutputSize: 14}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	testfixture.File(t, out, "changed output", 48*time.Hour)
	testfixture.File(t, filepath.Join(c.Base, "probe.fail"), "", 0)
	cached, failure := scanIndex(t, i, c, c.Source, true)
	if failure.err == nil || cached.tree.stats.total != 2 || cached.tree.stats.done != 1 {
		t.Fatalf("failed scan must retain previous tree: %+v, %+v", cached, failure)
	}
	snapshot, err := db.Load(ctx, store.Roots{Source: c.Source, Output: c.Output}, "")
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
	m.config, m.scanTarget, m.scanner, m.db = c, c.Source, i, db
	m.restoreJobs(cached.history)
	m.applyTree(cached)
	if m.jobs[a] == nil || m.jobs[a].status != "done" || string(m.jobs[a].codec) != "av1" || m.recordingStatus(m.index[a].file) == "done" {
		t.Fatal("queue history did not remain distinct from recording state")
	}
	m.project(a)
	reply := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("H")})()
	if history, ok := reply.(historyMsg); !ok || len(history.tasks) != 1 {
		t.Fatalf("history shortcut did not load persisted attempts: %+v", reply)
	}
}

func TestInPlacePublicationKeepsNumberedCopiesOutOfSources(t *testing.T) {
	c, index, db := testIndex(t)
	c.Output = c.Source
	source := filepath.Join(c.Source, "clip.mp4")
	baseOutput := filepath.Join(c.Source, "clip.nabe.mp4")
	otherSource := filepath.Join(c.Source, "clip (1).flv")
	testfixture.File(t, source, "original bytes", 48*time.Hour)
	testfixture.File(t, baseOutput, "prior encode", 48*time.Hour)
	testfixture.File(t, otherSource, "another recording", 48*time.Hour)
	testfixture.File(t, c.Tool("ffmpeg"), `#!/bin/sh
for output do :; done
case "$output" in *.partial.mp4) ;; *) exit 0 ;; esac
printf '%s' 'new output' > "$output"
`, 0)
	if err := os.Chmod(c.Tool("ffmpeg"), 0700); err != nil {
		t.Fatal(err)
	}
	existing, err := filesystem.Regular(baseOutput)
	if err != nil {
		t.Fatal(err)
	}
	request := encoder.Request{Path: source, Output: recording.File{Path: baseOutput, Info: existing}}
	var output string
	result := encoder.RunBatch(context.Background(), c, db, []encoder.Request{request}, func(event encoder.Event) {
		if event.Kind == encoder.TaskFinished {
			output = event.Output
		}
	})
	if result.Err != nil || result.HistoryErr != nil || output != filepath.Join(c.Source, "clip.nabe (1).mp4") {
		t.Fatalf("numbered output = %q, %+v", output, result)
	}
	_, live := scanIndex(t, index, c, c.Source, false)
	if live.err != nil || live.tree.stats.total != 2 || live.tree.stats.done != 1 {
		t.Fatalf("same-directory scan misplaced a source or output: %+v", live)
	}
	file := live.index[output].file
	if !file.OutputOnly() || file.Selectable() {
		t.Fatalf("numbered output was treated as another source: %+v", file)
	}
	targets, err := cleanup.Plan(c, []recording.Recording{*file})
	if err != nil || len(targets) != 1 || targets[0].Path() != output || targets[0].Kind() != cleanup.Output {
		t.Fatalf("numbered output had unexpected cleanup targets: %+v, %v", targets, err)
	}
	if contents, err := os.ReadFile(source); err != nil || string(contents) != "original bytes" {
		t.Fatalf("publication touched the source: %s, %v", contents, err)
	}
}
