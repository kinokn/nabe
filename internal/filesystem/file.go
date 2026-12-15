package filesystem

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrFileChanged = errors.New("file changed while reading its attributes")

// Stamp identifies a file version across scans, including replacements that
// preserve the previous size and modification time.
type Stamp struct {
	Size, MTime, ChangeTime, Created int64
	Identity                         string
}

// LinkID survives ordinary writes. Where available, birth time distinguishes
// a new file that reused the old file number. Hard-link checks still use Identity.
func (s Stamp) LinkID() string {
	if s.Identity == "" || s.Created == 0 {
		return s.Identity
	}
	return fmt.Sprintf("%s@%x", s.Identity, s.Created)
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

// ReadTail snapshots up to limit bytes of a growing file. Verify its identity
// before opening and again on the handle before reading any data.
func ReadTail(path, id string, limit int64) (string, bool, error) {
	if err := CheckPath(path); err != nil {
		return "", false, err
	}
	info, err := Regular(path)
	if err != nil {
		return "", false, err
	}
	stamp, err := Fingerprint(path, info)
	if err != nil {
		return "", false, err
	}
	if stamp.LinkID() != id {
		return "", false, ErrFileChanged
	}
	file, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	current, err := file.Stat()
	if err != nil {
		return "", false, err
	}
	if !os.SameFile(current, info) {
		return "", false, ErrFileChanged
	}
	start := max(0, current.Size()-limit)
	data, err := io.ReadAll(io.NewSectionReader(file, start, current.Size()-start))
	return string(data), start > 0, err
}

// ReplaceFile publishes a complete configuration in a single rename. The
// caller supplies the version it read, or nil for a batch-locked tool file.
func ReplaceFile(path string, data []byte, mode fs.FileMode, expected *Stamp) error {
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
	if expected != nil {
		current, err := ReadStamp(path)
		if err != nil {
			return err
		}
		if current != *expected {
			return fmt.Errorf("reload or restart: configuration changed while saving: %s", path)
		}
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
