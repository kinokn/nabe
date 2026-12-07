package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
)

func TestUnrecognizedDatabaseIsPreserved(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "previous.db")
	previous, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer previous.Close()
	if _, err := previous.Exec("CREATE TABLE previous (name TEXT); INSERT INTO previous VALUES ('keep'); PRAGMA user_version=2"); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(ctx, path); err == nil {
		db.Close()
		t.Fatal("opened an old database schema")
	}
	var value string
	if err := previous.QueryRow("SELECT name FROM previous").Scan(&value); err != nil || value != "keep" {
		t.Fatalf("old data: %q, %v", value, err)
	}
}

func TestScanRevisionGuardsWritesAndPruningKeepsHistory(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, err := Open(ctx, filepath.Join(root, "nabe.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := fileindex.File{
		Path: filepath.Join(root, "a.mp4"), RelativePath: "a.mp4", Kind: fileindex.Video,
		Stamp: filesystem.Stamp{Size: 1, MTime: 2, ChangeTime: 3, Identity: "file"}, ProbeStatus: fileindex.Pending,
	}
	initial, err := db.Load(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]fileindex.File{f.RelativePath: f}
	first, err := db.SaveDiscovery(ctx, root, "volume", initial, found)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("INSERT INTO tasks VALUES (1, ?, 'args', 'success', 'log', 100, 200)", f.Path); err != nil {
		t.Fatal(err)
	}
	old, err := db.Load(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.SaveDiscovery(ctx, root, "volume", old, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveDiscovery(ctx, root, "volume", old, found); !errors.Is(err, ErrScanChanged) {
		t.Fatalf("stale scan replaced discovery: %v", err)
	}
	if err := db.SaveProbe(ctx, root, first, f); !errors.Is(err, ErrScanChanged) {
		t.Fatalf("stale scan updated metadata: %v", err)
	}
	if err := db.Prune(ctx, root, first, old, nil); !errors.Is(err, ErrScanChanged) {
		t.Fatalf("stale scan was allowed to prune: %v", err)
	}
	if err := db.Prune(ctx, root, second, old, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, err := db.Load(ctx, root)
	if err != nil || len(snapshot.Files) != 0 {
		t.Fatalf("files after pruning: %+v, %v", snapshot.Files, err)
	}
	var params, result, log string
	if err := db.db.QueryRow("SELECT parameters, result, log FROM tasks WHERE path=?", f.Path).
		Scan(&params, &result, &log); err != nil || params != "args" || result != "success" || log != "log" {
		t.Fatalf("task history changed: %q %q %q, %v", params, result, log, err)
	}
}
