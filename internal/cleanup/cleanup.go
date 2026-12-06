package cleanup

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

type Candidate struct {
	recording.File
	Kind   Kind
	Recent bool
}

// Candidates includes cached files for browsing. Plan requires live identities
// before it can turn a selection into deletion targets.
func Candidates(r recording.Recording) []Candidate {
	var files []Candidate
	if r.Source.Present() {
		files = append(files, Candidate{File: r.Source, Kind: Source, Recent: r.Recent || r.Danmaku.Recent})
	}
	if r.Danmaku.Present() && r.Danmaku.State != recording.DanmakuConflict {
		files = append(files, Candidate{File: r.Danmaku.File, Kind: Danmaku, Recent: r.Recent || r.Danmaku.Recent})
	}
	if r.Output.Present() {
		files = append(files, Candidate{File: r.Output.File, Kind: Output})
	}
	return files
}

type Risk uint8

const (
	UnencodedOriginal Risk = 1 << iota
	OnlyVideo
	BothVideos
)

type Target struct {
	Candidate
	Mount string
	Risk  Risk
}

type Result struct {
	Target  Target
	Removed bool
	Err     error
}

// Plan verifies each selected file and any companion used to assess its risk.
// It never discovers a new deletion target from disk.
func Plan(c config.Settings, records []recording.Recording, selected map[string]bool) ([]Target, error) {
	if err := c.Paths().Validate(); err != nil {
		return nil, err
	}
	if len(selected) == 0 {
		return nil, nil
	}
	mounts, err := filesystem.InspectMounts(c.Source, c.Output)
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Add(-c.MinimumAge())
	plan := make([]Target, 0, len(selected))
	seen := make(map[string]bool, len(selected))
	for _, r := range records {
		for _, file := range Candidates(r) {
			if !selected[file.Path] || seen[file.Path] {
				continue
			}
			if file.Info == nil || file.Recent || (file.Kind != Output && file.Info.ModTime().After(cutoff)) {
				return nil, fmt.Errorf("file is recent or has not been checked by a live scan: %s", file.Path)
			}
			if mounts != r.Mounts {
				return nil, fmt.Errorf("filesystem changed since the file was scanned: %s", file.Path)
			}
			if !validPath(c, r, file) {
				return nil, fmt.Errorf("invalid deletion path: %s", file.Path)
			}
			mount, err := filesystem.FileMount(file.Path)
			if err != nil {
				return nil, err
			}
			if err := filesystem.Unchanged(file.Path, file.Info); err != nil {
				return nil, err
			}
			if file.Kind != Output && r.Source.Info != nil {
				if err := filesystem.Unchanged(r.Source.Path, r.Source.Info); err != nil {
					return nil, err
				}
				if r.Danmaku.State != recording.DanmakuConflict {
					if err := filesystem.Unchanged(filesystem.Stem(r.Source.Path)+".xml", r.Danmaku.Info); err != nil {
						return nil, err
					}
				}
			}
			risk := videoRisk(r, file.Kind, selected)
			plan = append(plan, Target{Candidate: file, Mount: mount, Risk: risk})
			seen[file.Path] = true
		}
	}
	if len(seen) != len(selected) {
		return nil, fmt.Errorf("one or more selected files are no longer available")
	}
	sort.Slice(plan, func(i, j int) bool { return plan[i].Path < plan[j].Path })
	return plan, nil
}

func validPath(c config.Settings, r recording.Recording, file Candidate) bool {
	switch file.Kind {
	case Source:
		return r.Path == file.Path && recording.IsSource(c.Paths(), file.Path)
	case Danmaku:
		if !filesystem.Contains(c.Source, file.Path) || !strings.EqualFold(filepath.Ext(file.Path), ".xml") {
			return false
		}
		if !r.Source.Present() {
			return r.Path == file.Path
		}
		return recording.IsSource(c.Paths(), r.Source.Path) && filesystem.Stem(r.Source.Path)+".xml" == file.Path
	case Output:
		if !filesystem.Contains(c.Output, file.Path) || !recording.IsOutput(file.Path) {
			return false
		}
		if !r.Source.Present() {
			return r.Path == file.Path && (!c.Paths().InPlace() || recording.IsInPlaceOutput(file.Path))
		}
		expected, err := c.OutputPath(r.Source.Path)
		return err == nil && file.Path == expected && (r.Source.Info == nil || !os.SameFile(r.Source.Info, file.Info))
	}
	return false
}

func videoRisk(r recording.Recording, kind Kind, selected map[string]bool) Risk {
	if kind == Danmaku {
		return 0
	}
	var risk Risk
	if kind == Source && r.Output.Verification != recording.Verified {
		risk |= UnencodedOriginal
	}
	if selected[r.Source.Path] && selected[r.Output.Path] {
		return risk | BothVideos
	}
	other := r.Source
	if kind == Source {
		other = r.Output.File
	}
	if other.Info == nil || filesystem.Unchanged(other.Path, other.Info) != nil {
		risk |= OnlyVideo
	}
	return risk
}

// Check the reviewed plan under the same lock used by encoding. Originals go
// last so a failed deletion leaves the other files discoverable on refresh.
func Execute(c config.Settings, records []recording.Recording, targets []Target) ([]Result, error) {
	lock, err := filesystem.LockBatch(c.Layout().Temp())
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	selected := make(map[string]bool, len(targets))
	for _, target := range targets {
		if selected[target.Path] {
			return nil, fmt.Errorf("duplicate deletion target: %s", target.Path)
		}
		selected[target.Path] = true
	}
	current, err := Plan(c, records, selected)
	if err != nil {
		return nil, err
	}
	reviewed := make(map[string]Target, len(targets))
	for _, target := range targets {
		reviewed[target.Path] = target
	}
	results := make([]Result, len(current))
	for i, target := range current {
		before := reviewed[target.Path]
		if before.Kind != target.Kind || before.Risk != target.Risk || before.Mount != target.Mount ||
			!filesystem.SameVersion(before.Info, target.Info) {
			return nil, fmt.Errorf("file or deletion risk changed while reviewing: %s", target.Path)
		}
		results[i] = Result{Target: target}
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Target.Kind < results[j].Target.Kind })
	for i := range results {
		result := &results[i]
		target := result.Target
		mount, err := filesystem.FileMount(target.Path)
		if err == nil && mount != target.Mount {
			err = fmt.Errorf("filesystem changed while reviewing %s", target.Path)
		}
		if err == nil {
			err = filesystem.Unchanged(target.Path, target.Info)
		}
		if err == nil {
			err = os.Remove(target.Path)
		}
		if err != nil {
			result.Err = err
			return results, err
		}
		result.Removed = true
	}
	return results, nil
}
