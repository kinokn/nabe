package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"nabe/internal/fileindex"
)

type Snapshot struct {
	Volume string
	Files  map[string]fileindex.File
}

func (s *Store) Load(ctx context.Context, directory string) (Snapshot, error) {
	var snapshot Snapshot
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT volume, files FROM snapshots WHERE directory=?", directory).Scan(&snapshot.Volume, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshot, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	if err := json.Unmarshal(data, &snapshot.Files); err != nil {
		return Snapshot{}, fmt.Errorf("read cached scan for %s: %w", directory, err)
	}
	for key, f := range snapshot.Files {
		relative := filepath.FromSlash(key)
		if !filepath.IsLocal(relative) || relative == "." || filepath.ToSlash(filepath.Clean(relative)) != key {
			return Snapshot{}, fmt.Errorf("invalid path in file index: %q", key)
		}
		f.Path, f.Directory, f.RelativePath = filepath.Join(directory, relative), directory, key
		f.Kind = fileindex.KindOf(relative)
		snapshot.Files[key] = f
	}
	return snapshot, nil
}

// Save replaces one directory's cache in a single SQLite statement.
func (s *Store) Save(ctx context.Context, directory string, snapshot Snapshot) error {
	files, err := json.Marshal(snapshot.Files)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO snapshots VALUES (?, ?, ?)
		ON CONFLICT(directory) DO UPDATE SET volume=excluded.volume, files=excluded.files
	`, directory, snapshot.Volume, files)
	return err
}
