package export

import (
	"errors"
	"path/filepath"
	"testing"

	"nabe/internal/filesystem"

	"golang.org/x/sys/unix"
)

func TestFIFOIsNotAnOverwriteTarget(t *testing.T) {
	root := t.TempDir()
	input := writeIndexed(t, root, "movie.mkv")
	target := filepath.Join(root, "movie.av1.mp4")
	if err := unix.Mkfifo(target, 0600); err != nil {
		t.Fatal(err)
	}
	r := testRequest(input)
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := r.Finalize(t.Context(), preview, Decisions{Default: Replace}, testProbe(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.review.Tasks) != 0 || len(plan.review.Skipped) != 1 || plan.review.Skipped[0].CanReplace() ||
		!errors.Is(plan.review.Skipped[0].Problem, filesystem.ErrUnsafeOutput) {
		t.Fatalf("a FIFO was treated as an ordinary target: %+v", plan)
	}
}
