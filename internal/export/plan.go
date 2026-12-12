package export

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
)

type Selection struct {
	Path  string
	Stamp filesystem.Stamp
}

type FileRef struct {
	Selection
	Directory string
}

type Decision string

const (
	Create   Decision = "create"
	Skip     Decision = "skip"
	Replace  Decision = "replace"
	KeepBoth Decision = "keep_both"
)

type Decisions struct {
	Default Decision               // Applies to conflicts without an individual choice.
	ByInput map[Selection]Decision // An explicit Skip also applies to an unconflicted input.
}

type TargetState string

const (
	Missing TargetState = "missing"
	Regular TargetState = "regular_file"
	Unsafe  TargetState = "unsafe"
	Unknown TargetState = "unknown"
)

type Conflict string

const (
	ExistingTarget Conflict = "existing_target"
	BatchTarget    Conflict = "batch_target"
	InputTarget    Conflict = "input_target"
)

type Target struct {
	State    TargetState
	observed filesystem.OutputPath
}

type Entry struct {
	FileRef
	Match        Match
	StandardPath string
	Standard     Target
	Conflicts    []Conflict
	Decision     Decision
	Problem      string
}

// Task records what Finalize observed for the actual input and destination.
// A future executor must recheck that evidence before touching user files.
type Task struct {
	Input      FileRef
	OutputPath string
	Output     filesystem.OutputPath
	Decision   Decision
	Options    Options
}

type Plan struct {
	Entries []Entry
	Tasks   []Task
}

type Preview struct {
	Entries []Entry
	options Options
	filter  Filter
}

type Request struct {
	Workspace Workspace
	Selected  []Selection
	Filter    Filter
	Options   Options
}

func (r Request) Preview() (Preview, error) {
	selected, err := sortedSelections(r.Selected, Decisions{})
	if err != nil {
		return Preview{}, err
	}
	entries, _, err := r.review(selected, false)
	if err != nil {
		return Preview{}, err
	}
	return Preview{Entries: entries, options: r.Options, filter: r.Filter}, nil
}

// Finalize rechecks the whole batch. Only an overwrite requires approval
// of the very same file and directory entry seen at preview time.
func (r Request) Finalize(preview Preview, decisions Decisions) (Plan, error) {
	if preview.options != r.Options || !preview.filter.equal(r.Filter) {
		return Plan{}, fmt.Errorf("preview the current export settings before finalizing")
	}
	selected, err := sortedSelections(r.Selected, decisions)
	if err != nil {
		return Plan{}, err
	}
	if len(preview.Entries) != len(selected) {
		return Plan{}, fmt.Errorf("preview the current selection before finalizing")
	}
	for i, selection := range selected {
		if selection != preview.Entries[i].Selection {
			return Plan{}, fmt.Errorf("preview the current selection before finalizing: %s", selection.Path)
		}
	}

	entries, batch, err := r.review(selected, true)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Entries: entries}
	batch.numbered = make(map[string]int)
	for i := range entries {
		entry := &entries[i]
		if entry.Problem != "" {
			continue
		}
		choice := decisions.ByInput[entry.Selection]
		if choice == "" {
			choice = entry.Decision
			if len(entry.Conflicts) > 0 && decisions.Default != "" {
				choice = decisions.Default
			}
		}
		path, output := entry.StandardPath, entry.Standard.observed
		entry.Decision = Skip
		switch choice {
		case Skip:
			continue
		case Replace:
			previous := preview.Entries[i]
			approval := previous.Standard.observed
			if !entry.CanReplace() || !previous.CanReplace() || previous.StandardPath != path ||
				approval.Stamp != output.Stamp || approval.Slot != output.Slot || approval.Mounts != output.Mounts {
				entry.Problem = "overwrite unavailable or target changed since preview: " + path
				continue
			}
		case KeepBoth:
			path, output, err = batch.allocateNumber(path, output.Slot)
			if err != nil {
				entry.Problem = err.Error()
				continue
			}
		}
		entry.Decision = choice
		plan.Tasks = append(plan.Tasks, Task{
			Input:      entry.FileRef,
			OutputPath: path, Output: output, Decision: entry.Decision, Options: r.Options,
		})
	}
	return plan, nil
}

