package export

import (
	"path/filepath"
	"slices"
	"testing"

	"nabe/internal/fileindex"

	"golang.org/x/sys/unix"
)

func TestFIFOIsNotAnOverwriteTarget(t *testing.T) {
	root := t.TempDir()
	input := writeIndexed(t, root, "movie.mkv")
	target := filepath.Join(root, "movie.av1.mp4")
	if err := unix.Mkfifo(target, 0600); err != nil {
		t.Fatal(err)
	}
	r := testRequest([]string{root}, []fileindex.File{input}, input)
	preview, err := r.Preview()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := r.Finalize(preview, Decisions{Default: Replace})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Tasks) != 0 || !slices.Equal(plan.Entries[0].Allowed, []Decision{Skip}) ||
		plan.Entries[0].Standard.State != Unsafe {
		t.Fatalf("a FIFO was treated as an ordinary target: %+v", plan)
	}
}
