package store

import (
	"database/sql"
	"fmt"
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
	for _, version := range []int{3, 4} {
		path := filepath.Join(t.TempDir(), "previous.db")
		previous, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		_, err = previous.Exec(fmt.Sprintf("CREATE TABLE previous (name TEXT); INSERT INTO previous VALUES ('keep'); PRAGMA user_version=%d", version))
		if err != nil {
			previous.Close()
			t.Fatal(err)
		}
		previous.Close()

		if db, err := Open(t.Context(), path); err == nil {
			db.Close()
			t.Fatalf("index accepted foreign database with schema version %d", version)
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
