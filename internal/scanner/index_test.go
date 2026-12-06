package scanner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"nabe/internal/recording"
	"nabe/internal/store"
	"nabe/internal/testfixture"
)

func TestRefreshInPlaceKeepsUnmatchedFilesInCache(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses a shell probe")
	}
	ctx := context.Background()
	c := testfixture.Workspace(t)
	c.Output = c.Source
	probe := filepath.Join(c.Base, "ffprobe")
	c.ResolvedTools = map[string]string{"ffprobe": probe}
	testfixture.File(t, probe, `#!/bin/sh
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
	} {
		testfixture.File(t, path, content, 48*time.Hour)
	}
	index, db := testIndex(t, c)
	roots := store.Roots{Source: c.Source, Output: c.Output}
	var liveCount int
	full, err := index.Refresh(ctx, c, Options{Observed: func(recording.Recording) { liveCount++ }})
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
	result, err := index.Refresh(ctx, c, Options{Cached: func(snapshot Cached) { cached = snapshot }})
	if err != nil || result.CacheErr != nil || cached.CacheErr != nil {
		t.Fatalf("refresh: %v, %v, %v", result.CacheErr, cached.CacheErr, err)
	}
	before, after := byPath(cached.Recordings), byPath(result.Recordings)
	if before[source].Source.Info != nil || before[source].Output.Verification != recording.Verified ||
		!before[copyOutput].OutputOnly() || !before[orphanXML].DanmakuOnly() || !before[sibling].OutputOnly() ||
		after[source].Path != "" || after[orphanXML].Path != "" || !after[mainOutput].OutputOnly() ||
		!after[filepath.Join(room, "clip.xml")].DanmakuOnly() {
		t.Fatalf("unexpected refresh result: cached %+v, live %+v", before, after)
	}
	snapshot, err := db.Load(ctx, roots)
	key := store.UnmatchedKey{Path: "another/old.nabe.mp4", Kind: store.UnmatchedOutput}
	if _, ok := snapshot.Unmatched[key]; err != nil || !ok {
		t.Fatalf("sibling output disappeared from the index: %+v, %v", snapshot, err)
	}
}

func TestRefreshPreservesConflictsAndOutputOnlyWhenOutputIsOffline(t *testing.T) {
	ctx := context.Background()
	c := testfixture.Workspace(t)
	c.ResolvedTools = map[string]string{}
	source := filepath.Join(c.Source, "clip.flv")
	other := filepath.Join(c.Source, "clip.mp4")
	xml := filepath.Join(c.Source, "clip.xml")
	out := filepath.Join(c.Output, "clip.mp4")
	caseXML := filepath.Join(c.Source, "mismatch.XML")
	mismatch := filepath.Join(c.Source, "mismatch.flv")
	for _, path := range []string{source, other, xml, out, caseXML, mismatch} {
		testfixture.File(t, path, "data", 48*time.Hour)
	}
	index, db := testIndex(t, c)
	roots := store.Roots{Source: c.Source, Output: c.Output}
	result, err := index.Refresh(ctx, c, Options{})
	if err != nil || result.CacheErr != nil {
		t.Fatalf("scan failed: %+v, %v", result, err)
	}
	files := byPath(result.Recordings)
	for _, path := range []string{source, other} {
		if r := files[path]; !r.Conflict || r.Selectable() || r.Danmaku.State != recording.DanmakuConflict || r.Danmaku.Path != xml {
			t.Fatalf("shared XML should remain visible with the conflicting videos: %+v", r)
		}
	}
	if r := files[mismatch]; r.Selectable() || r.Danmaku.State != recording.DanmakuConflict || !files[caseXML].DanmakuOnly() {
		t.Fatalf("case mismatch should stay visible and blocked: %+v", r)
	}
	if !files[out].OutputOnly() {
		t.Fatalf("an ambiguous output must stay visible: %+v", files[out])
	}
	if err := os.Rename(c.Output, c.Output+".offline"); err != nil {
		t.Fatal(err)
	}
	var cached Cached
	_, err = index.Refresh(ctx, c, Options{Cached: func(snapshot Cached) { cached = snapshot }})
	if err == nil || !byPath(cached.Recordings)[out].OutputOnly() {
		t.Fatalf("an offline output root must retain its cached files: %+v, %v", cached, err)
	}
	snapshot, err := db.Load(ctx, roots)
	if err != nil || len(snapshot.Files) != 3 || len(snapshot.Unmatched) != 3 {
		t.Fatalf("failed refresh replaced the saved inventory: %+v, %v", snapshot, err)
	}
}

func TestRefreshRejectsStaleRevisionAndCancellation(t *testing.T) {
	ctx := context.Background()
	c := testfixture.Workspace(t)
	c.ResolvedTools = map[string]string{}
	source := filepath.Join(c.Source, "first.flv")
	testfixture.File(t, source, "source", 48*time.Hour)
	index, db := testIndex(t, c)
	roots := store.Roots{Source: c.Source, Output: c.Output}
	other, _ := testIndex(t, c)
	_, err := index.Refresh(ctx, c, Options{Cached: func(Cached) {
		result, err := other.Refresh(ctx, c, Options{})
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
	testfixture.File(t, second, "another source", 48*time.Hour)
	_, err = index.Refresh(ctx, c, Options{Observed: func(recording.Recording) { cancel() }})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled refresh should stop, got %v", err)
	}
	snapshot, err := db.Load(context.Background(), roots)
	if err != nil || len(snapshot.Files) != 1 || snapshot.Files["first.flv"].Path != "first.flv" {
		t.Fatalf("cancelled refresh changed the index: %+v, %v", snapshot, err)
	}
}

func TestSourceMediaReusesMetadataUntilFingerprintChanges(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses a shell probe")
	}
	ctx := context.Background()
	c := testfixture.Workspace(t)
	source := filepath.Join(c.Source, "room", "clip.flv")
	probe := c.Layout().Path("bin/ffprobe")
	c.ResolvedTools = map[string]string{"ffprobe": probe}
	testfixture.File(t, source, "original", 48*time.Hour)
	testfixture.File(t, probe, `#!/bin/sh
printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"h264","width":1280,"height":720}],"format":{"duration":"15"}}'
`, 0)
	if err := os.Chmod(probe, 0700); err != nil {
		t.Fatal(err)
	}
	index, _ := testIndex(t, c)
	live, err := index.Refresh(ctx, c, Options{})
	if err != nil || len(live.Recordings) != 1 {
		t.Fatalf("initial scan: %+v %v", live, err)
	}
	media, err := index.SourceMedia(ctx, c, live.Recordings[0].Source, true)
	if err != nil || media.Video().Width != 1280 {
		t.Fatalf("initial metadata: %+v %v", media, err)
	}
	c.ResolvedTools = nil
	var cached Cached
	_, err = index.Refresh(ctx, c, Options{Cached: func(msg Cached) { cached = msg }})
	if err != nil || len(cached.Recordings) != 1 {
		t.Fatalf("warm scan: %+v %v", cached, err)
	}
	media, err = index.SourceMedia(ctx, c, cached.Recordings[0].Source, false)
	if err != nil || media.Video().Width != 1280 {
		t.Fatalf("offline metadata: %+v %v", media, err)
	}
	testfixture.File(t, source, "modified", 72*time.Hour)
	live, err = index.Refresh(ctx, c, Options{})
	if err != nil || len(live.Recordings) != 1 {
		t.Fatalf("changed source: %+v %v", live, err)
	}
	media, err = index.SourceMedia(ctx, c, live.Recordings[0].Source, false)
	if err != nil || media.Video().Width != 0 {
		t.Fatalf("changed source reused stale metadata: %+v %v", media, err)
	}
}
