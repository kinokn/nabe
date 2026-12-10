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
	Path, Directory string
	Stamp           filesystem.Stamp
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
	Selection
	Match        Match
	StandardPath string
	Standard     Target
	Conflicts    []Conflict
	Allowed      []Decision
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
	Tasks   []Task // Populated only by Finalize.
	options Options
	filter  Filter
}

type Request struct {
	Workspace Workspace
	Selected  []Selection
	Filter    Filter
	Options   Options
}

func (r Request) Preview() (Plan, error) {
	return r.plan(nil, Decisions{})
}

// Finalize observes the current files once. Only Replace uses an earlier
// target observation as approval, and it must still refer to the same file.
func (r Request) Finalize(preview Plan, decisions Decisions) (Plan, error) {
	if preview.options != r.Options || !preview.filter.equal(r.Filter) {
		return Plan{}, fmt.Errorf("preview the current export settings before finalizing")
	}
	return r.plan(&preview, decisions)
}

func (r Request) plan(preview *Plan, decisions Decisions) (Plan, error) {
	template, err := r.Options.compile()
	if err != nil {
		return Plan{}, err
	}
	selected, err := sortedSelections(r.Selected, decisions)
	if err != nil {
		return Plan{}, err
	}
	final := preview != nil
	if final {
		if len(preview.Entries) != len(selected) {
			return Plan{}, fmt.Errorf("preview the current selection before finalizing")
		}
		for i, selection := range selected {
			if selection != preview.Entries[i].Selection {
				return Plan{}, fmt.Errorf("preview the current selection before finalizing: %s", selection.Path)
			}
		}
	}

	plan := Plan{Entries: make([]Entry, len(selected))}
	if !final {
		plan.options, plan.filter = r.Options, r.Filter
	}
	index := indexedFiles(r.Workspace)
	var paths filesystem.OutputPaths
	inputs := inputGuards{make(map[string]bool), make(map[string]bool), make(map[string]bool)}
	reserved := targetReservations{make(map[string]int), make(map[string]int), make(map[string]bool)}
	for i, selection := range selected {
		inputs.paths[selection.Path] = true
		if identity := selection.Stamp.Identity; identity != "" {
			inputs.identities[identity] = true
		}
		file := index[selection.Path]
		entry := &plan.Entries[i]
		entry.Selection, entry.Match = selection, r.Filter.Match(file)
		switch {
		case file.Kind != fileindex.Video:
			entry.Problem = "selected video is no longer in the workspace index"
		case !file.Confirmed:
			entry.Problem = "selected video is unconfirmed"
		case selection.Stamp.Identity == "" || file.Stamp != selection.Stamp:
			entry.Problem = "selected video has changed"
		case entry.Match.Status != Matched:
			entry.Problem = entry.Match.Detail
			if entry.Problem == "" {
				entry.Problem = "selected video does not match the input filter"
			}
		}
		if final {
			// Protect all selected inputs, even if they are skipped or changed.
			observed, err := paths.Inspect(selection.Path)
			if observed.Slot != "" {
				inputs.slots[observed.Slot] = true
			}
			if identity := observed.Stamp.Identity; identity != "" {
				inputs.identities[identity] = true
			}
			if entry.Problem == "" && (err != nil || observed.Stamp != selection.Stamp) {
				entry.Problem = "selected video changed or could not be checked: " + selection.Path
			}
		}
		if entry.Problem != "" {
			continue
		}

		entry.StandardPath, err = r.Options.target(template, file)
		if err != nil {
			entry.Standard.State = Unsafe
			entry.Problem = err.Error()
			continue
		}
		observed, err := paths.InspectTarget(entry.StandardPath, final)
		entry.Standard = Target{observed: observed}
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
		reserved.reserve(observed)
		if err != nil {
			entry.Problem = err.Error()
		}
	}

	numbered := make(map[string]int)
	for i := range plan.Entries {
		entry := &plan.Entries[i]
		outputPath, output := entry.StandardPath, entry.Standard.observed
		entry.Allowed = []Decision{Skip}
		entry.Decision = Skip
		if entry.Problem != "" {
			continue
		}
		if output.Exists {
			entry.Conflicts = append(entry.Conflicts, ExistingTarget)
		}
		if reserved.conflicts(output) {
			entry.Conflicts = append(entry.Conflicts, BatchTarget)
		}
		if inputs.conflicts(outputPath, output) {
			entry.Conflicts = append(entry.Conflicts, InputTarget)
		}
		if len(entry.Conflicts) != 0 {
			if len(entry.Conflicts) == 1 && entry.Conflicts[0] == ExistingTarget {
				entry.Allowed = append(entry.Allowed, Replace)
			}
			entry.Allowed = append(entry.Allowed, KeepBoth)
		}

		choice := decisions.ByInput[entry.Selection]
		if choice == "" && len(entry.Conflicts) > 0 {
			choice = decisions.Default
		}
		switch {
		case choice == Skip:
			continue
		case choice == "" && len(entry.Conflicts) == 0:
			entry.Decision = Create
		case choice == "":
			continue
		case choice == Replace && slices.Contains(entry.Allowed, Replace):
			previous := preview.Entries[i]
			approval := previous.Standard.observed
			if !slices.Contains(previous.Allowed, Replace) || previous.StandardPath != outputPath ||
				approval.Stamp != output.Stamp || approval.Slot != output.Slot || approval.Mounts != output.Mounts {
				entry.Problem = "overwrite target changed since preview: " + outputPath
				continue
			}
			entry.Decision = Replace
		case choice == KeepBoth:
			outputPath, output, err = allocateNumber(outputPath, output.Slot, &paths, inputs, reserved, numbered)
			if err != nil {
				entry.Problem = err.Error()
				continue
			}
			entry.Decision = KeepBoth
		default:
			entry.Problem = fmt.Sprintf("%s is unavailable for this target", choice)
			continue
		}
		if final {
			input := index[entry.Path]
			plan.Tasks = append(plan.Tasks, Task{
				Input:      FileRef{Path: input.Path, Directory: input.Directory, Stamp: input.Stamp},
				OutputPath: outputPath, Output: output, Decision: entry.Decision, Options: r.Options,
			})
		}
	}
	return plan, nil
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
