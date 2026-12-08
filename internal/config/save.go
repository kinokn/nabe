package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"nabe/internal/filesystem"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// Save updates the settings exposed in the TUI while preserving the rest of the
// user's configuration, including comments, relative paths and advanced options.
func Save(path string, before, next Settings) error {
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
	changes := make(map[string]any)
	if !slices.Equal(before.WorkingDirs, next.WorkingDirs) {
		if !slices.Equal(before.WorkingDirs, current.WorkingDirs) && !slices.Equal(next.WorkingDirs, current.WorkingDirs) {
			return fmt.Errorf("setting working_dirs changed on disk")
		}
		changes["working_dirs"] = append([]string{}, next.WorkingDirs...)
	}
	if before.Language != next.Language {
		if before.Language != current.Language && next.Language != current.Language {
			return fmt.Errorf("setting language changed on disk")
		}
		changes["language"] = next.Language
	}
	if len(changes) == 0 {
		return nil
	}
	encoded := make(map[string]string, len(changes))
	for key, change := range changes {
		data, err := toml.Marshal(map[string]any{key: change})
		if err != nil {
			return err
		}
		_, encoded[key], _ = strings.Cut(strings.TrimSpace(string(data)), " = ")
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
		keyNode := keys.Node()
		key := string(keyNode.Data)
		value, changed := encoded[key]
		if !changed {
			continue
		}
		raw := node.Value().Raw
		if node.Value().Kind == unstable.Array {
			raw, err = arrayRange(data, keyNode.Raw, node.Value())
			if err != nil {
				return err
			}
		}
		updated.Write(data[offset:raw.Offset])
		updated.WriteString(value)
		offset = int(raw.Offset + raw.Length)
		delete(encoded, key)
	}
	if err := parser.Error(); err != nil {
		return err
	}
	updated.Write(data[offset:])
	if updated.Len() > 0 && updated.Bytes()[updated.Len()-1] != '\n' {
		updated.WriteByte('\n')
	}
	for _, key := range []string{"working_dirs", "language"} {
		if value, ok := encoded[key]; ok {
			fmt.Fprintf(&updated, "%s = %s\n", key, value)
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

// The TOML parser reports the string ranges inside an array but not the range
// of the enclosing value. Use the last string to skip any brackets in paths.
func arrayRange(data []byte, key unstable.Range, array *unstable.Node) (unstable.Range, error) {
	afterKey := int(key.Offset + key.Length)
	open := bytes.IndexByte(data[afterKey:], '[')
	if open < 0 {
		return unstable.Range{}, fmt.Errorf("cannot locate working_dirs array")
	}
	start := afterKey + open
	end := start + 1
	children := array.Children()
	for children.Next() {
		raw := children.Node().Raw
		end = int(raw.Offset + raw.Length)
	}
	for end < len(data) {
		switch data[end] {
		case ']':
			return unstable.Range{Offset: uint32(start), Length: uint32(end + 1 - start)}, nil
		case '#':
			line := bytes.IndexByte(data[end:], '\n')
			if line < 0 {
				return unstable.Range{}, fmt.Errorf("cannot locate the end of working_dirs")
			}
			end += line
		case ' ', '\t', '\r', '\n', ',':
			end++
		default:
			return unstable.Range{}, fmt.Errorf("cannot locate the end of working_dirs")
		}
	}
	return unstable.Range{}, fmt.Errorf("cannot locate the end of working_dirs")
}
