package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/store"
)

func TestRefreshInPlaceKeepsUnmatchedFilesInCache(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses a shell probe")
	}
	ctx := context.Background()
	c := testWorkspace(t)
	c.Output = c.Source
	probe := filepath.Join(c.Base, "ffprobe")
	c.ResolvedTools = map[string]string{"ffprobe": probe}
	testFile(t, probe, `#!/bin/sh
for path do :; done
case "$path" in
    */broken.nabe.mp4)
        printf '%s\n' 'moov atom not found' >&2
        exit 1
        ;;
esac
printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1"}]}'
`, 0)
	if err := os.Chmod(probe, 0700); err != nil {
		t.Fatal(err)
	}
	room := filepath.Join(c.Source, "room")
	source := filepath.Join(room, "clip.mp4")
	if output, err := c.OutputPath(source); err != nil || output != filepath.Join(room, "clip.nabe.mp4") {
		t.Fatalf("in-place output = %q, %v", output, err)
	}
	mainOutput := filepath.Join(room, "clip.nabe.mp4")
	copyOutput := filepath.Join(room, "clip.nabe (1).mp4")
	orphanXML := filepath.Join(room, "orphan.xml")
	sibling := filepath.Join(c.Source, "another", "old.nabe.mp4")
	for path, content := range map[string]string{
		source: "input", mainOutput: "encoded", copyOutput: "copy", orphanXML: "comments", sibling: "old output",
		filepath.Join(room, "clip.xml"): "comments", filepath.Join(room, "empty.flv"): "source",
		filepath.Join(room, "empty.xml"): "", filepath.Join(room, "broken.flv"): "source",
		filepath.Join(room, "broken.nabe.mp4"): "broken output", filepath.Join(room, ".nabe.stage.partial.mp4"): "partial",
		filepath.Join(c.Source, filesystem.RootNamespace, "another-root", "external.mp4"): "external output",
	} {
		testFile(t, path, content, 48*time.Hour)
	}
	index, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	var liveCount int
	full, err := index.Refresh(ctx, c, c.Source, Options{Progress: func(count int) { liveCount = count }})
	if err != nil || full.CacheErr != nil || liveCount != 6 {
		t.Fatalf("full scan: count %d, %v, %v", liveCount, full.CacheErr, err)
	}
	files := byPath(full.Recordings)
	clip := files[source]
	if !clip.Source.Present() || clip.Source.Info == nil || clip.Danmaku.State != recording.DanmakuPresent ||
		clip.Output.Verification != recording.Verified || clip.Output.Path != mainOutput || !clip.CanRedo() {
		t.Fatalf("incorrect in-place recording: %+v", clip)
	}
	empty := files[filepath.Join(room, "empty.flv")]
	broken := files[filepath.Join(room, "broken.flv")]
	if empty.Danmaku.State != recording.DanmakuEmpty || !empty.Danmaku.Present() || !empty.Selectable() {
		t.Fatalf("empty XML must be distinguishable from missing XML: %+v", empty)
	}
	if !broken.Output.Present() || broken.Output.Verification != recording.Invalid || broken.Selectable() || broken.CanRedo() {
		t.Fatalf("invalid output must remain indexed and block encoding: %+v", broken)
	}
	if !files[copyOutput].OutputOnly() || files[copyOutput].Output.Verification != recording.Unverified ||
		!files[orphanXML].DanmakuOnly() || !files[sibling].OutputOnly() {
		t.Fatalf("unmatched files were lost: %+v", files)
	}
	for _, path := range []string{source, orphanXML} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	var cached Cached
	result, err := index.Refresh(ctx, c, room, Options{Cached: func(snapshot Cached) { cached = snapshot }})
	if err != nil || result.CacheErr != nil || cached.CacheErr != nil {
		t.Fatalf("incremental refresh: %v, %v, %v", result.CacheErr, cached.CacheErr, err)
	}
	before, after := byPath(cached.Recordings), byPath(result.Recordings)
	if before[source].Source.Info != nil || before[source].Output.Verification != recording.Verified ||
		!before[copyOutput].OutputOnly() || !before[orphanXML].DanmakuOnly() || before[sibling].Path != "" ||
		after[source].Path != "" || after[orphanXML].Path != "" || !after[mainOutput].OutputOnly() ||
		!after[filepath.Join(room, "clip.xml")].DanmakuOnly() {
		t.Fatalf("unexpected incremental result: cached %+v, live %+v", before, after)
	}
	snapshot, err := index.Store().Load(ctx, Roots(c), "")
	key := store.UnmatchedKey{Path: "another/old.nabe.mp4", Kind: store.UnmatchedOutput}
	if _, ok := snapshot.Unmatched[key]; err != nil || !ok {
		t.Fatalf("sibling output disappeared from the index: %+v, %v", snapshot, err)
	}
}

