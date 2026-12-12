package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"nabe/configs"
	"nabe/internal/filesystem"
)

type Layout string

func (l Layout) Path(path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(string(l), path)
}

func (l Layout) Tools() string    { return l.Path("bin") }
func (l Layout) Config() string   { return l.Path("conf/nabe.toml") }
func (l Layout) Database() string { return l.Path("data/nabe-index.db") }
func (l Layout) Temp() string     { return l.Path("tmp") }

func (l Layout) Prepare() error {
	dirs := []string{l.Tools(), filepath.Dir(l.Config()), filepath.Dir(l.Database()), l.Path("fonts"), l.Path("logs"), l.Temp()}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("prepare runtime directory %s: %w", dir, err)
		}
		if err := filesystem.DirectoryAccess(dir, dir == l.Tools()); err != nil {
			return fmt.Errorf("runtime directory %s: %w", dir, err)
		}
	}
	return nil
}

func CreateDefault(path string) error {
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".nabe-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(configs.Example)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	if err := os.Link(file.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}
