package filesystem

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

func LockBatch(dir string) (*os.File, error) {
	if err := CheckPath(dir); err != nil {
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

func PublishNew(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EOPNOTSUPP) {
		return err
	}
	// A hard link also creates the destination atomically without replacing it.
	// The caller still owns and removes the staged name.
	err = os.Link(from, to)
	if !errors.Is(err, unix.EPERM) && !errors.Is(err, unix.EOPNOTSUPP) && !errors.Is(err, unix.ENOSYS) {
		return err
	}
	// DrvFS can reject both no-replace rename and hard links. Ask Windows
	// to move the file with its native no-overwrite semantics on that mount.
	entries, mountErr := mounts()
	if mountErr != nil {
		return errors.Join(err, mountErr)
	}
	m, mountErr := enclosingMount(filepath.Dir(to), entries)
	if mountErr != nil || !m.drvFS {
		return err
	}
	return moveOnDrvFS(from, to, m.id+" "+m.key)
}

type mount struct {
	path, key, id string
	drvFS         bool
}

func mounts() ([]mount, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	return parseMounts(string(data)), nil
}

func parseMounts(data string) []mount {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var result []mount
	for _, line := range strings.Split(data, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 5 || len(fs) < 3 {
			continue
		}
		path := unescape.Replace(fields[4])
		// Device IDs can change on a normal unmount/remount.
		result = append(result, mount{
			path:  path,
			key:   fields[3] + " " + fields[4] + " " + fs[0] + " " + fs[1],
			id:    fields[0] + " " + fields[2],
			drvFS: fs[0] == "drvfs" || fs[0] == "9p" && strings.Contains(","+fs[2]+",", ",aname=drvfs;"),
		})
	}
	return result
}

func FileMount(path string) (string, error) {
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
		if len(m.path) >= len(nearest.path) && Contains(m.path, path) {
			nearest = m
		}
	}
	if nearest.path == "" {
		return nearest, fmt.Errorf("could not resolve filesystem for %s", path)
	}
	return nearest, nil
}

func InspectMounts(paths ...string) (Mounts, error) {
	entries, err := mounts()
	if err != nil {
		return Mounts{}, err
	}
	var keys, sessions []string
	add := func(m mount) {
		keys = append(keys, m.key)
		sessions = append(sessions, m.id+" "+m.key)
	}
	for _, path := range paths {
		nearest, err := enclosingMount(path, entries)
		if err != nil {
			return Mounts{}, err
		}
		add(nearest)
		for _, m := range entries {
			if m.path != path && Contains(path, m.path) {
				add(m)
			}
		}
	}
	sort.Strings(keys)
	sort.Strings(sessions)
	return Mounts{Stable: strings.Join(keys, "\n"), Session: strings.Join(sessions, "\n")}, nil
}

func DirectoryAccess(path string, readOnly bool) error {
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
