package tui

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sort"
	"time"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/scanner"
)

const (
	deleteOutput = iota
	deleteXML
	deleteSource
)

type deleteTarget struct {
	kind  int
	path  string
	info  fs.FileInfo
	mount string
}

type deleteResult struct {
	target  deleteTarget
	removed bool
	err     error
}

func availableTargets(c config.Settings, r recording.Recording) ([]deleteTarget, error) {
	if r.OutputOnly() {
		if !filesystem.Contains(c.Output, r.Path) || !recording.IsOutput(r.Path) || r.Output.Path != r.Path || r.Output.Info == nil ||
			(c.Paths().InPlace() && !recording.IsInPlaceOutput(r.Path)) {
			return nil, fmt.Errorf("invalid output path: %s", r.Path)
		}
		info := r.Output.Info
		if err := filesystem.Unchanged(r.Path, info); err != nil {
			return nil, err
		}
		mount, err := filesystem.FileMount(r.Path)
		if err != nil {
			return nil, err
		}
		return []deleteTarget{{kind: deleteOutput, path: r.Path, info: info, mount: mount}}, nil
	}
	if r.DanmakuOnly() {
		return nil, nil
	}
	if !scanner.IsSource(c, r.Path) {
		return nil, fmt.Errorf("invalid recording path: %s", r.Path)
	}
	if err := filesystem.CheckPath(r.Path); err != nil {
		return nil, err
	}
	video, err := filesystem.Regular(r.Path)
	if err != nil {
		return nil, err
	}
	if r.Source.Info != nil && (!os.SameFile(video, r.Source.Info) || filesystem.Fingerprint(video) != filesystem.Fingerprint(r.Source.Info)) {
		return nil, fmt.Errorf("recording changed since the scan: %s", r.Path)
	}
	xml := filesystem.Stem(r.Path) + ".xml"
	xmlInfo, xmlErr := filesystem.OptionalFile(xml)
	cutoff := time.Now().Add(-c.MinimumAge)
	var list []deleteTarget
	add := func(kind int, path string, info fs.FileInfo) error {
		mount, err := filesystem.FileMount(path)
		if err != nil {
			return err
		}
		list = append(list, deleteTarget{kind: kind, path: path, info: info, mount: mount})
		return nil
	}
	if !video.ModTime().After(cutoff) && (xmlInfo == nil || !xmlInfo.ModTime().After(cutoff)) {
		if err := add(deleteSource, r.Path, video); err != nil {
			return nil, err
		}
		if xmlErr == nil && xmlInfo != nil {
			shared, err := scanner.ConflictInDirectory(c, r.Path)
			if err != nil {
				return nil, err
			}
			if !shared && r.Danmaku.State != recording.DanmakuConflict {
				if err := add(deleteXML, xml, xmlInfo); err != nil {
					return nil, err
				}
			}
		}
	}
	outputs := r.OtherOutputs
	if r.Output.Present() && r.Output.Info != nil {
		outputs = append([]recording.File{r.Output.File}, outputs...)
	}
	if len(outputs) == 0 {
		return list, nil
	}
	expected, err := c.OutputPath(r.Path)
	if err != nil {
		return nil, err
	}
	legacy := scanner.LegacyOutputs(r.Path, expected)
	for _, output := range outputs {
		if output.Path != expected && !slices.Contains(legacy[:], output.Path) {
			return nil, fmt.Errorf("invalid output path: %s", output.Path)
		}
		if err := filesystem.Unchanged(output.Path, output.Info); err != nil {
			return nil, err
		}
		if !os.SameFile(output.Info, video) {
			if err := add(deleteOutput, output.Path, output.Info); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

func verifyDeleteTarget(target deleteTarget) error {
	mount, err := filesystem.FileMount(target.path)
	if err != nil {
		return err
	}
	if mount != target.mount {
		return fmt.Errorf("filesystem changed while reviewing %s", target.path)
	}
	return filesystem.Unchanged(target.path, target.info)
}

// Validate the entire plan under the batch lock before deleting the first file.
// Leave originals until last so companions remain discoverable after an I/O error.
func executeCleanup(c config.Settings, files []recording.Recording, targets []deleteTarget) ([]deleteResult, error) {
	lock, err := filesystem.LockBatch(c.Layout().Temp())
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	available := make(map[string]deleteTarget)
	for _, file := range files {
		current, err := availableTargets(c, file)
		if err != nil {
			return nil, err
		}
		for _, target := range current {
			available[target.path] = target
		}
	}
	for _, target := range targets {
		if current, ok := available[target.path]; !ok || current.kind != target.kind {
			return nil, fmt.Errorf("file is no longer eligible for deletion: %s", target.path)
		}
		if err := verifyDeleteTarget(target); err != nil {
			return nil, err
		}
	}
	results := make([]deleteResult, len(targets))
	for i, target := range targets {
		results[i] = deleteResult{target: target}
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].target.kind < results[j].target.kind })
	for i := range results {
		result := &results[i]
		err := verifyDeleteTarget(result.target)
		if err == nil {
			err = os.Remove(result.target.path)
		}
		if err != nil {
			result.err = err
			return results, err
		}
		result.removed = true
	}
	return results, nil
}
