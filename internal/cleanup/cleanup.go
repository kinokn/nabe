package cleanup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"time"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
)

type Kind int

const (
	Output Kind = iota
	Danmaku
	Source
)

type Target struct {
	kind  Kind
	path  string
	info  fs.FileInfo
	mount string
}

func (t Target) Kind() Kind   { return t.kind }
func (t Target) Path() string { return t.path }
func (t Target) Size() int64  { return t.info.Size() }

type Result struct {
	Target  Target
	Removed bool
	Err     error
}

func Plan(c config.Settings, records []recording.Recording) ([]Target, error) {
	if err := c.Paths().Validate(); err != nil {
		return nil, err
	}
	var plan []Target
	seen := make(map[string]bool)
	for _, record := range records {
		targets, err := availableTargets(c, record)
		if err != nil {
			return nil, err
		}
		for _, target := range targets {
			if !seen[target.path] {
				seen[target.path] = true
				plan = append(plan, target)
			}
		}
	}
	return plan, nil
}

func availableTargets(c config.Settings, r recording.Recording) ([]Target, error) {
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
		return []Target{{kind: Output, path: r.Path, info: info, mount: mount}}, nil
	}
	if r.DanmakuOnly() {
		return nil, nil
	}
	if !recording.IsSource(c.Paths(), r.Path) {
		return nil, fmt.Errorf("invalid recording path: %s", r.Path)
	}
	if err := filesystem.CheckPath(r.Path); err != nil {
		return nil, err
	}
	video, err := filesystem.Regular(r.Path)
	if err != nil {
		return nil, err
	}
	if r.Source.Info != nil && !filesystem.SameVersion(video, r.Source.Info) {
		return nil, fmt.Errorf("recording changed since the scan: %s", r.Path)
	}
	xml := filesystem.Stem(r.Path) + ".xml"
	xmlInfo, xmlErr := filesystem.OptionalFile(xml)
	if xmlErr != nil && !errors.Is(xmlErr, filesystem.ErrNonRegular) {
		return nil, xmlErr
	}
	if r.Source.Info != nil && r.Danmaku.State != recording.DanmakuConflict && !filesystem.SameVersion(xmlInfo, r.Danmaku.Info) {
		return nil, fmt.Errorf("XML changed since the scan: %s", xml)
	}
	cutoff := time.Now().Add(-c.MinimumAge())
	var list []Target
	add := func(kind Kind, path string, info fs.FileInfo) error {
		mount, err := filesystem.FileMount(path)
		if err != nil {
			return err
		}
		list = append(list, Target{kind: kind, path: path, info: info, mount: mount})
		return nil
	}
	if !video.ModTime().After(cutoff) && (xmlInfo == nil || !xmlInfo.ModTime().After(cutoff)) {
		if err := add(Source, r.Path, video); err != nil {
			return nil, err
		}
		if xmlErr == nil && xmlInfo != nil {
			shared, err := recording.SourceConflict(c.Paths(), r.Path)
			if err != nil {
				return nil, err
			}
			if !shared && r.Danmaku.State != recording.DanmakuConflict {
				if err := add(Danmaku, xml, xmlInfo); err != nil {
					return nil, err
				}
			}
		}
	}
	output := r.Output
	if !output.Present() || output.Info == nil {
		return list, nil
	}
	expected, err := c.OutputPath(r.Path)
	if err != nil {
		return nil, err
	}
	if output.Path != expected {
		return nil, fmt.Errorf("invalid output path: %s", output.Path)
	}
	if err := filesystem.Unchanged(output.Path, output.Info); err != nil {
		return nil, err
	}
	if !os.SameFile(output.Info, video) {
		if err := add(Output, output.Path, output.Info); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func verifyDeleteTarget(target Target) error {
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
func Execute(c config.Settings, files []recording.Recording, targets []Target) ([]Result, error) {
	lock, err := filesystem.LockBatch(c.Layout().Temp())
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	current, err := Plan(c, files)
	if err != nil {
		return nil, err
	}
	available := make(map[string]Kind, len(current))
	for _, target := range current {
		available[target.path] = target.kind
	}
	seen := make(map[string]bool, len(targets))
	for _, target := range targets {
		if kind, ok := available[target.path]; !ok || kind != target.kind || seen[target.path] {
			return nil, fmt.Errorf("file is no longer eligible for deletion: %s", target.path)
		}
		seen[target.path] = true
		if err := verifyDeleteTarget(target); err != nil {
			return nil, err
		}
	}
	results := make([]Result, len(targets))
	for i, target := range targets {
		results[i] = Result{Target: target}
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Target.kind < results[j].Target.kind })
	for i := range results {
		result := &results[i]
		err := verifyDeleteTarget(result.Target)
		if err == nil {
			err = os.Remove(result.Target.path)
		}
		if err != nil {
			result.Err = err
			return results, err
		}
		result.Removed = true
	}
	return results, nil
}
