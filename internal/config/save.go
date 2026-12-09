package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"nabe/internal/filesystem"

	"github.com/pelletier/go-toml/v2"
)

// Save merges settings changed by the caller with the last valid on-disk
// settings. The TOML file is reformatted when there is a change to write.
func Save(path string, before, next Settings) error {
	if err := filesystem.CheckPath(path); err != nil {
		return err
	}
	info, err := filesystem.Regular(path)
	if err != nil {
		return err
	}
	stamp, err := filesystem.Fingerprint(path, info)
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
	updated := current
	merge := settingsMerge{}
	currentText, beforeText, nextText, mergedText := textSettings(&current), textSettings(&before), textSettings(&next), textSettings(&updated)
	for i, setting := range currentText {
		mergeSetting(&merge, setting.key, mergedText[i].value, *setting.value, *beforeText[i].value, *nextText[i].value, equal[string])
	}
	mergeSetting(&merge, "working_dirs", &updated.WorkingDirs, current.WorkingDirs, before.WorkingDirs, next.WorkingDirs, slices.Equal)
	mergeSetting(&merge, "target_codec", &updated.TargetCodec, current.TargetCodec, before.TargetCodec, next.TargetCodec, equal)
	mergeSetting(&merge, "input_filter.include", &updated.InputFilter.Include, current.InputFilter.Include, before.InputFilter.Include, next.InputFilter.Include, slices.Equal)
	mergeSetting(&merge, "input_filter.exclude", &updated.InputFilter.Exclude, current.InputFilter.Exclude, before.InputFilter.Exclude, next.InputFilter.Exclude, slices.Equal)
	mergeSetting(&merge, "input_filter.codec", &updated.InputFilter.Codec, current.InputFilter.Codec, before.InputFilter.Codec, next.InputFilter.Codec, slices.Equal)
	mergeSetting(&merge, "export.structure", &updated.Export.Structure, current.Export.Structure, before.Export.Structure, next.Export.Structure, equal)
	mergeSetting(&merge, "export.add_to_workspace", &updated.Export.AddToWorkspace, current.Export.AddToWorkspace, before.Export.AddToWorkspace, next.Export.AddToWorkspace, equal)
	if merge.err != nil || !merge.changed {
		return merge.err
	}
	encoded, err := toml.Marshal(updated)
	if err != nil {
		return err
	}
	if _, err := decode(before.Base, path, encoded); err != nil {
		return err
	}
	staged, err := os.CreateTemp(filepath.Dir(path), ".nabe-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name())
	_, writeErr := staged.Write(encoded)
	if err := errors.Join(writeErr, staged.Chmod(info.Mode().Perm()), staged.Sync(), staged.Close()); err != nil {
		return err
	}
	latest, err := filesystem.ReadStamp(path)
	if err != nil {
		return err
	}
	if latest != stamp {
		return fmt.Errorf("configuration changed while saving: %s", path)
	}
	return os.Rename(staged.Name(), path)
}

type textSetting struct {
	key   string
	value *string
}

func textSettings(c *Settings) []textSetting {
	return []textSetting{
		{"tool_dir", &c.Tools},
		{"ffmpeg_path", &c.FFmpegPath},
		{"ffprobe_path", &c.FFprobePath},
		{"danmaku_factory_path", &c.DanmakuFactoryPath},
		{"database_file", &c.DatabaseFile},
		{"language", &c.Language},
		{"theme_file", &c.ThemeFile},
		{"export.directory", &c.Export.Directory},
		{"export.name", &c.Export.Name},
	}
}

type settingsMerge struct {
	changed bool
	err     error
}

func equal[T comparable](a, b T) bool { return a == b }

func mergeSetting[T any](m *settingsMerge, key string, merged *T, current, before, next T, same func(T, T) bool) {
	if m.err != nil || same(before, next) || same(current, next) {
		return
	}
	if !same(current, before) {
		m.err = fmt.Errorf("setting %s changed on disk", key)
		return
	}
	*merged = next
	m.changed = true
}
