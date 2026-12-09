package app

import (
	"os"
	"path/filepath"
	"testing"

	"nabe/internal/config"
)

func TestOpenStoreProtectsMediaPath(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "clip.MP4")
	const contents = "video data"
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	c := config.Settings{DatabaseFile: path}
	if db, err := openStore(t.Context(), c); err == nil {
		db.Close()
		t.Fatal("opened media as SQLite")
	}
	alias := filepath.Join(root, "index.db")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	c.DatabaseFile = alias
	if db, err := openStore(t.Context(), c); err == nil {
		db.Close()
		t.Fatal("opened SQLite through a media symlink")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != contents {
		t.Fatalf("media was modified: %q, %v", data, err)
	}
}
