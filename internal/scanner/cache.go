package scanner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"nabe/internal/filesystem"
	"nabe/internal/media"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	schemaVersion = 4
	applicationID = 0x4e414245 // NABE
)

// The SQLite lock and the probe budget belong to the same workspace index.
type Index struct {
	db    *sql.DB
	slots chan struct{}
}

func Open(ctx context.Context, path string) (*Index, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if media.KindOf(absolute) != "" {
		return nil, fmt.Errorf("database path uses a media file extension: %s", absolute)
	}
	if err := filesystem.CheckPath(absolute); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, err
	}
	name := filepath.ToSlash(absolute)
	// SQLite file URIs use a slash before Windows drive letters.
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: "_pragma=locking_mode(EXCLUSIVE)&_txlock=exclusive"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	// BEGIN EXCLUSIVE claims the database. SQLite retains the lock on this
	// connection across commits and releases it when the store closes.
	db.SetMaxOpenConns(1)
	if err := prepare(ctx, db); err != nil {
		db.Close()
		var failure *sqlite.Error
		if errors.As(err, &failure) && failure.Code()&0xff == sqlite3.SQLITE_BUSY {
			return nil, fmt.Errorf("index is in use: close the other instance using %s: %w", path, err)
		}
		return nil, err
	}
	return &Index{db: db, slots: make(chan struct{}, 2)}, nil
}

func prepare(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, version int
	if err := tx.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if id == applicationID && version == schemaVersion {
		return tx.Commit()
	}
	var objects int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil {
		return err
	}
	if id != 0 || version != 0 || objects != 0 {
		return fmt.Errorf("unsupported index database (application %d, schema %d). Choose a new database_file", id, version)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`
		CREATE TABLE snapshots (
			directory TEXT PRIMARY KEY NOT NULL,
			volume TEXT NOT NULL,
			files BLOB NOT NULL
		) WITHOUT ROWID;
		PRAGMA application_id = %d;
		PRAGMA user_version = %d;
	`, applicationID, schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Index) Close() error { return s.db.Close() }

type snapshot struct {
	Volume string
	Files  map[string]media.File
}

func (s *Index) load(ctx context.Context, directory string) (snapshot, error) {
	var cached snapshot
	var data []byte
	err := s.db.QueryRowContext(ctx, "SELECT volume, files FROM snapshots WHERE directory=?", directory).Scan(&cached.Volume, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return cached, nil
	}
	if err != nil {
		return snapshot{}, err
	}
	if err := json.Unmarshal(data, &cached.Files); err != nil {
		return snapshot{}, fmt.Errorf("read cached scan for %s: %w", directory, err)
	}
	for key, f := range cached.Files {
		relative := filepath.FromSlash(key)
		if !filepath.IsLocal(relative) || relative == "." || filepath.ToSlash(filepath.Clean(relative)) != key {
			return snapshot{}, fmt.Errorf("invalid path in file index: %q", key)
		}
		f.Path, f.Directory = filepath.Join(directory, relative), directory
		cached.Files[key] = f
	}
	return cached, nil
}

// Replace the entire scan in one statement.
func (s *Index) save(ctx context.Context, directory string, cached snapshot) error {
	files, err := json.Marshal(cached.Files)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO snapshots VALUES (?, ?, ?)
		ON CONFLICT(directory) DO UPDATE SET volume=excluded.volume, files=excluded.files
	`, directory, cached.Volume, files)
	return err
}
