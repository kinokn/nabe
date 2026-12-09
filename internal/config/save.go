package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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
	lock, err := filesystem.LockBatch(before.Layout().Temp())
	if err != nil {
		return Settings{}, err
	}
	defer lock.Close()

	conflict := fmt.Errorf("reload or restart: configuration changed on disk: %s", path)
	stamp, err := filesystem.ReadStamp(path)
	if err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	if stamp != before.stamp {
		return Settings{}, conflict
	}
	if reflect.DeepEqual(before, next) {
		return before, nil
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
	info, err := filesystem.Regular(path)
	if err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	staged, err := os.CreateTemp(filepath.Dir(path), ".nabe-config-*")
	if err != nil {
		return Settings{}, err
	}
	defer os.Remove(staged.Name())
	_, writeErr := staged.Write(encoded)
	if err := errors.Join(writeErr, staged.Chmod(info.Mode().Perm()), staged.Sync(), staged.Close()); err != nil {
		return Settings{}, err
	}
	replacement, err := filesystem.ReadStamp(staged.Name())
	if err != nil {
		return Settings{}, err
	}
	latest, err := filesystem.ReadStamp(path)
	if err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	if latest != stamp {
		return Settings{}, conflict
	}
	if err := os.Rename(staged.Name(), path); err != nil {
		return Settings{}, err
	}
	// Rename can change ctime. Record the new stamp only for the file we wrote.
	data, published, err := readConfig(path)
	if err != nil {
		return Settings{}, errors.Join(conflict, err)
	}
	if published.Identity != replacement.Identity || !bytes.Equal(data, encoded) {
		return Settings{}, conflict
	}
	saved.path, saved.stamp = path, published
	return saved, nil
}

func readConfig(path string) ([]byte, filesystem.Stamp, error) {
	stamp, err := filesystem.ReadStamp(path)
	if err != nil {
		return nil, filesystem.Stamp{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, filesystem.Stamp{}, err
	}
	latest, err := filesystem.ReadStamp(path)
	if err != nil {
		return nil, filesystem.Stamp{}, err
	}
	if latest != stamp {
		return nil, filesystem.Stamp{}, fmt.Errorf("configuration changed while reading: %s", path)
	}
	return data, stamp, nil
}
