package filesystem

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func lockFile(path string) (*os.File, error) {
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

func Fingerprint(path string, entry fs.FileInfo) (Stamp, error) {
	handle, err := openPath(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return Stamp{}, err
	}
	defer windows.CloseHandle(handle)
	return handleFingerprint(handle, path, entry)
}

func handleFingerprint(handle windows.Handle, path string, entry fs.FileInfo) (Stamp, error) {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return Stamp{}, err
	}
	size := int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow)
	mtime := info.LastWriteTime.Nanoseconds()
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 ||
		size != entry.Size() || mtime != entry.ModTime().UnixNano() {
		return Stamp{}, fmt.Errorf("%w: %s", ErrFileChanged, path)
	}
	var basic struct {
		Created, Accessed, Written, Changed int64
		Attributes, Padding                 uint32
	}
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return Stamp{}, err
	}
	return Stamp{
		Size: size, MTime: mtime, ChangeTime: basic.Changed, Created: basic.Created,
		Identity: fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow),
	}, nil
}

func InspectMounts(path string) (Mounts, error) {
	handle, err := openPath(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return Mounts{}, err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return Mounts{}, err
	}
	return Mounts{Stable: fmt.Sprintf("%s:%d", strings.ToLower(filepath.VolumeName(path)), info.VolumeSerialNumber)}, nil
}

func mountedDirectoryLocations(paths []string) ([]directoryLocation, error) {
	return make([]directoryLocation, len(paths)), nil
}

func openPath(path string, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(name, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func DirectoryAccess(path string, readOnly bool) error {
	access := uint32(windows.FILE_LIST_DIRECTORY | windows.FILE_READ_ATTRIBUTES)
	if !readOnly {
		access |= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA
	}
	handle, err := openPath(path, access)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("not a regular directory: %s", path)
	}
	return nil
}

func publishNew(from, to string, _ Stamp, _ Mounts) error {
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

// Mark the verified handle for deletion so a replacement cannot inherit consent.
func deleteRegular(path string, _ fs.FileInfo, expected Stamp) (bool, error) {
	entry, err := Regular(path)
	if err != nil {
		return false, err
	}
	handle, err := openPath(path, windows.FILE_READ_ATTRIBUTES|windows.DELETE)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(handle)
	stamp, err := handleFingerprint(handle, path, entry)
	if err != nil {
		return false, err
	}
	if stamp != expected {
		return false, ErrFileChanged
	}
	remove := byte(1)
	return true, windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &remove, 1)
}
