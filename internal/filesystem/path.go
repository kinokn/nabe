package filesystem

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func CheckDirectory(directory string) error {
	if !filepath.IsAbs(directory) {
		return fmt.Errorf("choose an absolute working directory")
	}
	if err := CheckPath(directory); err != nil {
		return err
	}
	return DirectoryAccess(directory, true)
}

func Contains(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// CheckDistinctDirectories rejects overlapping roots using the paths and the
// directory identities that can be read. Offline roots still participate in
// path comparisons and remain registered.
func CheckDistinctDirectories(paths []string) error {
	if len(paths) < 2 {
		return nil
	}
	ancestors := make([][]os.FileInfo, len(paths))
	resolved := make([]string, len(paths))
	for i, path := range paths {
		canonical, err := ResolvePath(path)
		if err != nil {
			canonical = path
		}
		resolved[i] = canonical
		for ancestor := canonical; ; ancestor = filepath.Dir(ancestor) {
			info, err := os.Stat(ancestor)
			if err != nil || !info.IsDir() {
				break
			}
			ancestors[i] = append(ancestors[i], info)
			if filepath.Dir(ancestor) == ancestor {
				break
			}
		}
	}
	locations, err := mountedDirectoryLocations(resolved)
	if err != nil {
		return fmt.Errorf("check directory mounts: %w", err)
	}
	for i, path := range paths {
		for j, previous := range paths[:i] {
			if Contains(path, previous) || Contains(previous, path) ||
				Contains(resolved[i], resolved[j]) || Contains(resolved[j], resolved[i]) ||
				sameAncestor(ancestors[i], ancestors[j]) || sameAncestor(ancestors[j], ancestors[i]) ||
				locations[i].overlaps(locations[j]) {
				return fmt.Errorf("overlapping working directories: %q and %q", previous, path)
			}
		}
	}
	return nil
}

func sameAncestor(a, b []os.FileInfo) bool {
	if len(a) == 0 {
		return false
	}
	for _, parent := range b {
		if os.SameFile(a[0], parent) {
			return true
		}
	}
	return false
}

type directoryLocation struct{ device, path string }

func (a directoryLocation) overlaps(b directoryLocation) bool {
	return a.device != "" && a.device == b.device &&
		(Contains(a.path, b.path) || Contains(b.path, a.path))
}

// Resolve existing components and retain any missing trailing components.
func ResolvePath(path string) (string, error) {
	path = filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil || !os.IsNotExist(err) {
		return resolved, err
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		if err == nil {
			err = fmt.Errorf("dangling symlink: %s", path)
		}
		return "", err
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", err
	}
	parent, err = ResolvePath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}
