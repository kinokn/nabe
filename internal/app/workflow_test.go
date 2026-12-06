package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"nabe/internal/config"
	"nabe/internal/store"
)

func testWorkspace(t *testing.T) config.Settings {
	t.Helper()
	base := t.TempDir()
	c := config.Settings{
		Base: base, Source: filepath.Join(base, "source"), Output: filepath.Join(base, "output"),
		MinimumAge: 24 * time.Hour,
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

func TestNativeScanNoXMLAndIgnoreLegacyOutput(t *testing.T) {
	c := testWorkspace(t)
	dir := filepath.Join(c.Source, "房间")
	good, recent, conflict := filepath.Join(dir, "record.flv"), filepath.Join(dir, "new.mp4"), filepath.Join(dir, "same.flv")
	testFile(t, good, "input", 48*time.Hour)
	testFile(t, recent, "still writing", 0)
	testFile(t, conflict, "input", 48*time.Hour)
	testFile(t, stem(conflict)+".MP4", "input", 48*time.Hour)
	testFile(t, filepath.Join(c.Output, "房间", "record.flv.av1.mp4"), "legacy ignored", 0)
	status := make(map[string]recording)
	_, err := walkRecordings(context.Background(), c, c.Source, store.Snapshot{}, false,
		func(context.Context, string) (bool, error) { t.Fatal("unexpected output probe"); return false, nil },
		func(_ store.File, r recording) { status[r.Path] = r })
	if err != nil {
		t.Fatal(err)
	}
	for path, expected := range map[string]string{good: "no-xml", recent: "recent", conflict: "conflict"} {
		if status[path].Status != expected {
			t.Errorf("%s: got %q instead of %q", path, status[path].Status, expected)
		}
	}
	tree, _ := makeTree(c.Source, []recording{status[good], status[recent], status[conflict]})
	if len(tree.pending) != 1 || tree.pending[0] != good {
		t.Fatalf("unexpected batch selection: %v", tree.pending)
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
	var files []recording
	_, err := walkRecordings(context.Background(), c, c.Source, store.Snapshot{}, false,
		func(context.Context, string) (bool, error) {
			t.Fatal("an output linked to the source should not be probed")
			return false, nil
		},
		func(_ store.File, r recording) {
			if !r.outputOnly {
				files = append(files, r)
			}
		})
	if err != nil || len(files) != 1 || files[0].Path != source || files[0].Status != "blocked" {
		t.Fatalf("unexpected source scan: %+v %v", files, err)
	}
}

func TestDeleteTargetsAreExplicitAndUnchanged(t *testing.T) {
	c := testWorkspace(t)
	source := filepath.Join(c.Source, "record.flv")
	xml, output := stem(source)+".xml", filepath.Join(c.Output, "record.mp4")
	testFile(t, source, "input", 48*time.Hour)
	testFile(t, xml, "comments", 48*time.Hour)
	testFile(t, output, "encoded", 0)
	info, err := regular(output)
	if err != nil {
		t.Fatal(err)
	}
	r := recording{Path: source, Output: output, outputInfo: info}
	targets, err := availableTargets(c, r)
	if err != nil || len(targets) != 3 {
		t.Fatalf("expected three eligible targets, got %v, %v", targets, err)
	}
	lock, err := lockBatch(c)
	if err != nil {
		t.Fatal(err)
	}
	results, err := executeCleanup(c, []recording{r}, targets)
	lock.Close()
	if err == nil || len(results) != 0 {
		t.Fatalf("an active batch should block deletes: %v %v", results, err)
	}
	testFile(t, xml, "different comments", 48*time.Hour)
	if results, err := executeCleanup(c, []recording{r}, targets); err == nil || len(results) != 0 {
		t.Fatalf("a changed file should block the entire selection: %v %v", results, err)
	}
	for _, path := range []string{source, xml, output} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("rejected plan affected %s: %v", path, err)
		}
	}
	targets, err = availableTargets(c, r)
	if err != nil {
		t.Fatal(err)
	}
	var selected []deleteTarget
	for _, target := range targets {
		if target.kind == deleteSource || target.kind == deleteXML {
			selected = append(selected, target)
		}
	}
	if results, err := executeCleanup(c, []recording{r}, selected); err != nil || len(results) != 2 ||
		!results[0].removed || !results[1].removed || results[1].target.kind != deleteSource {
		t.Fatalf("delete XML before original video: %v %v", results, err)
	}
	for _, path := range []string{source, xml} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be deleted, got %v", path, err)
		}
	}
	if data, err := os.ReadFile(output); err != nil || string(data) != "encoded" {
		t.Fatalf("unselected output changed: %q %v", data, err)
	}
}

