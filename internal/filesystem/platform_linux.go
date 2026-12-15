package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func lockFile(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("could not acquire batch lock: %w", err)
	}
	return file, nil
}

func Fingerprint(path string, info fs.FileInfo) (Stamp, error) {
	stat := info.Sys().(*syscall.Stat_t)
	var created int64
	if info.Mode().IsRegular() {
		var x unix.Statx_t
		err := unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_INO|unix.STATX_BTIME, &x)
		switch err {
		case nil:
			if x.Ino != stat.Ino || unix.Mkdev(x.Dev_major, x.Dev_minor) != stat.Dev {
				return Stamp{}, ErrFileChanged
			}
			if x.Mask&unix.STATX_BTIME != 0 {
				created = x.Btime.Sec*1e9 + int64(x.Btime.Nsec)
			}
		case unix.ENOSYS, unix.EOPNOTSUPP:
			// Older kernels and some network filesystems lack statx.
		default:
			return Stamp{}, err
		}
	}
	return Stamp{
		Created: created,
		Size:    info.Size(), MTime: info.ModTime().UnixNano(),
		ChangeTime: stat.Ctim.Sec*1e9 + stat.Ctim.Nsec,
		Identity:   fmt.Sprintf("%x:%x", stat.Dev, stat.Ino),
	}, nil
}

type mount struct {
	path, key, id, device, root string
	drvFS                       bool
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
	for line := range strings.SplitSeq(data, "\n") {
		left, right, ok := strings.Cut(line, " - ")
		fields, fs := strings.Fields(left), strings.Fields(right)
		if !ok || len(fields) < 5 || len(fs) < 3 {
			continue
		}
		path := unescape.Replace(fields[4])
		// Device IDs can change on a normal unmount/remount.
		result = append(result, mount{
			path:   path,
			key:    fields[3] + " " + fields[4] + " " + fs[0] + " " + fs[1],
			id:     fields[0] + " " + fields[2],
			device: fields[2],
			drvFS:  fs[0] == "drvfs" || fs[0] == "9p" && strings.Contains(","+fs[2]+",", ",aname=drvfs;"),
			root:   unescape.Replace(fields[3]),
		})
	}
	return result
}

// A bind mount of a subtree can hide its physical ancestors from os.Stat.
// Mountinfo places both paths in the same filesystem for comparison.
func mountedDirectoryLocations(paths []string) ([]directoryLocation, error) {
	entries, err := mounts()
	if err != nil {
		return nil, err
	}
	locations := make([]directoryLocation, len(paths))
	for i, path := range paths {
		m, err := enclosingMount(path, entries)
		if err != nil {
			return nil, err
		}
		relative, err := filepath.Rel(m.path, path)
		if err != nil {
			return nil, err
		}
		locations[i] = directoryLocation{device: m.device, path: filepath.Join(m.root, relative)}
	}
	return locations, nil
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

func InspectMounts(path string) (Mounts, error) {
	entries, err := mounts()
	if err != nil {
		return Mounts{}, err
	}
	nearest, err := enclosingMount(path, entries)
	if err != nil {
		return Mounts{}, err
	}
	keys, sessions := []string{nearest.key}, []string{nearest.id + " " + nearest.key}
	for _, m := range entries {
		if m.path != path && Contains(path, m.path) {
			keys = append(keys, m.key)
			sessions = append(sessions, m.id+" "+m.key)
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

func publishNew(from, to string, verified Stamp, expected Mounts) error {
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
	return moveOnDrvFS(from, to, verified, expected)
}

// Anchor the final check and unlink to the scanned parent. Unlike os.Remove,
// unlinkat without AT_REMOVEDIR can never remove a directory.
func deleteRegular(path string, parent fs.FileInfo, expected Stamp) (bool, error) {
	fd, err := unix.Open(filepath.Dir(path), unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, err
	}
	dir := os.NewFile(uintptr(fd), filepath.Dir(path))
	defer dir.Close()
	current, err := dir.Stat()
	if err != nil {
		return false, err
	}
	if !os.SameFile(parent, current) {
		return false, ErrDirectoryChanged
	}
	name := filepath.Base(path)
	pinned := fmt.Sprintf("/proc/self/fd/%d/%s", fd, name)
	info, err := Regular(pinned)
	if err != nil {
		return false, err
	}
	stamp, err := Fingerprint(pinned, info)
	if err != nil {
		return false, err
	}
	if stamp != expected {
		return false, ErrFileChanged
	}
	return true, unix.Unlinkat(fd, name, 0)
}
