package scanner

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIndexHasOneOwnerUntilClosed(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library #1.db")
	for _, mode := range []string{"new", "existing"} {
		t.Run(mode, func(t *testing.T) {
			first, err := Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer first.Close()
			if second, err := Open(ctx, path); err == nil {
				second.Close()
				t.Fatal("another connection opened the same index")
			} else if !strings.Contains(err.Error(), "index is in use") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestExistingUnrecognizedDatabasesArePreserved(t *testing.T) {
	// Reject an old Nabe schema and an unrelated database at our version.
	for _, meta := range []struct{ id, version int }{{applicationID, schemaVersion - 1}, {0, schemaVersion}} {
		path := filepath.Join(t.TempDir(), "previous.db")
		previous, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = previous.Exec(fmt.Sprintf("CREATE TABLE previous (name TEXT); INSERT INTO previous VALUES ('keep'); PRAGMA application_id=%d; PRAGMA user_version=%d", meta.id, meta.version))
		if err != nil {
			previous.Close()
			t.Fatal(err)
		}
		previous.Close()

		if db, err := Open(t.Context(), path); err == nil {
			db.Close()
			t.Fatalf("index accepted database %+v", meta)
		}
		previous, err = sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		var value string
		err = previous.QueryRow("SELECT name FROM previous").Scan(&value)
		previous.Close()
		if err != nil || value != "keep" {
			t.Fatalf("old data: %q, %v", value, err)
		}
	}
}

func TestOpenProtectsMediaPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "clip.MP4")
	// SQLite would initialize an empty file if the path guard were bypassed.
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "index.db")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{path, alias} {
		if db, err := Open(t.Context(), candidate); err == nil {
			db.Close()
			t.Fatalf("opened media as SQLite via %s", candidate)
		}
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("media was modified: %q, %v", data, err)
	}
}
