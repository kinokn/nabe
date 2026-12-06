package tui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nabe/internal/recording"
	"nabe/internal/scanner"
	"nabe/internal/store"
	"nabe/internal/testfixture"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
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

func TestDetailProbesSourceAndOutputIndependently(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fixture uses a shell probe")
	}
	c := testfixture.Workspace(t)
	source := filepath.Join(c.Source, "clip.flv")
	output, err := c.OutputPath(source)
	if err != nil {
		t.Fatal(err)
	}
	testfixture.File(t, source, "original", 48*time.Hour)
	testfixture.File(t, output, "encode", 48*time.Hour)
	probe := c.Layout().Path("bin/ffprobe")
	testfixture.File(t, probe, `#!/bin/sh
case "$*" in *bit_rate*) ;; *) exit 1;; esac
for path do :; done
case "$path" in
    *.flv) printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"h264"}],"format":{"duration":"15","bit_rate":"4000000"}}' ;;
    *.mp4) printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1"}],"format":{"duration":"15","bit_rate":"1500000"}}' ;;
    *) exit 1 ;;
esac
`, 0)
	if err := os.Chmod(probe, 0700); err != nil {
		t.Fatal(err)
	}
	c.ResolvedTools = map[string]string{"ffprobe": probe}
	ctx := context.Background()
	db, err := store.Open(ctx, c.DatabaseFile)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := newModel()
	m.config, m.scanner = c, scanner.NewIndex(db)
	defer m.cancelBackground()
	scan, err := m.scanner.Refresh(ctx, c, scanner.Options{})
	if err != nil || len(scan.Recordings) != 1 {
		t.Fatalf("scan: %+v, %v", scan, err)
	}
	m.records = map[string]recording.Recording{source: scan.Recordings[0]}
	m.rebuildTree()
	m.project(m.index[source])
	cmds := m.syncDetail()().(tea.BatchMsg)
	for _, cmd := range cmds {
		m.Update(cmd())
	}
	lines := strings.Join(m.detailLines(200), "\n")
	sourcePart, outputPart, ok := strings.Cut(ansi.Strip(lines), "\nOutput\n")
	if !ok || !strings.Contains(sourcePart, "H264") || !strings.Contains(sourcePart, "4.00 Mb/s") ||
		!strings.Contains(outputPart, "AV1") || !strings.Contains(outputPart, "1.50 Mb/s") {
		t.Fatalf("details did not show each file's probe results:\n%s", lines)
	}

	testfixture.File(t, output, "new output", 24*time.Hour)
	if _, err := m.scanner.OutputMedia(ctx, c, scan.Recordings[0].Output.File); err == nil {
		t.Fatal("probe accepted output changed since the scan")
	}
}
