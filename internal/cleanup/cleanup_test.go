package cleanup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/testfixture"
)

func TestDeleteTargetsAreExplicitAndUnchanged(t *testing.T) {
	c := testfixture.Workspace(t)
	source := filepath.Join(c.Source, "record.flv")
	xml, output := filesystem.Stem(source)+".xml", filepath.Join(c.Output, "record.mp4")
	testfixture.File(t, source, "input", 48*time.Hour)
	testfixture.File(t, xml, "comments", 48*time.Hour)
	testfixture.File(t, output, "encoded", 0)
	info, err := filesystem.Regular(output)
	if err != nil {
		t.Fatal(err)
	}
	r := recording.Recording{Path: source, Source: recording.File{Path: source}, Output: recording.Output{File: recording.File{Path: output, Info: info}}}
	targets, err := Plan(c, []recording.Recording{r})
	if err != nil || len(targets) != 3 {
		t.Fatalf("expected three eligible targets, got %v, %v", targets, err)
	}
	lock, err := filesystem.LockBatch(c.Layout().Temp())
	if err != nil {
		t.Fatal(err)
	}
	results, err := Execute(c, []recording.Recording{r}, targets)
	lock.Close()
	if err == nil || len(results) != 0 {
		t.Fatalf("an active batch should block deletes: %v %v", results, err)
	}
	testfixture.File(t, xml, "different comments", 48*time.Hour)
	if results, err := Execute(c, []recording.Recording{r}, targets); err == nil || len(results) != 0 {
		t.Fatalf("a changed file should block the entire selection: %v %v", results, err)
	}
	for _, path := range []string{source, xml, output} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("rejected plan affected %s: %v", path, err)
		}
	}
	targets, err = Plan(c, []recording.Recording{r})
	if err != nil {
		t.Fatal(err)
	}
	var selected []Target
	for _, target := range targets {
		if target.kind == Source || target.kind == Danmaku {
			selected = append(selected, target)
		}
	}
	if results, err := Execute(c, []recording.Recording{r}, selected); err != nil || len(results) != 2 ||
		!results[0].Removed || !results[1].Removed || results[1].Target.Kind() != Source {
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
	c := testfixture.Workspace(t)
	source := filepath.Join(c.Source, "record.flv")
	output := filepath.Join(c.Output, "record.mp4")
	external := filepath.Join(c.Base, "keep.mp4")
	testfixture.File(t, source, "input", 48*time.Hour)
	testfixture.File(t, output, "encoded", 0)
	testfixture.File(t, external, "outside", 0)
	info, err := filesystem.Regular(output)
	if err != nil {
		t.Fatal(err)
	}
	r := recording.Recording{Path: source, Source: recording.File{Path: source}, Output: recording.Output{File: recording.File{Path: output, Info: info}}}
	targets, err := Plan(c, []recording.Recording{r})
	if err != nil || len(targets) != 2 {
		t.Fatalf("expected source and output: %v %v", targets, err)
	}
	if err := os.Remove(output); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, output); err != nil {
		t.Fatal(err)
	}
	if results, err := Execute(c, []recording.Recording{r}, targets); err == nil || len(results) != 0 {
		t.Fatalf("a symlink should block the entire selection: %v %v", results, err)
	}
	for path, expected := range map[string]string{external: "outside", source: "input"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != expected {
			t.Fatalf("%s: got %q, %v", path, data, err)
		}
	}
}

func TestExecuteRejectsDuplicateTargetsBeforeDeleting(t *testing.T) {
	c := testfixture.Workspace(t)
	source := filepath.Join(c.Source, "record.flv")
	testfixture.File(t, source, "input", 48*time.Hour)
	info, err := filesystem.Regular(source)
	if err != nil {
		t.Fatal(err)
	}
	files := []recording.Recording{{Path: source, Source: recording.File{Path: source, Info: info}}}
	targets, err := Plan(c, files)
	if err != nil || len(targets) != 1 {
		t.Fatalf("plan: %+v, %v", targets, err)
	}
	if results, err := Execute(c, files, []Target{targets[0], targets[0]}); err == nil || len(results) != 0 {
		t.Fatalf("invalid selection should fail before removal: %+v, %v", results, err)
	}
	if contents, err := os.ReadFile(source); err != nil || string(contents) != "input" {
		t.Fatalf("source changed: %s, %v", contents, err)
	}
}
