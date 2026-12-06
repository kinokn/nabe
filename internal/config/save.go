package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"nabe/internal/filesystem"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// Save updates the settings exposed in the TUI while preserving the rest of the
// user's configuration, including comments, relative paths and advanced options.
func Save(path string, before, next Settings) error {
	if err := next.validate(); err != nil {
		return err
	}
	if err := filesystem.CheckPath(path); err != nil {
		return err
	}
	info, err := filesystem.Regular(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	current, err := decode(before.Base, path, data)
	if err != nil {
		return err
	}
	fields := []struct {
		key                   string
		before, current, next any
	}{
		{"source_dir", before.Source, current.Source, next.Source},
		{"output_dir", outputSetting(before), outputSetting(current), outputSetting(next)},
		{"codec", before.Codec, current.Codec, next.Codec},
		{"quality", before.Quality, current.Quality, next.Quality},
		{"danmaku", before.Danmaku, current.Danmaku, next.Danmaku},
		{"language", before.Language, current.Language, next.Language},
	}
	changes := make(map[string]string)
	for _, field := range fields {
		if field.before == field.next {
			continue
		}
		if field.before != field.current && field.next != field.current {
			return fmt.Errorf("setting %s changed on disk", field.key)
		}
		encoded, err := toml.Marshal(map[string]any{field.key: field.next})
		if err != nil {
			return err
		}
		_, value, _ := strings.Cut(strings.TrimSpace(string(encoded)), " = ")
		changes[field.key] = value
	}
	if len(changes) == 0 {
		return nil
	}
	var parser unstable.Parser
	parser.Reset(data)
	var updated bytes.Buffer
	offset := 0
	for parser.NextExpression() {
		node := parser.Expression()
		if node.Kind != unstable.KeyValue {
			return fmt.Errorf("expected flat configuration")
		}
		keys := node.Key()
		keys.Next()
		key := string(keys.Node().Data)
		value, changed := changes[key]
		if !changed {
			continue
		}
		raw := node.Value().Raw
		if node.Value().Kind == unstable.Bool {
			raw = parser.Range(node.Value().Data)
		}
		updated.Write(data[offset:raw.Offset])
		updated.WriteString(value)
		offset = int(raw.Offset + raw.Length)
		delete(changes, key)
	}
	if err := parser.Error(); err != nil {
		return err
	}
	updated.Write(data[offset:])
	if updated.Len() > 0 && updated.Bytes()[updated.Len()-1] != '\n' {
		updated.WriteByte('\n')
	}
	for _, field := range fields {
		if value, ok := changes[field.key]; ok {
			fmt.Fprintf(&updated, "%s = %s\n", field.key, value)
		}
	}
	if _, err := decode(before.Base, path, updated.Bytes()); err != nil {
		return err
	}
	staged, err := os.CreateTemp(filepath.Dir(path), ".nabe-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	_, writeErr := staged.Write(updated.Bytes())
	if err := errors.Join(writeErr, staged.Chmod(info.Mode().Perm()), staged.Sync(), staged.Close()); err != nil {
		return err
	}
	if err := filesystem.Unchanged(path, info); err != nil {
		return err
	}
	return os.Rename(staged.Name(), path)
}

func outputSetting(c Settings) string {
	if c.Paths().InPlace() {
		return ""
	}
	return c.Output
}
