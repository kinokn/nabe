package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/recording"

	tea "github.com/charmbracelet/bubbletea"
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

func TestDeleteTargetsAreExplicitAndUnchanged(t *testing.T) {
	c := testWorkspace(t)
	source := filepath.Join(c.Source, "record.flv")
	xml, output := filesystem.Stem(source)+".xml", filepath.Join(c.Output, "record.mp4")
	testFile(t, source, "input", 48*time.Hour)
	testFile(t, xml, "comments", 48*time.Hour)
	testFile(t, output, "encoded", 0)
	info, err := filesystem.Regular(output)
	if err != nil {
		t.Fatal(err)
	}
	r := recording.Recording{Path: source, Source: recording.File{Path: source}, Output: recording.Output{File: recording.File{Path: output, Info: info}}}
	targets, err := availableTargets(c, r)
	if err != nil || len(targets) != 3 {
		t.Fatalf("expected three eligible targets, got %v, %v", targets, err)
	}
	lock, err := filesystem.LockBatch(c.Layout().Temp())
	if err != nil {
		t.Fatal(err)
	}
	results, err := executeCleanup(c, []recording.Recording{r}, targets)
	lock.Close()
	if err == nil || len(results) != 0 {
		t.Fatalf("an active batch should block deletes: %v %v", results, err)
	}
	testFile(t, xml, "different comments", 48*time.Hour)
	if results, err := executeCleanup(c, []recording.Recording{r}, targets); err == nil || len(results) != 0 {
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
	if results, err := executeCleanup(c, []recording.Recording{r}, selected); err != nil || len(results) != 2 ||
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
	info, err := filesystem.Regular(output)
	if err != nil {
		t.Fatal(err)
	}
	r := recording.Recording{Path: source, Source: recording.File{Path: source}, Output: recording.Output{File: recording.File{Path: output, Info: info}}}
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
	if results, err := executeCleanup(c, []recording.Recording{r}, targets); err == nil || len(results) != 0 {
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
	if err := filesystem.RenameNew(tmp, final); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected a no-overwrite error, got %v", err)
	}
	if data, err := os.ReadFile(final); err != nil || string(data) != "old" {
		t.Fatalf("existing output changed: %q %v", data, err)
	}
}

func TestConfigLanguageAndRootChoice(t *testing.T) {
	c := testWorkspace(t)
	conf := filepath.Join(c.Base, "nabe.toml")
	testFile(t, conf, "source_dir = '$base/source'\noutput_dir = 'output'\n", 0)
	got, err := config.Load(c.Base, conf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Language != "en" || got.Initial != got.Source || !strings.HasSuffix(got.Source, "/$base/source") {
		t.Fatalf("unexpected defaults or literal path: %+v", got)
	}
	testFile(t, conf, "source_dir = 'source'\nscan_dir = 'source/日文'\noutput_dir = 'output'\nlanguage = 'zh'\n", 0)
	got, err = config.Load(c.Base, conf)
	if err != nil || got.Language != "zh" || got.Initial != filepath.Join(c.Source, "日文") {
		t.Fatalf("unexpected config: %+v %v", got, err)
	}
	external := t.TempDir()
	got, scan, err := got.SelectRoot(external)
	if err != nil || scan != external || !strings.HasPrefix(got.Output, filepath.Join(c.Output, filesystem.RootNamespace)+"/") {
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
