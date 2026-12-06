package scanner

import (
	"fmt"
	"os"
	"path/filepath"

	"nabe/internal/config"
	"nabe/internal/filesystem"
)

func CheckMedia(c config.Settings, source string) error {
	source, err := c.Paths().ScanDirectory(source)
	if err != nil {
		return err
	}
	output, err := c.Paths().OutputDir(source)
	if err != nil {
		return err
	}
	if err := filesystem.CheckPath(source); err != nil {
		return err
	}
	if err := filesystem.DirectoryAccess(source, true); err != nil {
		return fmt.Errorf("recording directory %s is unavailable: %w", source, err)
	}
	if err := filesystem.CheckPath(output); err != nil {
		return fmt.Errorf("output directory %s: %w", output, err)
	}
	for parent := output; ; parent = filepath.Dir(parent) {
		if err := filesystem.DirectoryAccess(parent, false); !os.IsNotExist(err) || filepath.Dir(parent) == parent {
			if err != nil {
				return fmt.Errorf("cannot write to output directory %s: %w", parent, err)
			}
			return nil
		}
	}
}
