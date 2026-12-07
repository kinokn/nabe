package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const schemaVersion = 3

var ErrScanChanged = errors.New("another scan updated the index")

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE directories (
	path TEXT PRIMARY KEY NOT NULL,
	volume TEXT NOT NULL,
	revision INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE files (
	directory TEXT NOT NULL REFERENCES directories(path),
	path TEXT NOT NULL,
	kind TEXT NOT NULL CHECK(kind IN ('video', 'xml')),
	size INTEGER NOT NULL,
	mtime INTEGER NOT NULL,
	change_time INTEGER NOT NULL,
	identity TEXT NOT NULL,
	probe_status TEXT NOT NULL,
	media_json TEXT NOT NULL DEFAULT '',
	probe_error TEXT NOT NULL DEFAULT '',
	PRIMARY KEY(directory, path),
	CHECK(
		(kind = 'xml' AND probe_status = '' AND media_json = '' AND probe_error = '') OR
		(kind = 'video' AND (
			(probe_status = 'pending' AND media_json = '' AND probe_error = '') OR
			(probe_status = 'ready' AND media_json != '' AND probe_error = '') OR
			(probe_status = 'failed' AND media_json = '' AND probe_error != '')
		))
	)
) WITHOUT ROWID;
CREATE TABLE tasks (
	id INTEGER PRIMARY KEY,
	path TEXT NOT NULL,
	parameters TEXT NOT NULL,
	result TEXT NOT NULL,
	log TEXT NOT NULL,
	started_at INTEGER NOT NULL,
	finished_at INTEGER NOT NULL
);
CREATE INDEX tasks_by_file ON tasks(path, id DESC);
`

func databaseURI(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	name := filepath.ToSlash(absolute)
	// SQLite accepts a local Windows drive or a slash-prefixed drive in a file URI.
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: "_pragma=busy_timeout(4000)&_pragma=foreign_keys(1)&_txlock=immediate"}
	return uri.String(), nil
}

func Open(ctx context.Context, path string) (*Store, error) {
	uri, err := databaseURI(path)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.write(ctx, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		if version == schemaVersion {
			return nil
		}
		if version != 0 {
			return fmt.Errorf("unsupported SQLite schema version %d (expected %d). Configure a new database_file", version, schemaVersion)
		}
		var objects int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil {
			return err
		}
		if objects != 0 {
			return errors.New("SQLite database already contains another schema. Configure a new database_file")
		}
		if _, err := tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) write(ctx context.Context, op func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := op(tx); err != nil {
		return err
	}
	return tx.Commit()
}
