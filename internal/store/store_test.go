package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"nabe/internal/filesystem"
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
	f := File{Path: "房间/记录.flv", Input: filesystem.Stamp{Size: 10, MTime: 20}}
	if err := s.Reconcile(ctx, r, "", "volume", old, Inventory{Files: map[string]File{f.Path: f}}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMetadata(ctx, r, f.Path, f.Input, []byte(`{"fps":60}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Reconcile(ctx, r, "", "volume", old, Inventory{}, false); !errors.Is(err, ErrScanChanged) {
		t.Fatalf("stale scan should be rejected: %v", err)
	}
	snap, err := s.Load(ctx, r, "房间")
	if err != nil || len(snap.Files) != 1 {
		t.Fatalf("unexpected scoped snapshot: %+v %v", snap, err)
	}
	if err := s.Reconcile(ctx, r, "房间", "other volume", snap, Inventory{}, true); !errors.Is(err, ErrVolumeChanged) {
		t.Fatalf("rebuild on a changed mount should be rejected: %v", err)
	}
	data, err := s.Metadata(ctx, r, f.Path, f.Input)
	if err != nil || string(data) != `{"fps":60}` {
		t.Fatalf("failed transactions altered metadata: %q %v", data, err)
	}
	if err := s.Close(); err != nil {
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
	f := File{Path: "room/record.flv", Input: filesystem.Stamp{Size: 30, MTime: 40}}
	if err := s.Reconcile(ctx, r, "", "volume", old, Inventory{Files: map[string]File{f.Path: f}}, false); err != nil {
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
	if err := s.Reconcile(ctx, r, "room", "volume", snap, Inventory{}, true); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.History(ctx, r, f.Path)
	if err != nil || len(tasks) != 2 || tasks[0].Status != "interrupted" || tasks[0].Error == "" || tasks[0].Elapsed < 1000 ||
		tasks[0].Log != "job.log" || !tasks[0].Redo || tasks[1].Status != "done" || tasks[1].OutputSize != 12 {
		t.Fatalf("history after rebuild: %+v %v", tasks, err)
	}
}

func TestOpenRejectsOtherSchemasWithoutMutatingDatabase(t *testing.T) {
	for _, version := range []int{1, 999} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "other.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.ExecContext(ctx, fmt.Sprintf(`
				PRAGMA user_version=%d;
				CREATE TABLE marker (value TEXT);
				INSERT INTO marker VALUES ('original');
			`, version)); err != nil {
				t.Fatal(err)
			}
			if s, err := Open(ctx, path); err == nil {
				s.Close()
				t.Fatal("opened an unsupported database schema")
			}
			var savedVersion, tableCount int
			var value string
			if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&savedVersion); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&tableCount); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRowContext(ctx, "SELECT value FROM marker").Scan(&value); err != nil {
				t.Fatal(err)
			}
			if savedVersion != version || tableCount != 1 || value != "original" {
				t.Fatalf("schema guard changed database: version %d, tables %d, marker %q", savedVersion, tableCount, value)
			}
		})
	}
}
