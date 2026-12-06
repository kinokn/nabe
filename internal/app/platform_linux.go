package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

	"nabe/internal/config"
)

func lockBatch(c config.Settings) (*os.File, error) {
	dir := c.Layout().Temp()
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	fd, err := unix.Open(filepath.Join(dir, "batch.lock"), unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "batch.lock")
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("could not acquire batch lock: %w", err)
	}
	return file, nil
}

func renameNew(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EOPNOTSUPP) {
		return err
	}
	// DrvFS can reject both RENAME_NOREPLACE and hard links. The batch lock
	// serializes Nabe jobs. Other writers can still race this check and rename.
	if _, err := os.Lstat(to); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}

func stageFont(source, dest string) error { return os.Symlink(source, dest) }

type mount struct{ path, kind, key, id string }

func mounts() ([]mount, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var result []mount
	for _, line := range strings.Split(string(data), "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 5 || len(fs) < 2 {
			continue
		}
		path := unescape.Replace(fields[4])
		// Device IDs can change on a normal unmount/remount.
		result = append(result, mount{path, fs[0], fields[3] + " " + fields[4] + " " + fs[0] + " " + fs[1], fields[0] + " " + fields[2]})
	}
	return result, nil
}

func fileMount(path string) (string, error) {
	entries, err := mounts()
	if err != nil {
		return "", err
	}
	m, err := enclosingMount(path, entries)
	return m.id + " " + m.key, err
}

func enclosingMount(path string, entries []mount) (mount, error) {
	var nearest mount
	for _, m := range entries {
		if len(m.path) >= len(nearest.path) && config.Contains(m.path, path) {
			nearest = m
		}
	}
	if nearest.path == "" {
		return nearest, fmt.Errorf("could not resolve filesystem for %s", path)
	}
	return nearest, nil
}

func filesystems(paths ...string) (string, error) {
	entries, err := mounts()
	if err != nil {
		return "", err
	}
	var keys []string
	for _, path := range paths {
		nearest, err := enclosingMount(path, entries)
		if err != nil {
			return "", err
		}
		keys = append(keys, nearest.key)
		for _, m := range entries {
			if m.path != path && config.Contains(path, m.path) {
				keys = append(keys, m.key)
			}
		}
	}
	sort.Strings(keys)
	return strings.Join(keys, "\n"), nil
}

func localDatabase(path string) error {
	entries, err := mounts()
	if err != nil {
		return err
	}
	m, err := enclosingMount(path, entries)
	if err != nil {
		return err
	}
	switch m.kind {
	case "cifs", "smb3", "smbfs", "nfs", "nfs4", "9p", "ceph", "afs", "fuse.sshfs", "fuse.rclone":
		return fmt.Errorf("SQLite requires a local database path: %s", path)
	}
	return nil
}

func directoryAccess(path string, readOnly bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory: %s", path)
	}
	mode := uint32(unix.R_OK | unix.X_OK)
	if !readOnly {
		mode |= unix.W_OK
	}
	return unix.Access(path, mode)
}
