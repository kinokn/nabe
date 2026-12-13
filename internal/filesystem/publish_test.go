package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishDoesNotOverwriteUnexpectedOutput(t *testing.T) {
	dir := t.TempDir()
	tmp, final := filepath.Join(dir, "partial"), filepath.Join(dir, "final")
	for path, data := range map[string]string{tmp: "new", final: "old"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := publishNew(tmp, final, Stamp{}, Mounts{}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected a no-overwrite error, got %v", err)
	}
	if data, err := os.ReadFile(final); err != nil || string(data) != "old" {
		t.Fatalf("existing output changed: %q %v", data, err)
	}
}

func TestPublishRechecksMountStageAndCancellation(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "video.mp4")
	stage := filepath.Join(dir, "partial")
	if err := os.WriteFile(stage, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp, err := ReadStamp(stage)
	if err != nil {
		t.Fatal(err)
	}
	out, err := make(OutputPaths).InspectTarget(target, true)
	if err != nil {
		t.Fatal(err)
	}
	changed := out
	changed.Mounts.Session += "remounted"
	if err := changed.Publish(t.Context(), stage, stamp); err == nil {
		t.Fatal("crossed a mount change")
	}
	verified := stamp
	verified.ChangeTime--
	if err := out.Publish(t.Context(), stage, verified); !errors.Is(err, ErrFileChanged) {
		t.Fatalf("stale validation: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := out.Publish(ctx, stage, stamp); !errors.Is(err, context.Canceled) {
		t.Fatalf("published after cancellation: %v", err)
	}
	if err := out.Publish(t.Context(), stage, stamp); err != nil {
		t.Fatal(err)
	}
}

func TestParentCannotBeSuppliedOrReplacedByAnotherWriter(t *testing.T) {
	for _, replace := range []bool{false, true} {
		dir := t.TempDir()
		parent := filepath.Join(dir, "new")
		out, err := make(OutputPaths).InspectTarget(filepath.Join(parent, "video.mp4"), true)
		if err != nil {
			t.Fatal(err)
		}
		created := make(CreatedDirectories)
		if replace {
			if _, err := created.Prepare(out); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(parent, parent+".old"); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Mkdir(parent, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := created.Prepare(out); err == nil {
			t.Fatal("accepted foreign parent")
		}
	}
}
