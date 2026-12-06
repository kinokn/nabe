package app

import (
	"context"
	"testing"
	"time"

	"nabe/internal/filesystem"
	"nabe/internal/store"
	"nabe/internal/testfixture"
)

func TestOpenStoreRecoversTasksAfterBatchLockIsReleased(t *testing.T) {
	ctx := context.Background()
	c := testfixture.Workspace(t)
	db, err := openStore(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	roots := store.Roots{Source: c.Source, Output: c.Output}
	ids, err := db.Queue(ctx, roots, []store.Task{{Path: "running.flv"}, {Path: "queued.flv"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.StartTask(ctx, ids[0], "attempt.log", time.Now()); err != nil {
		t.Fatal(err)
	}
	assertReopenedStatuses := func(want map[string]string) {
		t.Helper()
		reopened, err := openStore(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		defer reopened.Close()
		tasks, err := reopened.Latest(ctx, roots, "")
		if err != nil || len(tasks) != len(want) {
			t.Fatalf("reopened tasks: %+v %v", tasks, err)
		}
		for _, task := range tasks {
			if task.Status != want[task.Path] {
				t.Errorf("%s: status = %q; want %q", task.Path, task.Status, want[task.Path])
			}
		}
	}
	func() {
		lock, err := filesystem.LockBatch(c.Layout().Temp())
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		assertReopenedStatuses(map[string]string{"running.flv": "running", "queued.flv": "queued"})
	}()
	assertReopenedStatuses(map[string]string{"running.flv": "interrupted", "queued.flv": "interrupted"})
}
