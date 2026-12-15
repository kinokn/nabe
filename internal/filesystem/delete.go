package filesystem

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

var (
	ErrDirectoryChanged = errors.New("working directory or parent changed")
	ErrMountChanged     = errors.New("working directory filesystem changed")
)

// DirectorySnapshot holds the live scan's observations, never cached metadata.
// Folders includes the root and is read-only after discovery.
type DirectorySnapshot struct {
	Root    string
	Folders map[string]fs.FileInfo
	Mounts  Mounts
}

// DeleteFile distinguishes a failed unlink from a file skipped during verification.
// The caller holds the batch lock. Other programs can still replace a directory
// entry between the final fingerprint check and the unlink.
func (s DirectorySnapshot) DeleteFile(path string, expected Stamp) (attempted bool, err error) {
	if err := ValidateAbsolutePath(path); err != nil {
		return false, err
	}
	if err := ValidateAbsolutePath(s.Root); err != nil {
		return false, err
	}
	relative, err := filepath.Rel(s.Root, path)
	if err != nil || !filepath.IsLocal(relative) || relative == "." || filepath.Join(s.Root, relative) != path {
		return false, ErrDirectoryChanged
	}
	mounts, err := InspectMounts(s.Root)
	if err != nil {
		return false, err
	}
	if mounts != s.Mounts {
		return false, ErrMountChanged
	}
	if err := CheckPath(path); err != nil {
		return false, err
	}
	parent := filepath.Dir(path)
	for dir := parent; ; dir = filepath.Dir(dir) {
		current, err := os.Lstat(dir)
		if err != nil {
			return false, err
		}
		if !current.IsDir() || !os.SameFile(s.Folders[dir], current) {
			return false, ErrDirectoryChanged
		}
		if dir == s.Root {
			break
		}
	}
	return deleteRegular(path, s.Folders[parent], expected)
}