func (e Entry) CanReplace() bool {
	return e.Problem == "" && len(e.Conflicts) == 1 && e.Conflicts[0] == ExistingTarget
}

// Reserve every selected input and standard target before assigning any
// decisions. A skipped selection still protects its paths from other tasks.
func (r Request) review(selected []Selection, final bool) ([]Entry, *batchTargets, error) {
	template, err := r.Options.compile()
	if err != nil {
		return nil, nil, err
	}
	index := indexedFiles(r.Workspace)
	entries := make([]Entry, len(selected))
	batch := &batchTargets{}
	batch.inputs = inputGuards{make(map[string]bool), make(map[string]bool), make(map[string]bool)}
	batch.reserved = targetReservations{make(map[string]int), make(map[string]int), make(map[string]bool)}
	for i, selection := range selected {
		file := index[selection.Path]
		entry := &entries[i]
		entry.Selection, entry.Match = selection, r.Filter.Match(file)
		entry.Directory = file.Directory
		entry.Decision = Skip
		entry.Problem = entry.inputProblem(file)
		err := batch.protectInput(selection, final)
		if entry.Problem != "" {
			continue
		}
		if err != nil {
			entry.Problem = err.Error()
			continue
		}
		entry.StandardPath, err = r.Options.target(template, file)
		if err != nil {
			entry.Standard.State = Unsafe
			entry.Problem = err.Error()
			continue
		}
		observed, err := batch.paths.InspectTarget(entry.StandardPath, final)
		entry.Standard.observed = observed
		batch.reserved.reserve(observed)
		switch {
		case errors.Is(err, filesystem.ErrUnsafeOutput):
			entry.Standard.State = Unsafe
		case err != nil:
			entry.Standard.State = Unknown
		case observed.Exists:
			entry.Standard.State = Regular
		default:
			entry.Standard.State = Missing
		}
		if err != nil {
			entry.Problem = err.Error()
		}
	}
	for i := range entries {
		entry := &entries[i]
		if entry.Problem != "" {
			continue
		}
		output := entry.Standard.observed
		if output.Exists {
			entry.Conflicts = append(entry.Conflicts, ExistingTarget)
		}
		if batch.reserved.conflicts(output) {
			entry.Conflicts = append(entry.Conflicts, BatchTarget)
		}
		if batch.inputs.conflicts(entry.StandardPath, output) {
			entry.Conflicts = append(entry.Conflicts, InputTarget)
		}
		if len(entry.Conflicts) == 0 {
			entry.Decision = Create
		}
	}
	return entries, batch, nil
}

func (e Entry) inputProblem(file fileindex.File) string {
	switch {
	case file.Kind != fileindex.Video:
		return "selected video is no longer in the workspace index"
	case !file.Confirmed:
		return "selected video is unconfirmed"
	case e.Stamp.Identity == "" || file.Stamp != e.Stamp:
		return "selected video has changed"
	case e.Match.Status == Matched:
		return ""
	case e.Match.Detail != "":
		return e.Match.Detail
	default:
		return "selected video does not match the input filter"
	}
}

func sortedSelections(values []Selection, decisions Decisions) ([]Selection, error) {
	if !validDecision(decisions.Default) {
		return nil, fmt.Errorf("invalid batch decision %q", decisions.Default)
	}
	unique := make(map[string]Selection, len(values))
	for _, sel := range values {
		if err := filesystem.ValidateAbsolutePath(sel.Path); err != nil {
			return nil, err
		}
		if other, ok := unique[sel.Path]; ok && sel != other {
			return nil, fmt.Errorf("multiple versions of the selected file: %s", sel.Path)
		}
		unique[sel.Path] = sel
	}
	for sel, decision := range decisions.ByInput {
		if current, ok := unique[sel.Path]; !ok || current != sel || !validDecision(decision) {
			return nil, fmt.Errorf("invalid decision %q for selection %s", decision, sel.Path)
		}
	}
	return slices.SortedFunc(maps.Values(unique), func(a, b Selection) int { return strings.Compare(a.Path, b.Path) }), nil
}

func validDecision(choice Decision) bool {
	return choice == "" || choice == Skip || choice == Replace || choice == KeepBoth
}
