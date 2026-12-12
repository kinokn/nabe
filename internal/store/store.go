package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	schemaVersion = 4
	applicationID = 0x4e414245 // NABE
)

type Store struct{ db *sql.DB }

func Open(ctx context.Context, path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if fileindex.KindOf(absolute) != "" {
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
	return &Store{db: db}, nil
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

func (s *Store) Close() error { return s.db.Close() }
