package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"nabe/internal/config"
)

func TestOpenStoreProtectsMediaPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "clip.MP4")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := config.Settings{WorkingDir: root, DatabaseFile: path}
	if db, err := openStore(context.Background(), c); err == nil {
		db.Close()
		t.Fatal("opened media as SQLite")
	}
	alias := filepath.Join(root, "index.db")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	c.DatabaseFile = alias
	if db, err := openStore(context.Background(), c); err == nil {
		db.Close()
		t.Fatal("opened SQLite through a media symlink")
	}
	if data, err := os.ReadFile(path); err != nil || len(data) != 0 {
		t.Fatalf("media was modified: %q, %v", data, err)
	}
}
