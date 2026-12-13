package export

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"nabe/internal/filesystem"
	"nabe/internal/media"
)

type Selection struct {
	Path  string
	Stamp filesystem.Stamp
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

type Conflict string

const (
	ExistingTarget Conflict = "existing_target"
	BatchTarget    Conflict = "batch_target"
	InputTarget    Conflict = "input_target"
)

// Conflicts always describe Output. The preview retains the standard
// destination when a finalized task uses a numbered path.
type Entry struct {
	Input     Selection
	Output    filesystem.OutputPath
	Conflicts []Conflict
	Decision  Decision
	Problem   error
}

type Plan struct {
	Options        Options
	Tasks, Skipped []Entry
}

type Preview struct {
	Entries []Entry
	options Options
	filter  Filter
}

type Request struct {
	Workspace Workspace
	Selected  map[string]filesystem.Stamp
	Filter    Filter
	Options   Options
}

func (r Request) Preview() (Preview, error) {
	entries, _, err := r.review(nil)
	if err != nil {
		return Preview{}, err
	}
	return Preview{Entries: entries, options: r.Options, filter: r.Filter}, nil
}

// Finalize rechecks the whole batch. Only an overwrite requires approval
// of the very same file and directory entry seen at preview time.
func (r Request) Finalize(preview Preview, decisions Decisions) (Plan, error) {
	if preview.options != r.Options || !preview.filter.equal(r.Filter) {
		return Plan{}, errors.New("preview the current export settings before finalizing")
	}
	if len(preview.Entries) != len(r.Selected) {
		return Plan{}, errors.New("preview the current selection before finalizing")
	}
	if !validDecision(decisions.Default) {
		return Plan{}, fmt.Errorf("invalid batch decision %q", decisions.Default)
	}
	for input, decision := range decisions.ByInput {
		if stamp, ok := r.Selected[input.Path]; !ok || stamp != input.Stamp || !validDecision(decision) {
			return Plan{}, fmt.Errorf("invalid decision %q for selection %s", decision, input.Path)
		}
	}
	entries, batch, err := r.review(&preview)
	if err != nil {
		return Plan{}, err
	}
	plan := Plan{Options: r.Options}
	for i, entry := range entries {
		if entry.Problem != nil {
			plan.Skipped = append(plan.Skipped, entry)
			continue
		}
		if choice := decisions.ByInput[entry.Input]; choice != "" {
			entry.Decision = choice
		} else if len(entry.Conflicts) != 0 && decisions.Default != "" {
			entry.Decision = decisions.Default
		}
		switch entry.Decision {
		case Replace:
			previous := preview.Entries[i]
			if !entry.CanReplace() || !previous.CanReplace() || !entry.Output.SameTarget(previous.Output) {
				entry.Problem = fmt.Errorf("overwrite unavailable or target changed since preview: %s", entry.Output.Path)
			}
		case KeepBoth:
			entry.Output, entry.Problem = batch.allocateNumber(entry.Output)
			if entry.Problem == nil {
				entry.Conflicts = nil
			}
		}
		if entry.Problem != nil || entry.Decision == Skip {
			entry.Decision = Skip
			plan.Skipped = append(plan.Skipped, entry)
		} else {
			plan.Tasks = append(plan.Tasks, entry)
		}
	}
	return plan, nil
}

func (e Entry) CanReplace() bool {
	return e.Problem == nil && len(e.Conflicts) == 1 && e.Conflicts[0] == ExistingTarget
}

// Reserve every selected input and standard target before assigning any
// decisions. A skipped selection still protects its paths from other tasks.
func (r Request) review(previous *Preview) ([]Entry, *batchTargets, error) {
	if err := r.Options.Validate(); err != nil {
		return nil, nil, err
	}
	batch := &batchTargets{
		paths:      make(filesystem.OutputPaths),
		inputs:     r.Selected,
		inputSlots: make(map[string]bool),
		inputIDs:   make(map[string]bool),
		slots:      make(map[string]int),
		identities: make(map[string]int),
		parents:    make(map[string]bool),
		numbered:   make(map[string]int),
	}
	final := previous != nil
	entries := make([]Entry, len(r.Selected))
	for i, path := range slices.Sorted(maps.Keys(r.Selected)) {
		if err := filesystem.ValidateAbsolutePath(path); err != nil {
			return nil, nil, err
		}
		input := Selection{Path: path, Stamp: r.Selected[path]}
		if final && previous.Entries[i].Input != input {
			return nil, nil, fmt.Errorf("preview the current selection before finalizing: %s", path)
		}
		entry := &entries[i]
		entry.Input, entry.Decision = input, Skip
		file := r.Workspace.files[input.Path]
		// Even an invalid selection can alias another task's destination.
		err := batch.protectInput(input, final)
		switch {
		case media.KindOf(file.Path) != media.Video:
			entry.Problem = errors.New("selected video is no longer in the workspace index")
		case !file.Confirmed:
			entry.Problem = errors.New("selected video is unconfirmed")
		case input.Stamp.Identity == "" || file.Stamp != input.Stamp:
			entry.Problem = errors.New("selected video has changed")
		case err != nil:
			entry.Problem = err
		default:
			if match := r.Filter.Match(file); match.Status != Matched {
				entry.Problem = fmt.Errorf("input filter: %s %s", match.Status, match.Detail)
			}
		}
		if entry.Problem != nil {
			continue
		}
		target, err := r.Options.target(file)
		if err != nil {
			entry.Problem = err
			continue
		}
		entry.Output, entry.Problem = batch.paths.InspectTarget(target, final)
		batch.reserve(entry.Output)
	}
	for i := range entries {
		entry := &entries[i]
		if entry.Problem != nil {
			continue
		}
		entry.Conflicts = batch.conflicts(entry.Output)
		if len(entry.Conflicts) == 0 {
			entry.Decision = Create
		}
	}
	return entries, batch, nil
}

func validDecision(choice Decision) bool {
	return choice == "" || choice == Skip || choice == Replace || choice == KeepBoth
}
