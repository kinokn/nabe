package filesystem

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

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

func Fingerprint(_ string, info fs.FileInfo) (Stamp, error) {
	stat := info.Sys().(*syscall.Stat_t)
	return Stamp{
		Size: info.Size(), MTime: info.ModTime().UnixNano(),
		ChangeTime: stat.Ctim.Sec*1e9 + stat.Ctim.Nsec,
		Identity:   fmt.Sprintf("%x:%x", stat.Dev, stat.Ino),
	}, nil
}

type mount struct {
	path, key, id, device, root string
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
			path:   path,
			key:    fields[3] + " " + fields[4] + " " + fs[0] + " " + fs[1],
			id:     fields[0] + " " + fields[2],
			device: fields[2],
			root:   unescape.Replace(fields[3]),
		})
	}
	return result
}

// A bind mount of a subtree can hide its physical ancestors from os.Stat.
// Mountinfo places both paths in the same filesystem for comparison.
func mountedDirectoryLocations(paths []string) []directoryLocation {
	entries, _ := mounts()
	locations := make([]directoryLocation, len(paths))
	for i, path := range paths {
		if m, err := enclosingMount(path, entries); err == nil {
			relative, err := filepath.Rel(m.path, path)
			if err == nil {
				locations[i] = directoryLocation{device: m.device, path: filepath.Join(m.root, relative)}
			}
		}
	}
	return locations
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
