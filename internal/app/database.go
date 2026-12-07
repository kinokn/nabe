package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"nabe/internal/config"
	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/store"
)

func openStore(ctx context.Context, c config.Settings) (*store.Store, error) {
	path := c.DatabaseFile
	if fileindex.KindOf(path) != "" {
		return nil, fmt.Errorf("database path uses a media file extension: %s", path)
	}
	if err := filesystem.CheckPath(path); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	return store.Open(ctx, path)
}
