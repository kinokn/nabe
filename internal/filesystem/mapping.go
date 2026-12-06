package filesystem

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const RootNamespace = "_nabe_roots"
const InPlaceSuffix = ".nabe.mp4"

type Mapping struct {
	Source, Output string
	External       bool
}

func (m Mapping) InPlace() bool { return m.Source == m.Output }

func (m Mapping) Validate() error {
	if !m.InPlace() && (Contains(m.Source, m.Output) || Contains(m.Output, m.Source)) {
		return errors.New("source_dir and output_dir must be equal or disjoint")
	}
	return nil
}

// Scope computes the cache and output namespace without touching the filesystem.
func (m Mapping) Scope(path string) (Mapping, string, error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return m, "", err
	}
	if !Contains(m.Source, dir) {
		if Contains(m.Output, dir) || Contains(dir, m.Output) {
			return m, "", errors.New("source and output must be disjoint")
		}
		digest := sha256.Sum256([]byte(dir))
		m = Mapping{Source: dir, Output: filepath.Join(m.Output, RootNamespace, fmt.Sprintf("%x", digest[:16])), External: true}
	}
	return m, dir, nil
}

func (m Mapping) OutputDir(sourceDir string) (string, error) {
	if !Contains(m.Source, sourceDir) {
		return "", fmt.Errorf("directory is outside the source root: %s", sourceDir)
	}
	rel, err := filepath.Rel(m.Source, sourceDir)
	if err != nil {
		return "", err
	}
	if m.Reserved(sourceDir) {
		return "", fmt.Errorf("reserved output directory: %s", RootNamespace)
	}
	return filepath.Join(m.Output, rel), nil
}

func (m Mapping) Reserved(sourceDir string) bool {
	return !m.External && Contains(filepath.Join(m.Source, RootNamespace), sourceDir)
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
