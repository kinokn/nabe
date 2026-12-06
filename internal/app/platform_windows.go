package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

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
	path := filepath.Join(dir, "batch.lock")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), path)
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, fmt.Errorf("invalid batch lock: %s", path)
	}
	if err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}); err != nil {
		file.Close()
		return nil, fmt.Errorf("could not acquire batch lock: %w", err)
	}
	return file, nil
}

func renameNew(from, to string) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dest, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFile(source, dest)
}

func stageFont(source, dest string) error {
	data, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0600)
}

func volumeRoot(path string) (string, error) {
	for {
		_, err := os.Stat(path)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(path) == path {
			return "", err
		}
		path = filepath.Dir(path)
	}
	if volume := filepath.VolumeName(path); strings.HasPrefix(volume, `\\`) {
		return volume + `\`, nil
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 32768)
	if err := windows.GetVolumePathName(name, &buf[0], uint32(len(buf))); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf), nil
}

func filesystems(paths ...string) (string, error) {
	var keys []string
	for _, path := range paths {
		volume, err := volumeRoot(path)
		if err != nil {
			return "", err
		}
		name, err := windows.UTF16PtrFromString(volume)
		if err != nil {
			return "", err
		}
		var serial uint32
		if err := windows.GetVolumeInformation(name, nil, 0, &serial, nil, nil, nil, 0); err != nil {
			return "", err
		}
		keys = append(keys, fmt.Sprintf("%s:%d:%d", strings.ToLower(volume), windows.GetDriveType(name), serial))
	}
	return strings.Join(keys, "\n"), nil
}

func fileMount(path string) (string, error) { return filesystems(path) }

func localDatabase(path string) error {
	volume, err := volumeRoot(path)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(volume)
	if err != nil {
		return err
	}
	if strings.HasPrefix(volume, `\\`) || windows.GetDriveType(name) == windows.DRIVE_REMOTE {
		return fmt.Errorf("SQLite requires a local database path: %s", path)
	}
	return nil
}

func directoryAccess(path string, _ bool) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("not a directory: %s", path)
	}
	return nil
}
