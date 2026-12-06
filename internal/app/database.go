package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/store"
)

func openStore(ctx context.Context, c config.Settings) (*store.Store, error) {
	path, err := filesystem.ResolvePath(c.DatabaseFile)
	if err != nil {
		return nil, err
	}
	if filesystem.Contains(c.Source, path) || filesystem.Contains(c.Output, path) {
		return nil, fmt.Errorf("database must be outside the recording and output directories: %s", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := store.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	// Another instance may still own active jobs.
	if lock, err := filesystem.LockBatch(c.Layout().Temp()); err == nil {
		defer lock.Close()
		if err := db.Recover(ctx); err != nil {
			db.Close()
			return nil, err
		}
	}
	return db, nil
}
