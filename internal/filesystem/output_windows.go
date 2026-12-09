package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"unsafe"

	"golang.org/x/sys/windows"
)

func inspectOutputDirectory(path string, _ fs.FileInfo) (string, outputNames, error) {
	handle, err := openPath(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return "", outputNames{}, outputPathError(err)
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return "", outputNames{}, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", outputNames{}, fmt.Errorf("%w: invalid directory at %s", ErrUnsafeOutput, path)
	}
	var flags uint32
	err = windows.GetFileInformationByHandleEx(handle, windows.FileCaseSensitiveInfo,
		(*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)))
	if err != nil && !errors.Is(err, windows.ERROR_INVALID_PARAMETER) && !errors.Is(err, windows.ERROR_NOT_SUPPORTED) &&
		!errors.Is(err, windows.ERROR_INVALID_FUNCTION) {
		return "", outputNames{}, err
	}
	identity := fmt.Sprintf("%x:%x:%x", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow)
	return identity, outputNames{windows: true, fold: flags&1 == 0}, nil
}

func outputPathError(err error) error {
	if errors.Is(err, windows.ERROR_INVALID_NAME) || errors.Is(err, windows.ERROR_DIRECTORY) ||
		errors.Is(err, windows.ERROR_FILENAME_EXCED_RANGE) {
		return fmt.Errorf("%w: %w", ErrUnsafeOutput, err)
	}
	return err
}
