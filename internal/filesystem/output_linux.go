package filesystem

import (
	"errors"
	"fmt"
	"io/fs"

	"golang.org/x/sys/unix"
)

func inspectOutputDirectory(path string, entry fs.FileInfo) (string, outputNames, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", outputNames{}, outputPathError(err)
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return "", outputNames{}, err
	}
	identity := fmt.Sprintf("%x:%x", stat.Dev, stat.Ino)
	stamp, err := Fingerprint(path, entry)
	if err != nil {
		return "", outputNames{}, err
	}
	if identity != stamp.Identity {
		return "", outputNames{}, fmt.Errorf("directory changed during planning: %s", path)
	}
	var volume unix.Statfs_t
	if err := unix.Fstatfs(fd, &volume); err != nil {
		return "", outputNames{}, err
	}
	rules := outputNames{maxBytes: int(volume.Namelen)}
	switch uint32(volume.Type) {
	case unix.EXT4_SUPER_MAGIC, unix.F2FS_SUPER_MAGIC, 0xca451a4e: // bcachefs
		const casefoldFlag = 0x40000000 // FS_CASEFOLD_FL
		flags, err := unix.IoctlGetInt(fd, unix.FS_IOC_GETFLAGS)
		if err != nil {
			return "", outputNames{}, err
		}
		rules.fold = flags&casefoldFlag != 0
	case unix.MSDOS_SUPER_MAGIC, unix.EXFAT_SUPER_MAGIC, 0x5346544e, unix.CIFS_SUPER_MAGIC,
		unix.SMB2_SUPER_MAGIC, unix.V9FS_MAGIC: // Includes WSL DrvFS over 9p.
		rules.fold, rules.windows = true, true
	case unix.OVERLAYFS_SUPER_MAGIC, unix.TMPFS_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC:
	default:
		// Remote and userspace filesystems can choose case semantics that
		// statfs does not expose. Reserve case variants conservatively.
		rules.fold = true
	}
	return identity, rules, nil
}

func outputPathError(err error) error {
	if errors.Is(err, unix.ENAMETOOLONG) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		return fmt.Errorf("%w: %w", ErrUnsafeOutput, err)
	}
	return err
}
