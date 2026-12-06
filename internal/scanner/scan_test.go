package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/store"
)

func testWorkspace(t *testing.T) config.Settings {
	t.Helper()
	base := t.TempDir()
	c := config.Settings{
		Base: base, Source: filepath.Join(base, "source"), Output: filepath.Join(base, "output"),
		DatabaseFile: filepath.Join(base, "data", "test.db"),
		MinimumAge:   24 * time.Hour,
	}
	if _, err := c.Layout().Prepare(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(c.Source, 0700); err != nil {
		t.Fatal(err)
	}
	return c
}

func testFile(t *testing.T, path, contents string, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if age != 0 {
		stamp := time.Now().Add(-age)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUnmatchedOutputDoesNotCompleteRecording(t *testing.T) {
	c := testWorkspace(t)
	dir := filepath.Join(c.Source, "房间")
	good, recent, conflict := filepath.Join(dir, "record.flv"), filepath.Join(dir, "new.mp4"), filepath.Join(dir, "same.flv")
	testFile(t, good, "input", 48*time.Hour)
	testFile(t, recent, "still writing", 0)
	testFile(t, conflict, "input", 48*time.Hour)
	testFile(t, filesystem.Stem(conflict)+".MP4", "input", 48*time.Hour)
	unmatched := filepath.Join(c.Output, "房间", "record.flv.av1.mp4")
	testFile(t, unmatched, "unmatched output", 0)
	walk, _, err := walkRecordings(context.Background(), c, c.Source, store.Snapshot{}, false,
		func(context.Context, string) (bool, error) { t.Fatal("unexpected output probe"); return false, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	files := byPath(walk.records)
	if r := files[good]; !r.Selectable() || r.Danmaku.State != recording.DanmakuMissing ||
		r.Output.Present() {
		t.Fatalf("expected selectable recording without a companion: %+v", r)
	}
	if r := files[unmatched]; !r.OutputOnly() || r.Output.Verification != recording.Unverified {
		t.Fatalf("expected separately indexed unmatched output: %+v", r)
	}
	if r := files[recent]; !r.Recent || r.Selectable() {
		t.Fatalf("recent source must wait: %+v", r)
	}
	if r := files[conflict]; !r.Conflict || r.Selectable() {
		t.Fatalf("conflicting source must stay blocked: %+v", r)
	}
}

func TestScanSkipsSymlinksAndBlocksAliasedOutput(t *testing.T) {
	c := testWorkspace(t)
	source := filepath.Join(c.Source, "capture.flv")
	output := filepath.Join(c.Output, "capture.mp4")
	external := filepath.Join(c.Base, "external")
	testFile(t, source, "input", 48*time.Hour)
	testFile(t, filepath.Join(external, "outside.flv"), "outside", 48*time.Hour)
	if err := os.Symlink(external, filepath.Join(c.Source, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, filepath.Join(c.Source, "linked.flv")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(c.Output, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(source, output); err != nil {
		t.Fatal(err)
	}
	walk, _, err := walkRecordings(context.Background(), c, c.Source, store.Snapshot{}, false,
		func(context.Context, string) (bool, error) {
			t.Fatal("an output linked to the source should not be probed")
			return false, nil
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(walk.records) != 1 || walk.records[0].Path != source || !walk.records[0].Blocked || !walk.records[0].Output.Present() {
		t.Fatalf("unexpected source scan: %+v", walk.records)
	}
}

func byPath(records []recording.Recording) map[string]recording.Recording {
	result := make(map[string]recording.Recording, len(records))
	for _, r := range records {
		result[r.Path] = r
	}
	return result
}

func TestRefreshRejectsChangedMount(t *testing.T) {
	ctx := context.Background()
	c := testWorkspace(t)
	index, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if err := index.Store().Reconcile(ctx, Roots(c), "", "missing NAS mount", store.Snapshot{}, store.Inventory{}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Refresh(ctx, c, c.Source, Options{}); !errors.Is(err, store.ErrVolumeChanged) {
		t.Fatalf("volume change should stop reconciliation: %v", err)
	}
}
