package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"

	"nabe/internal/fileindex"
)

type Snapshot struct {
	Volume   string
	Revision int64
	Files    map[string]fileindex.File
}

func (s *Store) Load(ctx context.Context, directory string) (Snapshot, error) {
	snapshot := Snapshot{Files: make(map[string]fileindex.File)}
	rows, err := s.db.QueryContext(ctx, `
		SELECT volume, revision, COALESCE(f.path,''), COALESCE(kind,''),
			COALESCE(size,0), COALESCE(mtime,0), COALESCE(change_time,0), COALESCE(identity,''),
			COALESCE(probe_status,''), COALESCE(media_json,''), COALESCE(probe_error,'')
		FROM directories d LEFT JOIN files f ON d.path=f.directory WHERE d.path=?`, directory)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var f fileindex.File
		var data string
		if err := rows.Scan(&snapshot.Volume, &snapshot.Revision, &f.RelativePath, &f.Kind,
			&f.Stamp.Size, &f.Stamp.MTime, &f.Stamp.ChangeTime, &f.Stamp.Identity,
			&f.ProbeStatus, &data, &f.ProbeError); err != nil {
			return Snapshot{}, err
		}
		if f.RelativePath == "" {
			continue
		}
		relative := filepath.FromSlash(f.RelativePath)
		if !filepath.IsLocal(relative) || relative == "." || filepath.ToSlash(filepath.Clean(relative)) != f.RelativePath {
			return Snapshot{}, fmt.Errorf("invalid path in file index: %q", f.RelativePath)
		}
		f.Path = filepath.Join(directory, relative)
		f.Directory = directory
		if data != "" {
			if err := json.Unmarshal([]byte(data), &f.Media); err != nil {
				return Snapshot{}, fmt.Errorf("read metadata for %q: %w", f.RelativePath, err)
			}
		}
		snapshot.Files[f.RelativePath] = f
	}
	return snapshot, rows.Err()
}

// SaveDiscovery publishes attributes after a complete walk. Each scan claims
// a revision before writing metadata or removing files.
func (s *Store) SaveDiscovery(ctx context.Context, directory, volume string, old Snapshot, found map[string]fileindex.File) (int64, error) {
	revision := old.Revision + 1
	err := s.write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO directories VALUES (?, ?, ?)
			ON CONFLICT(path) DO UPDATE SET revision=excluded.revision
				WHERE directories.revision=? AND directories.volume=excluded.volume`,
			directory, volume, revision, old.Revision)
		if err := updated(result, err); err != nil {
			return err
		}
		upsert, err := tx.PrepareContext(ctx, `
			INSERT INTO files(directory,path,kind,size,mtime,change_time,identity,probe_status)
			VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(directory,path) DO UPDATE SET kind=excluded.kind, size=excluded.size,
				mtime=excluded.mtime, change_time=excluded.change_time, identity=excluded.identity,
				probe_status=excluded.probe_status, media_json='', probe_error=''`)
		if err != nil {
			return err
		}
		defer upsert.Close()
		for key, f := range found {
			if before, ok := old.Files[key]; ok && before.Stamp == f.Stamp && before.Kind == f.Kind {
				continue
			}
			if _, err := upsert.ExecContext(ctx, directory, key, f.Kind, f.Stamp.Size, f.Stamp.MTime,
				f.Stamp.ChangeTime, f.Stamp.Identity, f.ProbeStatus); err != nil {
				return err
			}
		}
		return nil
	})
	return revision, err
}

// SaveProbe ties each result to both the discovered fingerprint and the scan
// revision so concurrent scans cannot attach stale metadata.
func (s *Store) SaveProbe(ctx context.Context, directory string, revision int64, f fileindex.File) error {
	var data string
	if f.Media != nil {
		encoded, err := json.Marshal(f.Media)
		if err != nil {
			return err
		}
		data = string(encoded)
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE files SET probe_status=?, media_json=?, probe_error=?
		WHERE directory=? AND path=? AND kind='video' AND size=? AND mtime=? AND change_time=? AND identity=?
			AND EXISTS(SELECT 1 FROM directories WHERE path=? AND revision=?)`,
		f.ProbeStatus, data, f.ProbeError, directory, f.RelativePath, f.Stamp.Size, f.Stamp.MTime,
		f.Stamp.ChangeTime, f.Stamp.Identity, directory, revision)
	return updated(result, err)
}

func (s *Store) Prune(ctx context.Context, directory string, revision int64, old Snapshot, found map[string]fileindex.File) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var current int64
		if err := tx.QueryRowContext(ctx, "SELECT revision FROM directories WHERE path=?", directory).Scan(&current); err != nil {
			return err
		}
		if current != revision {
			return ErrScanChanged
		}
		for key := range old.Files {
			if _, seen := found[key]; seen {
				continue
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM files WHERE directory=? AND path=?", directory, key); err != nil {
				return err
			}
		}
		return nil
	})
}

func updated(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrScanChanged
	}
	return err
}
