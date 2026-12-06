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

	"nabe/internal/filesystem"

	_ "modernc.org/sqlite"
)

const schemaVersion = 2

var ErrScanChanged = errors.New("another scan updated the index")
var ErrVolumeChanged = errors.New("source or output filesystem changed")

type Store struct{ db *sql.DB }

type Roots struct{ Source, Output string }

type File struct {
	Path            string
	Input, XML, Out filesystem.Stamp
	Flags           int
}

type UnmatchedKind int

const (
	UnmatchedOutput UnmatchedKind = iota + 1
	UnmatchedDanmaku
)

type UnmatchedKey struct {
	Path string
	Kind UnmatchedKind
}

type Inventory struct {
	Files     map[string]File
	Unmatched map[UnmatchedKey]filesystem.Stamp
}

type Snapshot struct {
	Volume   string
	Revision int64
	Inventory
}

const unmatchedSchema = `
CREATE TABLE unmatched (
	root_id INTEGER NOT NULL REFERENCES roots(id),
	path TEXT NOT NULL,
	kind INTEGER NOT NULL,
	size INTEGER NOT NULL,
	mtime INTEGER NOT NULL,
	PRIMARY KEY(root_id, path, kind)
) WITHOUT ROWID;
`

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
		case 1:
			// Keep v1 fingerprints, metadata and task history in place.
		default:
			return fmt.Errorf("unsupported SQLite schema version %d (supported: %d)", version, schemaVersion)
		}
		if _, err := tx.ExecContext(ctx, unmatchedSchema); err != nil {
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
	result := Snapshot{Inventory: Inventory{Files: make(map[string]File), Unmatched: make(map[UnmatchedKey]filesystem.Stamp)}}
	where, args := subtree("path", prefix)
	// The two inventories and root revision come from the same SQLite read snapshot.
	query := `WITH root AS (SELECT id, volume, revision FROM roots WHERE source=? AND output=?)
		SELECT volume, revision, '', 0, 0, 0, 0, 0, 0, 0, 0 FROM root
		UNION ALL
		SELECT volume, revision, path, 0, size, mtime, xml_size, xml_mtime, out_size, out_mtime, flags
		  FROM root JOIN files ON root_id=id WHERE 1=1` + where + `
		UNION ALL
		SELECT volume, revision, path, kind, size, mtime, 0, 0, 0, 0, 0
		  FROM root JOIN unmatched ON root_id=id WHERE 1=1` + where
	params := append([]any{r.Source, r.Output}, args...)
	rows, err := s.db.QueryContext(ctx, query, append(params, args...)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var f File
		var kind UnmatchedKind
		if err := rows.Scan(&result.Volume, &result.Revision, &f.Path, &kind, &f.Input.Size, &f.Input.MTime,
			&f.XML.Size, &f.XML.MTime, &f.Out.Size, &f.Out.MTime, &f.Flags); err != nil {
			return result, err
		}
		if kind != 0 {
			result.Unmatched[UnmatchedKey{Path: f.Path, Kind: kind}] = f.Input
		} else if f.Path != "" {
			result.Files[f.Path] = f
		}
	}
	return result, rows.Err()
}

// Reconcile is called after a complete scan. Other directories and task history are untouched.
func (s *Store) Reconcile(ctx context.Context, r Roots, prefix, volume string, old Snapshot, observed Inventory, rebuild bool) error {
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
		for _, f := range observed.Files {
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
			if _, seen := observed.Files[path]; !seen {
				changed = true
				if _, err := tx.ExecContext(ctx, "DELETE FROM files WHERE root_id=? AND path=?", id, path); err != nil {
					return err
				}
			}
		}
		for key, stamp := range observed.Unmatched {
			if before, ok := old.Unmatched[key]; ok && before == stamp {
				continue
			}
			changed = true
			if _, err := tx.ExecContext(ctx, `INSERT INTO unmatched VALUES(?, ?, ?, ?, ?)
				ON CONFLICT(root_id,path,kind) DO UPDATE SET size=excluded.size, mtime=excluded.mtime`,
				id, key.Path, key.Kind, stamp.Size, stamp.MTime); err != nil {
				return err
			}
		}
		for key := range old.Unmatched {
			if _, seen := observed.Unmatched[key]; !seen {
				changed = true
				if _, err := tx.ExecContext(ctx, "DELETE FROM unmatched WHERE root_id=? AND path=? AND kind=?", id, key.Path, key.Kind); err != nil {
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

func (s *Store) Metadata(ctx context.Context, r Roots, path string, stamp filesystem.Stamp) ([]byte, error) {
	var data string
	err := s.db.QueryRowContext(ctx, `SELECT m.data FROM metadata m JOIN files f USING(root_id, path)
		WHERE m.`+rootFilter+` AND m.path=? AND f.size=? AND f.mtime=?`, r.Source, r.Output, path, stamp.Size, stamp.MTime).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return []byte(data), err
}

func (s *Store) SaveMetadata(ctx context.Context, r Roots, path string, stamp filesystem.Stamp, data []byte) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO metadata(root_id,path,data)
			SELECT root_id,path,? FROM files WHERE `+rootFilter+` AND path=? AND size=? AND mtime=?
			ON CONFLICT(root_id,path) DO UPDATE SET data=excluded.data`, string(data), r.Source, r.Output, path, stamp.Size, stamp.MTime)
		return err
	})
}

// Published records the fingerprint of an output the transcoder has already inspected.
// Reconciliation still checks that the actual output exists and has this fingerprint.
func (s *Store) Published(ctx context.Context, r Roots, path string, input, xml, output filesystem.Stamp, flags int) error {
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
