package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/encoder"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/store"
)

type Index struct {
	db     *store.Store
	probes chan struct{}
}

func Open(ctx context.Context, c config.Settings) (*Index, error) {
	path, err := filesystem.ResolvePath(c.DatabaseFile)
	if err != nil {
		return nil, err
	}
	if filesystem.Contains(c.Source, path) || filesystem.Contains(c.Output, path) {
		return nil, fmt.Errorf("database must be outside the recording and output directories: %s", path)
	}
	if err := filesystem.CheckLocalDatabase(path); err != nil {
		return nil, err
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
	return &Index{db: db, probes: make(chan struct{}, 1)}, nil
}

func (i *Index) Close() error        { return i.db.Close() }
func (i *Index) Store() *store.Store { return i.db }

type Result struct {
	Recordings []recording.Recording
	CacheErr   error
}

type Cached struct {
	Result
	History []store.Task
}

type Options struct {
	Rebuild  bool
	Cached   func(Cached)
	Progress func(count int)
}

// Refresh scans recursively. Use the source root for a full inventory, or an
// affected parent directory for an incremental update of that subtree.
// A failed walk keeps the previous snapshot. Callbacks run on the caller's goroutine.
func (i *Index) Refresh(ctx context.Context, c config.Settings, directory string, options Options) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !filesystem.Contains(c.Source, directory) {
		return Result{}, fmt.Errorf("scan directory is outside the source root: %s", directory)
	}
	roots, prefix := Roots(c), filesystem.RelativeKey(c.Source, directory)
	old, loadErr := i.db.Load(ctx, roots, prefix)
	cacheErr := loadErr
	if options.Cached != nil {
		cached := Cached{Result: Result{CacheErr: cacheErr}}
		if loadErr == nil {
			cutoff := time.Now().Add(-c.MinimumAge)
			for _, f := range old.Files {
				cached.Recordings = append(cached.Recordings, indexedRecording(c, f, cutoff))
			}
			for key, stamp := range old.Unmatched {
				cached.Recordings = append(cached.Recordings, unmatchedRecording(c, key, stamp, nil))
			}
			cached.History, cacheErr = i.db.Latest(ctx, roots, prefix)
			cached.CacheErr = cacheErr
		}
		options.Cached(cached)
	}
	if loadErr != nil {
		old = store.Snapshot{} // An incomplete read is not a write baseline.
	}

	var validate outputProbe
	if c.Tool("ffprobe") != "" {
		validate = func(ctx context.Context, path string) (bool, error) {
			info, err := i.Probe(ctx, c, path)
			if err != nil {
				if ctx.Err() != nil {
					return false, ctx.Err()
				}
				message := err.Error()
				// Structural media errors can be cached. Operational errors abort reconciliation.
				if strings.Contains(message, "Invalid data found when processing input") || strings.Contains(message, "moov atom not found") {
					return false, nil
				}
				return false, fmt.Errorf("probe output %s: %w", path, err)
			}
			return deps.VideoCodec(info.Video().Codec).Encoder() != "", nil
		}
	}
	walk, volume, err := walkRecordings(ctx, c, directory, old, options.Rebuild, validate, options.Progress)
	if err != nil {
		return Result{}, err
	}
	// A first empty scan cannot establish that an empty mountpoint is the intended filesystem.
	if loadErr == nil && (old.Volume != "" || len(walk.records) > 0) {
		err := i.db.Reconcile(ctx, roots, prefix, volume, old, walk.files, options.Rebuild)
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		if errors.Is(err, store.ErrScanChanged) || errors.Is(err, store.ErrVolumeChanged) {
			return Result{}, err
		}
		if err != nil {
			cacheErr = err
		}
	}
	return Result{Recordings: walk.records, CacheErr: cacheErr}, nil
}

func (i *Index) Published(ctx context.Context, c config.Settings, path string, input, xml, output filesystem.Stamp) error {
	return i.db.Published(ctx, Roots(c), filesystem.RelativeKey(c.Source, path), input, xml, output, indexOutputValid|indexOutputPresent)
}

func (i *Index) Probe(ctx context.Context, c config.Settings, path string) (encoder.Media, error) {
	select {
	case i.probes <- struct{}{}:
		defer func() { <-i.probes }()
	case <-ctx.Done():
		return encoder.Media{}, ctx.Err()
	}
	return encoder.Probe(ctx, c.Tool("ffprobe"), path)
}

func (i *Index) SourceMedia(ctx context.Context, c config.Settings, source recording.File, online bool) (encoder.Media, error) {
	var info encoder.Media
	roots, path := Roots(c), filesystem.RelativeKey(c.Source, source.Path)
	data, err := i.db.Metadata(ctx, roots, path, source.Stamp)
	if err == nil && len(data) != 0 && json.Unmarshal(data, &info) == nil {
		return info, nil
	}
	if !online || c.Tool("ffprobe") == "" {
		return encoder.Media{}, nil
	}
	if err := filesystem.CheckPath(source.Path); err != nil {
		return info, err
	}
	before, err := filesystem.Regular(source.Path)
	if err != nil {
		return info, err
	}
	if filesystem.Fingerprint(before) != source.Stamp || (source.Info != nil && !os.SameFile(before, source.Info)) {
		return info, fmt.Errorf("recording changed: %s", source.Path)
	}
	info, err = i.Probe(ctx, c, source.Path)
	if err == nil {
		err = filesystem.Unchanged(source.Path, before)
	}
	if err == nil {
		data, _ := json.Marshal(info)
		_ = i.db.SaveMetadata(ctx, roots, path, source.Stamp, data)
	}
	return info, err
}
