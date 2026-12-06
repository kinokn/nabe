package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSchemaAndAtomicReconciliation(t *testing.T) {
	ctx := context.Background()
	name := filepath.Join(t.TempDir(), "nabe.sqlite3")
	s, err := Open(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	r := Roots{"/source", "/output"}
	old, err := s.Load(ctx, r, "")
	if err != nil {
		t.Fatal(err)
	}
	f := File{Path: "房间/记录.flv", Input: Stamp{10, 20}}
	if err := s.Reconcile(ctx, r, "", "volume", old, []File{f}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMetadata(ctx, r, f.Path, f.Input, []byte(`{"fps":60}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Reconcile(ctx, r, "", "volume", old, nil, false); !errors.Is(err, ErrScanChanged) {
		t.Fatalf("stale scan should be rejected: %v", err)
	}
	snap, err := s.Load(ctx, r, "房间")
	if err != nil || len(snap.Files) != 1 {
		t.Fatalf("unexpected scoped snapshot: %+v %v", snap, err)
	}
	if err := s.Reconcile(ctx, r, "房间", "other volume", snap, nil, true); !errors.Is(err, ErrVolumeChanged) {
		t.Fatalf("rebuild on a changed mount should be rejected: %v", err)
	}
	data, err := s.Metadata(ctx, r, f.Path, f.Input)
	if err != nil || string(data) != `{"fps":60}` {
		t.Fatalf("failed transactions altered metadata: %q %v", data, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA user_version=999"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := Open(ctx, name); err == nil {
		t.Fatal("accepted a newer schema")
	}
	if _, err := os.Stat(name); err != nil {
		t.Fatal(err)
	}
}

func TestTaskRecoveryAndRebuildKeepsHistory(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "nabe.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	r := Roots{"/source", "/output"}
	old, err := s.Load(ctx, r, "")
	if err != nil {
		t.Fatal(err)
	}
	f := File{Path: "room/record.flv", Input: Stamp{30, 40}}
	if err := s.Reconcile(ctx, r, "", "volume", old, []File{f}, false); err != nil {
		t.Fatal(err)
	}
	ids, err := s.Queue(ctx, r, []Task{{Path: f.Path, Parameters: "first"}, {Path: f.Path, Parameters: "retry", Redo: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishTask(ctx, ids[0], Task{Status: "done", OutputSize: 12, End: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if err := s.StartTask(ctx, ids[1], "job.log", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Load(ctx, r, "room")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Reconcile(ctx, r, "room", "volume", snap, nil, true); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.History(ctx, r, f.Path)
	if err != nil || len(tasks) != 2 || tasks[0].Status != "interrupted" || tasks[0].Error == "" || tasks[0].Elapsed < 1000 ||
		tasks[0].Log != "job.log" || !tasks[0].Redo || tasks[1].Status != "done" || tasks[1].OutputSize != 12 {
		t.Fatalf("history after rebuild: %+v %v", tasks, err)
	}
}

func TestCopyPreservesCommittedWAL(t *testing.T) {
	dir := t.TempDir()
	source, destination := filepath.Join(dir, "old.db"), filepath.Join(dir, "new.db")
	ctx := context.Background()
	old, err := Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if _, err := old.db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
	roots := Roots{"/source", "/output"}
	if _, err := old.Queue(ctx, roots, []Task{{Path: "first.flv", Parameters: "{}"}}); err != nil {
		t.Fatal(err)
	}
	if err := Copy(ctx, source, destination); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Queue(ctx, roots, []Task{{Path: "second.flv", Parameters: "{}"}}); err != nil {
		t.Fatal(err)
	}
	if err := Copy(ctx, source, destination); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Open(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	tasks, err := snapshot.Latest(ctx, roots, "")
	if err != nil || len(tasks) != 1 || tasks[0].Path != "first.flv" {
		t.Fatalf("copied task history: %+v, %v", tasks, err)
	}
}
