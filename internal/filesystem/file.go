package filesystem

import (
	"fmt"
	"io/fs"
	"os"
)

// Stamp identifies a file version across scans, including replacements that
// preserve the previous size and modification time.
type Stamp struct {
	Size, MTime, ChangeTime int64
	Identity                string
}

// Stable identifies the mounted filesystems across runs. Session also detects
// remounts during a scan.
type Mounts struct {
	Stable, Session string
}

func Regular(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular file: %s", path)
	}
	return info, err
}

func CheckPath(path string) error {
	resolved, err := ResolvePath(path)
	if err != nil {
		return err
	}
	if resolved != path {
		return fmt.Errorf("symlink path refused: %s", path)
	}
	return nil
}

func SameVersion(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func Unchanged(path string, before fs.FileInfo) error {
	if err := CheckPath(path); err != nil {
		return err
	}
	after, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !SameVersion(before, after) {
		return fmt.Errorf("file changed while the operation was in progress: %s", path)
	}
	return nil
}
