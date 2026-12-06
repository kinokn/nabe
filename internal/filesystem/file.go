package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

type Stamp struct{ Size, MTime int64 }

// Stable is persisted across runs. Session detects replacement mounts during a scan.
type Mounts struct {
	Stable, Session string
}

var ErrNonRegular = errors.New("expected a regular file")

func Regular(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: %s", ErrNonRegular, path)
	}
	return info, err
}

func OptionalFile(path string) (fs.FileInfo, error) {
	info, err := Regular(path)
	if os.IsNotExist(err) {
		return nil, nil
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

func Fingerprint(info fs.FileInfo) Stamp {
	if info == nil {
		return Stamp{}
	}
	return Stamp{Size: info.Size(), MTime: info.ModTime().UnixNano()}
}

func SameVersion(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && Fingerprint(a) == Fingerprint(b)
}

func Unchanged(path string, before fs.FileInfo) error {
	if err := CheckPath(path); err != nil {
		return err
	}
	after, err := OptionalFile(path)
	if err != nil {
		return err
	}
	if SameVersion(before, after) {
		return nil
	}
	return fmt.Errorf("file changed while the operation was in progress: %s", path)
}

func Names(path string) (map[string]string, error) {
	if err := CheckPath(path); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(entries))
	for _, entry := range entries {
		key := strings.ToLower(entry.Name())
		if _, duplicate := names[key]; duplicate {
			names[key] = ""
		} else {
			names[key] = entry.Name()
		}
	}
	return names, nil
}

func OptionalDirectory(path string) (fs.FileInfo, error) {
	if err := CheckPath(path); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("not a directory: %s", path)
	}
	return info, err
}

func SameDirectory(path string, before fs.FileInfo) error {
	after, err := OptionalDirectory(path)
	if err != nil {
		return err
	}
	if (before == nil) != (after == nil) || (before != nil && !os.SameFile(before, after)) {
		return fmt.Errorf("directory changed during scan: %s", path)
	}
	return nil
}