func TestDeleteRejectsOutputSwappedForSymlink(t *testing.T) {
	c := testWorkspace(t)
	source := filepath.Join(c.Source, "record.flv")
	output := filepath.Join(c.Output, "record.mp4")
	external := filepath.Join(c.Base, "keep.mp4")
	testFile(t, source, "input", 48*time.Hour)
	testFile(t, output, "encoded", 0)
	testFile(t, external, "outside", 0)
	info, err := regular(output)
	if err != nil {
		t.Fatal(err)
	}
	r := recording{Path: source, Output: output, outputInfo: info}
	targets, err := availableTargets(c, r)
	if err != nil || len(targets) != 2 {
		t.Fatalf("expected source and output: %v %v", targets, err)
	}
	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, output); err != nil {
		t.Fatal(err)
	}
	if results, err := executeCleanup(c, []recording{r}, targets); err == nil || len(results) != 0 {
		t.Fatalf("a symlink should block the entire selection: %v %v", results, err)
	}
	for path, expected := range map[string]string{external: "outside", source: "input"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != expected {
			t.Fatalf("%s: got %q, %v", path, data, err)
		}
	}
}

func TestPublishDoesNotOverwriteUnexpectedOutput(t *testing.T) {
	dir := t.TempDir()
	tmp, final := filepath.Join(dir, "partial"), filepath.Join(dir, "final")
	testFile(t, tmp, "new", 0)
	testFile(t, final, "old", 0)
	if err := renameNew(tmp, final); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected a no-overwrite error, got %v", err)
	}
	if data, err := os.ReadFile(final); err != nil || string(data) != "old" {
		t.Fatalf("existing output changed: %q %v", data, err)
	}
}

func TestConfigLanguageAndRootChoice(t *testing.T) {
	c := testWorkspace(t)
	conf := filepath.Join(c.Base, "nabe.conf")
	testFile(t, conf, "source_dir='$base/source'\noutput_dir=output\n", 0)
	got, err := config.Load(c.Base, conf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Language != "en" || got.Initial != got.Source || !strings.HasSuffix(got.Source, "/$base/source") {
		t.Fatalf("unexpected defaults or literal path: %+v", got)
	}
	testFile(t, conf, "source_dir=\"$base/source\"\nscan_dir=\"$source_dir/日文\"\noutput_dir=output\nlanguage=zh\n", 0)
	got, err = config.Load(c.Base, conf)
	if err != nil || got.Language != "zh" || got.Initial != filepath.Join(c.Source, "日文") {
		t.Fatalf("unexpected config: %+v %v", got, err)
	}
	external := t.TempDir()
	got, scan, err := got.SelectRoot(external)
	if err != nil || scan != external || !strings.HasPrefix(got.Output, filepath.Join(c.Output, config.RootNamespace)+"/") {
		t.Fatalf("external root was not isolated: %+v %s %v", got, scan, err)
	}
	m := newModel()
	if m.language != "en" {
		t.Fatalf("default language = %q", m.language)
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("L")})
	if !strings.Contains(m.View(), "录像目录") {
		t.Fatal("language shortcut did not change the interface")
	}
}

func TestReencodeUpdatesSizeWithoutCountingTwice(t *testing.T) {
	m := testModel()
	path := "/source/直播間/录制-20260827.flv"
	n := m.index[path]
	n.publish("/output/reencoded.mp4", 120)
	if m.tree.stats.done != 1 || m.tree.stats.matchedInput != 500 || m.tree.stats.output != 120 {
		t.Fatalf("unexpected re-encode totals: %+v", m.tree.stats)
	}
}
