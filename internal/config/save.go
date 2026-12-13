package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"

	"nabe/internal/filesystem"

	"github.com/pelletier/go-toml/v2"
)

// Save replaces the configuration only if it still matches the loaded version.
// The returned settings carry the new version for subsequent saves.
func Save(before, next Settings) (Settings, error) {
	path := before.path
	if path == "" {
		return Settings{}, errors.New("load the configuration before saving")
	}
	if !slices.Equal(before.WorkingDirs, next.WorkingDirs) {
		lock, err := filesystem.LockBatch(Layout(before.Base).Temp())
		if err != nil {
			return Settings{}, err
		}
		defer lock.Close()
	}
	encoded, err := toml.Marshal(next)
	if err != nil {
		return Settings{}, err
	}
	saved, err := decode(before.Base, path, encoded)
	if err != nil {
		return Settings{}, err
	}
	for _, dir := range saved.WorkingDirs {
		if !slices.Contains(before.WorkingDirs, dir) {
			if err := filesystem.CheckDirectory(dir); err != nil {
				return Settings{}, fmt.Errorf("%s: %w", dir, err)
			}
		}
	}
	conflict := fmt.Errorf("reload or restart: configuration changed or is unavailable: %s", path)
	if err := filesystem.CheckPath(path); err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	info, err := filesystem.Regular(path)
	if err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	// An identical replacement before Save is fine. Once we read permissions
	// and content, the same file must remain in place through staging.
	stamp, err := filesystem.Fingerprint(path, info)
	if err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	current, err := os.ReadFile(path)
	if err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	if sha256.Sum256(current) != before.version {
		return Settings{}, conflict
	}
	if err := filesystem.ReplaceFile(path, encoded, info.Mode(), &stamp); err != nil {
		return Settings{}, err
	}
	saved.path, saved.version = path, sha256.Sum256(encoded)
	return saved, nil
}
