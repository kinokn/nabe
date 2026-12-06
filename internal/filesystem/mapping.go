package filesystem

import (
	"fmt"
	"path/filepath"
	"strings"
)

const InPlaceSuffix = ".nabe.mp4"

type Mapping struct {
	Source, Output string
}

func (m Mapping) InPlace() bool { return m.Source == m.Output }

func (m Mapping) Validate() error {
	if !filepath.IsAbs(m.Source) || !filepath.IsAbs(m.Output) {
		return fmt.Errorf("media roots must be absolute paths")
	}
	if !m.InPlace() && (Contains(m.Source, m.Output) || Contains(m.Output, m.Source)) {
		return fmt.Errorf("source_dir and output_dir must be equal or disjoint")
	}
	return nil
}

func (m Mapping) OutputDir(sourceDir string) (string, error) {
	if !Contains(m.Source, sourceDir) {
		return "", fmt.Errorf("directory is outside the source root: %s", sourceDir)
	}
	rel, err := filepath.Rel(m.Source, sourceDir)
	if err != nil {
		return "", err
	}
	return filepath.Join(m.Output, rel), nil
}

func (m Mapping) OutputPath(source string) (string, error) {
	if source == m.Source || !Contains(m.Source, source) {
		return "", fmt.Errorf("recording is outside the source root: %s", source)
	}
	dir, err := m.OutputDir(filepath.Dir(source))
	if err != nil {
		return "", err
	}
	suffix := ".mp4"
	if m.InPlace() {
		suffix = InPlaceSuffix
	}
	return filepath.Join(dir, Stem(filepath.Base(source))+suffix), nil
}

func Stem(path string) string {
	return strings.TrimSuffix(path, filepath.Ext(path))
}

// RelativeKey returns the slash-delimited index key for a path inside root.
func RelativeKey(root, path string) string {
	relative, _ := filepath.Rel(root, path)
	if relative == "." {
		return ""
	}
	return filepath.ToSlash(relative)
}
