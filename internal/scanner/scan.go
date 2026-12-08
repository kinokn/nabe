package scanner

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
)

func CheckDirectory(directory string) error {
	if !filepath.IsAbs(directory) {
		return fmt.Errorf("choose an absolute working directory")
	}
	if err := filesystem.CheckPath(directory); err != nil {
		return err
	}
	return filesystem.DirectoryAccess(directory, true)
}

type directoryState struct {
	info    fs.FileInfo
	entries int
}

type walk struct {
	root   string
	start  fs.FileInfo
	mounts filesystem.Mounts
	dirs   map[string]*directoryState
}

func (w *walk) discover(ctx context.Context, folder func(string), observe func(fileindex.File)) error {
	w.dirs = make(map[string]*directoryState)
	return filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == w.root && !entry.IsDir() {
			return fmt.Errorf("working directory changed during scan: %s", path)
		}
		if entry.IsDir() {
			if err := filesystem.CheckPath(path); err != nil {
				return err
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if !info.IsDir() || path == w.root && !filesystem.SameVersion(info, w.start) {
				return fmt.Errorf("directory changed during scan: %s", path)
			}
			w.dirs[path] = &directoryState{info: info}
			if path != w.root {
				w.dirs[filepath.Dir(path)].entries++
				if folder != nil {
					folder(path)
				}
			}
			return nil
		}
		kind := fileindex.KindOf(path)
		if kind == "" || !entry.Type().IsRegular() {
			return nil
		}
		stamp, err := fileStamp(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(w.root, path)
		if err != nil {
			return err
		}
		f := fileindex.File{
			Path: path, Directory: w.root, RelativePath: filepath.ToSlash(relative),
			Kind: kind, Stamp: stamp, Confirmed: true,
		}
		if kind == fileindex.Video {
			f.ProbeStatus = fileindex.Pending
		}
		w.dirs[filepath.Dir(path)].entries++
		observe(f)
		return nil
	})
}

func (w *walk) verify(ctx context.Context, found map[string]fileindex.File) error {
	for path, dir := range w.dirs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := filesystem.CheckPath(path); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || !os.SameFile(dir.info, info) {
			return fmt.Errorf("directory changed during scan: %s", path)
		}
		if err := filesystem.DirectoryAccess(path, true); err != nil {
			return err
		}
		if !filesystem.SameVersion(dir.info, info) {
			if err := w.verifyEntries(path, dir.entries, found); err != nil {
				return err
			}
		}
	}
	current, err := filesystem.InspectMounts(w.root)
	if err != nil {
		return err
	}
	if current != w.mounts {
		return ErrVolumeChanged
	}
	return ctx.Err()
}

// Unrelated files can change a directory's timestamp, including when SQLite
// creates its journal inside the working directory. Check the entries we index.
func (w *walk) verifyEntries(path string, count int, found map[string]fileindex.File) error {
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	var matched int
	for _, entry := range entries {
		child := filepath.Join(path, entry.Name())
		switch {
		case entry.IsDir():
			if w.dirs[child] != nil {
				matched++
				continue
			}
		case entry.Type().IsRegular() && fileindex.KindOf(child) != "":
			relative, err := filepath.Rel(w.root, child)
			if err != nil {
				return err
			}
			if _, ok := found[filepath.ToSlash(relative)]; ok {
				matched++
				continue
			}
		default:
			continue
		}
		return fmt.Errorf("directory entries changed during scan: %s", path)
	}
	if matched != count {
		return fmt.Errorf("directory entries changed during scan: %s", path)
	}
	return nil
}

func fileStamp(path string) (filesystem.Stamp, error) {
	if err := filesystem.CheckPath(path); err != nil {
		return filesystem.Stamp{}, err
	}
	info, err := filesystem.Regular(path)
	if err != nil {
		return filesystem.Stamp{}, err
	}
	return filesystem.Fingerprint(path, info)
}
