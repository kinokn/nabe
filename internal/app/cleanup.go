package app

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sort"
	"time"

	"nabe/internal/config"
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

func availableTargets(c config.Settings, r recording) ([]deleteTarget, error) {
	if r.outputOnly {
		if !config.Contains(c.Output, r.Path) || !isOutputFile(r.Path) || len(r.encoded) != 1 || r.encoded[0].path != r.Path || r.encoded[0].info == nil {
			return nil, fmt.Errorf("invalid output path: %s", r.Path)
		}
		info := r.encoded[0].info
		if err := unchanged(r.Path, info); err != nil {
			return nil, err
		}
		mount, err := fileMount(r.Path)
		if err != nil {
			return nil, err
		}
		return []deleteTarget{{kind: deleteOutput, path: r.Path, info: info, mount: mount}}, nil
	}
	if !isVideo(r.Path) || !config.Contains(c.Source, r.Path) {
		return nil, fmt.Errorf("invalid recording path: %s", r.Path)
	}
	if err := checkPath(r.Path); err != nil {
		return nil, err
	}
	video, err := regular(r.Path)
	if err != nil {
		return nil, err
	}
	if r.sourceInfo != nil && (!os.SameFile(video, r.sourceInfo) || fingerprint(video) != fingerprint(r.sourceInfo)) {
		return nil, fmt.Errorf("recording changed since the scan: %s", r.Path)
	}
	xml := stem(r.Path) + ".xml"
	xmlInfo, xmlErr := optionalFile(xml)
	cutoff := time.Now().Add(-c.MinimumAge)
	var list []deleteTarget
	add := func(kind int, path string, info fs.FileInfo) error {
		mount, err := fileMount(path)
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
			shared, err := conflictInDirectory(r.Path)
			if err != nil {
				return nil, err
			}
			if !shared {
				if err := add(deleteXML, xml, xmlInfo); err != nil {
					return nil, err
				}
			}
		}
	}
	outputs := r.encoded
	if len(outputs) == 0 && r.Output != "" && r.outputInfo != nil {
		outputs = []encodedFile{{path: r.Output, info: r.outputInfo}}
	}
	if len(outputs) == 0 {
		return list, nil
	}
	expected, err := c.OutputPath(r.Path)
	if err != nil {
		return nil, err
	}
	legacy := legacyOutputs(r.Path, expected)
	for _, output := range outputs {
		if output.path != expected && !slices.Contains(legacy[:], output.path) {
			return nil, fmt.Errorf("invalid output path: %s", output.path)
		}
		if err := unchanged(output.path, output.info); err != nil {
			return nil, err
		}
		if !os.SameFile(output.info, video) {
			if err := add(deleteOutput, output.path, output.info); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

func verifyDeleteTarget(target deleteTarget) error {
	mount, err := fileMount(target.path)
	if err != nil {
		return err
	}
	if mount != target.mount {
		return fmt.Errorf("filesystem changed while reviewing %s", target.path)
	}
	return unchanged(target.path, target.info)
}

// Validate the entire plan under the batch lock before deleting the first file.
// Leave originals until last so companions remain discoverable after an I/O error.
func executeCleanup(c config.Settings, files []recording, targets []deleteTarget) ([]deleteResult, error) {
	lock, err := lockBatch(c)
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