func TestRefreshPreservesConflictsAndOutputOnlyWhenOutputIsOffline(t *testing.T) {
	ctx := context.Background()
	c := testWorkspace(t)
	c.ResolvedTools = map[string]string{}
	source := filepath.Join(c.Source, "clip.flv")
	other := filepath.Join(c.Source, "clip.mp4")
	xml := filepath.Join(c.Source, "clip.xml")
	out := filepath.Join(c.Output, "clip.mp4")
	caseXML := filepath.Join(c.Source, "mismatch.XML")
	mismatch := filepath.Join(c.Source, "mismatch.flv")
	for _, path := range []string{source, other, xml, out, caseXML, mismatch} {
		testFile(t, path, "data", 48*time.Hour)
	}
	index, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	result, err := index.Refresh(ctx, c, c.Source, Options{})
	if err != nil || result.CacheErr != nil {
		t.Fatalf("scan failed: %+v, %v", result, err)
	}
	files := byPath(result.Recordings)
	for _, path := range []string{source, other} {
		if r := files[path]; !r.Conflict || r.Selectable() || r.Danmaku.State != recording.DanmakuConflict || r.Danmaku.Path != xml {
			t.Fatalf("shared XML should remain visible with the conflicting videos: %+v", r)
		}
	}
	if r := files[mismatch]; !r.Blocked || r.Danmaku.State != recording.DanmakuConflict || !files[caseXML].DanmakuOnly() {
		t.Fatalf("case mismatch should stay visible and blocked: %+v", r)
	}
	if !files[out].OutputOnly() {
		t.Fatalf("an ambiguous output must stay visible: %+v", files[out])
	}
	if err := os.Rename(c.Output, c.Output+".offline"); err != nil {
		t.Fatal(err)
	}
	var cached Cached
	_, err = index.Refresh(ctx, c, c.Source, Options{Cached: func(snapshot Cached) { cached = snapshot }})
	if err == nil || !byPath(cached.Recordings)[out].OutputOnly() {
		t.Fatalf("an offline output root must retain its cached files: %+v, %v", cached, err)
	}
	snapshot, err := index.Store().Load(ctx, Roots(c), "")
	if err != nil || len(snapshot.Files) != 3 || len(snapshot.Unmatched) != 2 {
		t.Fatalf("failed refresh replaced the saved inventory: %+v, %v", snapshot, err)
	}
}

func TestRefreshRejectsStaleRevisionAndCancellation(t *testing.T) {
	ctx := context.Background()
	c := testWorkspace(t)
	c.ResolvedTools = map[string]string{}
	source := filepath.Join(c.Source, "first.flv")
	testFile(t, source, "source", 48*time.Hour)
	index, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	other, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	_, err = index.Refresh(ctx, c, c.Source, Options{Cached: func(Cached) {
		result, err := other.Refresh(ctx, c, c.Source, Options{})
		if err != nil || result.CacheErr != nil {
			t.Fatalf("concurrent refresh failed: %+v, %v", result, err)
		}
	}})
	if !errors.Is(err, store.ErrScanChanged) {
		t.Fatalf("stale refresh should fail, got %v", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	second := filepath.Join(c.Source, "second.flv")
	testFile(t, second, "another source", 48*time.Hour)
	_, err = index.Refresh(ctx, c, c.Source, Options{Progress: func(int) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled refresh should stop, got %v", err)
	}
	snapshot, err := index.Store().Load(context.Background(), Roots(c), "")
	if err != nil || len(snapshot.Files) != 1 || snapshot.Files["first.flv"].Path != "first.flv" {
		t.Fatalf("cancelled refresh changed the index: %+v, %v", snapshot, err)
	}
}
