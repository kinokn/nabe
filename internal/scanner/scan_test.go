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
	"nabe/internal/testfixture"
)

func testIndex(t *testing.T, c config.Settings) (*Index, *store.Store) {
	t.Helper()
	db, err := store.Open(context.Background(), c.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewIndex(db), db
}

func TestUnmatchedOutputDoesNotCompleteRecording(t *testing.T) {
	c := testfixture.Workspace(t)
	dir := filepath.Join(c.Source, "房间")
	good, recent, conflict := filepath.Join(dir, "record.flv"), filepath.Join(dir, "new.mp4"), filepath.Join(dir, "same.flv")
	testfixture.File(t, good, "input", 48*time.Hour)
	testfixture.File(t, recent, "still writing", 0)
	testfixture.File(t, conflict, "input", 48*time.Hour)
	testfixture.File(t, filesystem.Stem(conflict)+".MP4", "input", 48*time.Hour)
	unmatched := filepath.Join(c.Output, "房间", "record.flv.av1.mp4")
	testfixture.File(t, unmatched, "unmatched output", 0)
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
	c := testfixture.Workspace(t)
	source := filepath.Join(c.Source, "capture.flv")
	output := filepath.Join(c.Output, "capture.mp4")
	external := filepath.Join(c.Base, "external")
	testfixture.File(t, source, "input", 48*time.Hour)
	testfixture.File(t, filepath.Join(external, "outside.flv"), "outside", 48*time.Hour)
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
	c := testfixture.Workspace(t)
	index, db := testIndex(t, c)
	roots := store.Roots{Source: c.Source, Output: c.Output}
	if err := db.Reconcile(ctx, roots, "", "changed filesystem", store.Snapshot{}, store.Inventory{}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := index.Refresh(ctx, c, c.Source, Options{}); !errors.Is(err, store.ErrVolumeChanged) {
		t.Fatalf("volume change should stop reconciliation: %v", err)
	}
}
