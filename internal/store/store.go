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

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

var ErrScanChanged = errors.New("another scan updated the index. Press r to refresh")
var ErrVolumeChanged = errors.New("source or output filesystem changed")

type Store struct{ db *sql.DB }

type Roots struct{ Source, Output string }

type Stamp struct{ Size, MTime int64 }

type File struct {
	Path            string
	Input, XML, Out Stamp
	Flags           int
}

type Snapshot struct {
	Volume   string
	Revision int64
	Files    map[string]File
}

const schema = `
CREATE TABLE roots (
	id INTEGER PRIMARY KEY,
	source TEXT NOT NULL,
	output TEXT NOT NULL,
	volume TEXT NOT NULL DEFAULT '',
	revision INTEGER NOT NULL DEFAULT 0,
	UNIQUE(source, output)
);
CREATE TABLE files (
	root_id INTEGER NOT NULL REFERENCES roots(id),
	path TEXT NOT NULL,
	size INTEGER NOT NULL,
	mtime INTEGER NOT NULL,
	xml_size INTEGER NOT NULL,
	xml_mtime INTEGER NOT NULL,
	out_size INTEGER NOT NULL,
	out_mtime INTEGER NOT NULL,
	flags INTEGER NOT NULL,
	PRIMARY KEY(root_id, path)
) WITHOUT ROWID;
CREATE TABLE metadata (
	root_id INTEGER NOT NULL,
	path TEXT NOT NULL,
	data TEXT NOT NULL,
	PRIMARY KEY(root_id, path),
	FOREIGN KEY(root_id, path) REFERENCES files(root_id, path) ON DELETE CASCADE
) WITHOUT ROWID;
CREATE TRIGGER invalidate_metadata AFTER UPDATE OF size, mtime ON files
WHEN old.size != new.size OR old.mtime != new.mtime
BEGIN
	DELETE FROM metadata WHERE root_id = old.root_id AND path = old.path;
END;
CREATE TABLE tasks (
	id INTEGER PRIMARY KEY,
	root_id INTEGER NOT NULL REFERENCES roots(id),
	path TEXT NOT NULL,
	status TEXT NOT NULL,
	redo INTEGER NOT NULL,
	parameters TEXT NOT NULL,
	log TEXT NOT NULL DEFAULT '',
	queued_at INTEGER NOT NULL,
	started_at INTEGER NOT NULL DEFAULT 0,
	finished_at INTEGER NOT NULL DEFAULT 0,
	elapsed_ms INTEGER NOT NULL DEFAULT 0,
	output_size INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT ''
);
CREATE INDEX tasks_by_file ON tasks(root_id, path, id DESC);
`

func databaseURI(path, query string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	name := filepath.ToSlash(absolute)
	// SQLite accepts a local Windows drive or a slash-prefixed drive in a file URI.
	if !strings.HasPrefix(name, "/") {
		name = "/" + name
	}
	uri := url.URL{Scheme: "file", Path: name, RawQuery: query}
	return uri.String(), nil
}

func Open(ctx context.Context, path string) (*Store, error) {
	uri, err := databaseURI(path, "_pragma=busy_timeout(4000)&_pragma=foreign_keys(1)&_txlock=immediate")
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
		switch version {
		case schemaVersion:
			return nil
		case 0:
			if _, err := tx.ExecContext(ctx, schema); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
			return err
		default:
			return fmt.Errorf("unsupported SQLite schema version %d (supported: %d)", version, schemaVersion)
		}
	}); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Copy snapshots a legacy database, including committed WAL contents, without
// overwriting a destination database.
func Copy(ctx context.Context, source, destination string) error {
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	uri, err := databaseURI(source, "mode=ro&_pragma=busy_timeout(4000)")
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return err
	}
	defer db.Close()
	file, err := os.CreateTemp(filepath.Dir(destination), ".nabe-db-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Close(); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", file.Name()); err != nil {
		return err
	}
	if err := os.Link(file.Name(), destination); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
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

func rootID(ctx context.Context, tx *sql.Tx, r Roots) (int64, error) {
	if _, err := tx.ExecContext(ctx, "INSERT INTO roots(source, output) VALUES(?, ?) ON CONFLICT DO NOTHING", r.Source, r.Output); err != nil {
		return 0, err
	}
	var id int64
	err := tx.QueryRowContext(ctx, "SELECT id FROM roots WHERE source=? AND output=?", r.Source, r.Output).Scan(&id)
	return id, err
}

const rootFilter = "root_id=(SELECT id FROM roots WHERE source=? AND output=?)"

// A slash-delimited range uses the primary key for subtree scans.
func subtree(column, prefix string) (string, []any) {
	if prefix == "" {
		return "", nil
	}
	return " AND " + column + ">=? AND " + column + "<?", []any{prefix + "/", prefix + "0"}
}

