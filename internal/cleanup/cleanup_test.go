package cleanup

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/testfixture"
)

func observed(t *testing.T, path string) recording.File {
	t.Helper()
	info, err := filesystem.Regular(path)
	if err != nil {
		t.Fatal(err)
	}
	return recording.File{Path: path, Info: info, Stamp: filesystem.Fingerprint(info)}
}

func paired(t *testing.T) (config.Settings, recording.Recording) {
	t.Helper()
	c := testfixture.Workspace(t)
	source := filepath.Join(c.Source, "clip.flv")
	xml := filepath.Join(c.Source, "clip.xml")
	output := filepath.Join(c.Output, "clip.mp4")
	for _, path := range []string{source, xml, output} {
		testfixture.File(t, path, "data", 48*time.Hour)
	}
	mounts, err := filesystem.InspectMounts(c.Source, c.Output)
	if err != nil {
		t.Fatal(err)
	}
	return c, recording.Recording{Path: source, Source: observed(t, source), Mounts: mounts,
		Danmaku: recording.Danmaku{File: observed(t, xml), State: recording.DanmakuPresent},
		Output:  recording.Output{File: observed(t, output), Verification: recording.Verified}}
}

func TestDeleteTargetsAreExplicitAndUnchanged(t *testing.T) {
	c, r := paired(t)
	records := []recording.Recording{r}
	selected := map[string]bool{r.Source.Path: true, r.Danmaku.Path: true}
	targets, err := Plan(c, records, selected)
	if err != nil || len(targets) != 2 {
		t.Fatalf("plan: %+v %v", targets, err)
	}
	lock, err := filesystem.LockBatch(c.Layout().Temp())
	if err != nil {
		t.Fatal(err)
	}
	results, err := Execute(c, records, targets)
	lock.Close()
	if err == nil || len(results) != 0 {
		t.Fatalf("lock: %+v %v", results, err)
	}
	if results, err := Execute(c, records, []Target{targets[0], targets[0]}); err == nil || len(results) != 0 {
		t.Fatalf("duplicate: %+v %v", results, err)
	}
	results, err = Execute(c, records, targets)
	if err != nil || len(results) != 2 || !results[0].Removed || !results[1].Removed || results[1].Target.Kind != Source {
		t.Fatalf("delete XML before original: %+v %v", results, err)
	}
	if data, err := os.ReadFile(r.Output.Path); err != nil || string(data) != "data" {
		t.Fatalf("unselected output: %q %v", data, err)
	}
}

func TestDeleteRejectsOutputSwappedForSymlink(t *testing.T) {
	c, r := paired(t)
	records := []recording.Recording{r}
	targets, err := Plan(c, records, map[string]bool{r.Source.Path: true, r.Output.Path: true})
	if err != nil || len(targets) != 2 || targets[0].Risk&BothVideos == 0 || targets[1].Risk&BothVideos == 0 {
		t.Fatalf("missing both-videos risk: %+v %v", targets, err)
	}
	external := filepath.Join(c.Base, "keep.mp4")
	testfixture.File(t, external, "outside", 0)
	if err := os.Remove(r.Output.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, r.Output.Path); err != nil {
		t.Fatal(err)
	}
	if results, err := Execute(c, records, targets); err == nil || len(results) != 0 {
		t.Fatalf("swap: %+v %v", results, err)
	}
	for path, want := range map[string]string{external: "outside", r.Source.Path: "data"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("%s: %q %v", path, data, err)
		}
	}
}

func TestDeleteUnmatchedXMLAndUnencodedOriginal(t *testing.T) {
	c, r := paired(t)
	r.Output = recording.Output{}
	orphan := filepath.Join(c.Source, "orphan.XML")
	testfixture.File(t, orphan, "comments", 48*time.Hour)
	records := []recording.Recording{r, {Path: orphan, Mounts: r.Mounts,
		Danmaku: recording.Danmaku{File: observed(t, orphan), State: recording.DanmakuPresent}}}
	targets, err := Plan(c, records, map[string]bool{r.Source.Path: true, orphan: true})
	if err != nil || len(targets) != 2 || targets[0].Risk != UnencodedOriginal|OnlyVideo || targets[1].Risk != 0 {
		t.Fatalf("risks: %+v %v", targets, err)
	}
	if results, err := Execute(c, records, targets); err != nil || len(results) != 2 || !results[1].Removed || !results[0].Removed {
		t.Fatalf("delete explicit risky files: %+v %v", results, err)
	}
}
