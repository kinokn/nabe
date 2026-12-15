package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"nabe/internal/filesystem"
	"nabe/internal/media"
)

var ErrVolumeChanged = errors.New("working directory filesystem changed")

// An update replaces the directory listing, or just one probed file when
// Key is set. The recipient owns the maps. Media metadata is read-only.
type Update struct {
	Cached  bool
	Files   map[string]media.File
	Folders []string
	Key     string
	Probed  media.File
}

func (i *Index) Refresh(ctx context.Context, directory, tool string, published map[string]media.File, publish func(Update)) error {
	old, err := i.load(ctx, directory)
	if err != nil {
		return err
	}
	if publish != nil {
		publish(Update{Cached: true, Files: maps.Clone(old.Files)})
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

	found, folders, err := discover(ctx, directory, old.Files, published)
	if err != nil {
		return err
	}
	if publish != nil {
		publish(Update{Files: maps.Clone(found), Folders: slices.Sorted(maps.Keys(folders))})
	}

	if tool != "" {
		for key, file := range found {
			if err := ctx.Err(); err != nil {
				return err
			}
			if media.KindOf(key) != media.Video || file.Media != nil {
				continue
			}
			file = i.probeFile(ctx, tool, file)
			found[key] = file
			if publish != nil && ctx.Err() == nil {
				publish(Update{Key: key, Probed: file})
			}
		}
	}

	// A replaced or inaccessible subtree invalidates the listing. Ordinary
	// file changes (including SQLite journals) can wait for the next refresh.
	folders[directory] = root
	for path, before := range folders {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := filesystem.CheckDirectory(path); err != nil {
			return err
		}
		current, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !current.IsDir() || !os.SameFile(before, current) {
			return fmt.Errorf("directory changed during scan: %s", path)
		}
	}
	latest, err := filesystem.InspectMounts(directory)
	if err != nil {
		return err
	}
	if latest != mounts {
		return ErrVolumeChanged
	}
	// JSON would normalize invalid UTF-8 keys, possibly merging different files.
	maps.DeleteFunc(found, func(key string, _ media.File) bool { return !utf8.ValidString(key) })
	// An empty first scan cannot establish that this is the intended volume.
	if len(found) == 0 && old.Volume == "" {
		return nil
	}
	return i.save(ctx, directory, snapshot{Volume: mounts.Stable, Files: found})
}

func discover(ctx context.Context, directory string, cachedFiles, published map[string]media.File) (map[string]media.File, map[string]fs.FileInfo, error) {
	found := make(map[string]media.File, len(cachedFiles))
	folders := make(map[string]fs.FileInfo)
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if path == directory {
			if !entry.IsDir() {
				return fmt.Errorf("working directory changed during scan: %s", directory)
			}
			return nil
		}
		if entry.IsDir() {
			// WalkDir may have listed the directory before it became a link.
			if err := filesystem.CheckPath(path); err != nil {
				return err
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("directory changed during scan: %s", path)
			}
			folders[path] = info
			return nil
		}
		if !entry.Type().IsRegular() || media.KindOf(path) == "" {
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
		file := media.File{
			Path: path, Directory: directory, Stamp: stamp, Confirmed: true,
		}
		if output, ok := published[path]; ok && output.Stamp == stamp {
			file.Media = output.Media
		} else if cached, ok := cachedFiles[key]; ok && cached.Stamp == stamp {
			file.Media, file.ProbeError = cached.Media, cached.ProbeError
		}
		found[key] = file
		return nil
	})
	return found, folders, err
}

func (i *Index) probeFile(ctx context.Context, tool string, file media.File) media.File {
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
