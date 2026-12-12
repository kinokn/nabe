package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrFileChanged = errors.New("file changed while reading its attributes")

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

func ReadStamp(path string) (Stamp, error) {
	if err := CheckPath(path); err != nil {
		return Stamp{}, err
	}
	info, err := Regular(path)
	if err != nil {
		return Stamp{}, err
	}
	return Fingerprint(path, info)
}

// ReplaceFile publishes a complete configuration in a single rename. The
// caller owns overwrite authorization (content check or exclusive batch lock).
func ReplaceFile(path string, data []byte, mode fs.FileMode) error {
	if err := CheckPath(path); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".nabe-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Chmod(mode.Perm()), file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func LockBatch(dir string) (*os.File, error) {
	if err := CheckPath(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return lockFile(filepath.Join(dir, "batch.lock"))
}
