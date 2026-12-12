package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"unicode/utf8"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/store"
)

const probeConcurrency = 2

var ErrVolumeChanged = errors.New("working directory filesystem changed")

type Index struct {
	db    *store.Store
	slots chan struct{}
}

func NewIndex(db *store.Store) *Index {
	return &Index{db: db, slots: make(chan struct{}, probeConcurrency)}
}

// Updates run serially. Callback maps belong to the recipient and media
// metadata is shared read-only. Only a completed scan replaces the cache.
type Updates struct {
	Cached     func(map[string]fileindex.File)
	Discovered func(map[string]fileindex.File, []string)
	Probed     func(fileindex.File)
}

func (i *Index) Refresh(ctx context.Context, directory, tool string, updates Updates) error {
	old, err := i.db.Load(ctx, directory)
	if err != nil {
		return err
	}
	if updates.Cached != nil {
		updates.Cached(maps.Clone(old.Files))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := filesystem.CheckDirectory(directory); err != nil {
		return err
	}
	root, err := os.Lstat(directory)
	if err != nil {
		return err
	}
	if !root.IsDir() {
		return fmt.Errorf("not a directory: %s", directory)
	}
	mounts, err := filesystem.InspectMounts(directory)
	if err != nil {
		return err
	}
	if old.Volume != "" && old.Volume != mounts.Stable {
		return ErrVolumeChanged
	}

	found, folders, err := discover(ctx, directory, old.Files)
	if err != nil {
		return err
	}
	if updates.Discovered != nil {
		updates.Discovered(maps.Clone(found), folders)
	}

	if tool != "" {
		i.probeVideos(ctx, tool, found, updates.Probed)
	}

	// A failed walk, cancellation, or a changed root/mount must not replace the
	// last usable snapshot. Changes to ordinary entries can wait for a refresh.
	if err := ctx.Err(); err != nil {
		return err
	}
	current, err := os.Lstat(directory)
	if err != nil {
		return err
	}
	if !current.IsDir() || !os.SameFile(root, current) {
		return fmt.Errorf("working directory changed during scan: %s", directory)
	}
	latest, err := filesystem.InspectMounts(directory)
	if err != nil {
		return err
	}
	if latest != mounts {
		return ErrVolumeChanged
	}
	// JSON normalizes invalid UTF-8 keys. Keep those observations in the
	// live view only, so they cannot be cached under another file's name.
	maps.DeleteFunc(found, func(path string, _ fileindex.File) bool {
		return !utf8.ValidString(path)
	})
	// An empty first scan cannot establish that this is the intended volume.
	if len(found) == 0 && old.Volume == "" {
		return nil
	}
	return i.db.Save(ctx, directory, store.Snapshot{Volume: mounts.Stable, Files: found})
}

func discover(ctx context.Context, directory string, cachedFiles map[string]fileindex.File) (map[string]fileindex.File, []string, error) {
	found := make(map[string]fileindex.File, len(cachedFiles))
	var folders []string
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if path != directory && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if path == directory {
			if !entry.IsDir() {
				return fmt.Errorf("working directory changed during scan: %s", directory)
			}
			return nil
		}
		if entry.IsDir() {
			folders = append(folders, path)
			return nil
		}
		kind := fileindex.KindOf(path)
		if kind == "" || !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		stamp, err := filesystem.Fingerprint(path, info)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, filesystem.ErrFileChanged) {
			return nil
		}
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(relative)
		file := fileindex.File{
			Path: path, Directory: directory, RelativePath: key, Kind: kind, Stamp: stamp, Confirmed: true,
		}
		if cached, ok := cachedFiles[key]; ok && cached.Stamp == stamp {
			file.Media, file.ProbeError = cached.Media, cached.ProbeError
		}
		found[key] = file
		return nil
	})
	return found, folders, err
}

func (i *Index) probeVideos(ctx context.Context, tool string, files map[string]fileindex.File, notify func(fileindex.File)) {
	executable, err := exec.LookPath(tool)
	if err != nil {
		return // A missing tool leaves videos pending.
	}
	for key, file := range files {
		if ctx.Err() != nil {
			return
		}
		if file.Kind != fileindex.Video || file.Media != nil {
			continue
		}
		file = i.probeFile(ctx, executable, file)
		files[key] = file
		if notify != nil && ctx.Err() == nil {
			notify(file)
		}
	}
}

func (i *Index) probeFile(ctx context.Context, tool string, file fileindex.File) fileindex.File {
	select {
	case i.slots <- struct{}{}:
		defer func() { <-i.slots }()
	case <-ctx.Done():
		return file
	}
	file.ProbeError = ""
	before, err := filesystem.ReadStamp(file.Path)
	if err != nil || before != file.Stamp {
		file.Confirmed = false
		return file
	}
	info, probeErr := media.Probe(ctx, tool, file.Path)
	if ctx.Err() != nil {
		return file
	}
	after, err := filesystem.ReadStamp(file.Path)
	switch {
	case err != nil || after != before:
		file.Confirmed = false
	case probeErr != nil:
		file.ProbeError = probeErr.Error()
	default:
		file.Media = &info
	}
	return file
}