func (s *Store) Load(ctx context.Context, r Roots, prefix string) (Snapshot, error) {
	result := Snapshot{Files: make(map[string]File)}
	where, args := subtree("f.path", prefix)
	// One statement provides a consistent snapshot, including the empty-root revision.
	const query = `SELECT r.volume, r.revision, f.path, f.size, f.mtime, f.xml_size, f.xml_mtime,
		f.out_size, f.out_mtime, f.flags
		FROM roots r LEFT JOIN files f ON f.root_id=r.id`
	rows, err := s.db.QueryContext(ctx, query+where+" WHERE r.source=? AND r.output=?", append(args, r.Source, r.Output)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var f File
		var path sql.NullString
		var size, mt, xs, xm, os, om, flags sql.NullInt64
		if err := rows.Scan(&result.Volume, &result.Revision, &path, &size, &mt, &xs, &xm, &os, &om, &flags); err != nil {
			return result, err
		}
		if path.Valid {
			f = File{Path: path.String, Input: Stamp{size.Int64, mt.Int64}, XML: Stamp{xs.Int64, xm.Int64},
				Out: Stamp{os.Int64, om.Int64}, Flags: int(flags.Int64)}
			result.Files[f.Path] = f
		}
	}
	return result, rows.Err()
}

// Reconcile is called after a complete scan. Other directories and task history are untouched.
func (s *Store) Reconcile(ctx context.Context, r Roots, prefix, volume string, old Snapshot, files []File, rebuild bool) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		id, err := rootID(ctx, tx, r)
		if err != nil {
			return err
		}
		var current Snapshot
		if err := tx.QueryRowContext(ctx, "SELECT volume, revision FROM roots WHERE id=?", id).Scan(&current.Volume, &current.Revision); err != nil {
			return err
		}
		if current.Volume != "" && current.Volume != volume {
			return ErrVolumeChanged
		}
		if current.Revision != old.Revision {
			return ErrScanChanged
		}
		changed := current.Volume != volume || rebuild
		if rebuild {
			where, args := subtree("path", prefix)
			if _, err := tx.ExecContext(ctx, "DELETE FROM metadata WHERE root_id=?"+where, append([]any{id}, args...)...); err != nil {
				return err
			}
		}
		upsert, err := tx.PrepareContext(ctx, `INSERT INTO files VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(root_id, path) DO UPDATE SET size=excluded.size, mtime=excluded.mtime,
			xml_size=excluded.xml_size, xml_mtime=excluded.xml_mtime, out_size=excluded.out_size, out_mtime=excluded.out_mtime, flags=excluded.flags`)
		if err != nil {
			return err
		}
		defer upsert.Close()
		seen := make(map[string]bool, len(files))
		for _, f := range files {
			seen[f.Path] = true
			if before, ok := old.Files[f.Path]; ok && f == before {
				continue
			}
			changed = true
			if _, err := upsert.ExecContext(ctx, id, f.Path, f.Input.Size, f.Input.MTime, f.XML.Size, f.XML.MTime,
				f.Out.Size, f.Out.MTime, f.Flags); err != nil {
				return err
			}
		}
		for path := range old.Files {
			if !seen[path] {
				changed = true
				if _, err := tx.ExecContext(ctx, "DELETE FROM files WHERE root_id=? AND path=?", id, path); err != nil {
					return err
				}
			}
		}
		if changed {
			_, err = tx.ExecContext(ctx, "UPDATE roots SET volume=?, revision=revision+1 WHERE id=?", volume, id)
		}
		return err
	})
}

func (s *Store) Metadata(ctx context.Context, r Roots, path string, stamp Stamp) ([]byte, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT m.data FROM metadata m JOIN files f USING(root_id, path)
		WHERE m.`+rootFilter+` AND m.path=? AND f.size=? AND f.mtime=?`, r.Source, r.Output, path, stamp.Size, stamp.MTime).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(data), err
}

func (s *Store) SaveMetadata(ctx context.Context, r Roots, path string, stamp Stamp, data []byte) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO metadata(root_id,path,data)
			SELECT root_id,path,? FROM files WHERE `+rootFilter+` AND path=? AND size=? AND mtime=?
			ON CONFLICT(root_id,path) DO UPDATE SET data=excluded.data`, string(data), r.Source, r.Output, path, stamp.Size, stamp.MTime)
		return err
	})
}

// Published records the fingerprint of an output the transcoder has already inspected.
// Reconciliation still checks that the actual output exists and has this fingerprint.
func (s *Store) Published(ctx context.Context, r Roots, path string, input, xml, output Stamp, flags int) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.ExecContext(ctx, `UPDATE files SET out_size=?, out_mtime=?, flags=? WHERE `+rootFilter+
			` AND path=? AND size=? AND mtime=? AND xml_size=? AND xml_mtime=?`,
			output.Size, output.MTime, flags, r.Source, r.Output, path, input.Size, input.MTime, xml.Size, xml.MTime)
		if err != nil {
			return err
		}
		changed, err := rows.RowsAffected()
		if err != nil || changed == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE roots SET revision=revision+1 WHERE source=? AND output=?", r.Source, r.Output)
		return err
	})
}
