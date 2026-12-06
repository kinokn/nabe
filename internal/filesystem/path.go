package filesystem

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func Contains(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Resolve existing components and retain a missing tail for an output that has yet to be created.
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
	parent, err := ResolvePath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}
