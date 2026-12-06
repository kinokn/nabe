package tui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"nabe/internal/scanner"
	"nabe/internal/store"
	"nabe/internal/testfixture"
)

func TestScanShowsLiveRecordsBeforeCompletion(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses a shell probe")
	}
	c := testfixture.Workspace(t)
	a, b := filepath.Join(c.Source, "a.flv"), filepath.Join(c.Source, "b.flv")
	output, err := c.OutputPath(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a, b, output} {
		testfixture.File(t, path, "media", 48*time.Hour)
	}
	probe := c.Layout().Path("bin/ffprobe")
	testfixture.File(t, probe, `#!/bin/sh
until test -f "$TMPDIR/nabe-probe-ready"; do sleep 0.05; done
printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1"}]}'
`, 0)
	if err := os.Chmod(probe, 0700); err != nil {
		t.Fatal(err)
	}
	// Give the fixture its own barrier even when tests run concurrently.
	t.Setenv("TMPDIR", c.Layout().Temp())
	c.ResolvedTools = map[string]string{"ffprobe": probe}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db, err := store.Open(ctx, c.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := newModel()
	m.config, m.scanner, m.db = c, scanner.NewIndex(db), db
	m.startScan(false)
	defer m.cancelBackground()
	cached := waitScan(m.scan)().(scanMsg)
	if !cached.cached || len(cached.records) != 0 {
		t.Fatalf("initial cache: %+v", cached)
	}
	m.onScan(cached)
	live := waitScan(m.scan)().(scanMsg)
	m.onScan(live)
	if live.done || m.index[a] == nil || m.index[b] != nil {
		t.Fatalf("live tree: %+v", live)
	}
	m.project(m.index[a])
	m.handleKey(key(" "))
	m.reviewEncoding()
	if m.confirm == nil || len(m.confirm.requests) != 1 {
		t.Fatal("verified item should be available during scan")
	}
	m.confirm = nil
	m.handleKey(key("2"))
	m.handleKey(key("1"))
	testfixture.File(t, c.Layout().Path("tmp/nabe-probe-ready"), "", 0)
	for m.scan != nil {
		m.onScan(waitScan(m.scan)().(scanMsg))
	}
	if m.scanErr != nil || m.index[b] == nil || m.current().path != a || !m.selected[a] {
		t.Fatalf("scan swapped the cursor or selection: %v", m.scanErr)
	}
	if err := os.Rename(c.Source, c.Source+".offline"); err != nil {
		t.Fatal(err)
	}
	m.startScan(false)
	for m.scan != nil {
		m.onScan(waitScan(m.scan)().(scanMsg))
	}
	if m.scanErr == nil || len(m.index) != 2 || !m.selected[a] {
		t.Fatalf("failed scan lost cache or selection: %v", m.scanErr)
	}
	m.reviewEncoding()
	if m.confirm != nil {
		t.Fatal("failed scan left cache actionable")
	}
}
