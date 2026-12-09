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

func reference(file fileindex.File) FileRef {
	return FileRef{Path: file.Path, Directory: file.Directory, Stamp: file.Stamp}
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
	Missing     TargetState = "missing"
	Regular     TargetState = "regular_file"
	Unsafe      TargetState = "unsafe"
	Unknown     TargetState = "unknown"
	Uninspected TargetState = ""
)

type Conflict string

const (
	ExistingTarget Conflict = "existing_target"
	BatchTarget    Conflict = "batch_target"
	SameInput      Conflict = "same_input"
	OtherInput     Conflict = "other_input"
	UnsafeTarget   Conflict = "unsafe_target"
	UnknownTarget  Conflict = "unknown_target"
)

type Target struct {
	State  TargetState
	Slot   string // Directory entry identity, even when the target is missing.
	Stamp  filesystem.Stamp
	Mounts filesystem.Mounts
}

type Entry struct {
	Selection
	Input, Danmaku FileRef // Danmaku.Path is empty when there is no confirmed unique XML.
	DanmakuNote    string
	Match          Match
	StandardPath   string
	Standard       Target
	OutputPath     string
	Output         Target
	Conflicts      []Conflict
	Allowed        []Decision
	Decision       Decision
	Problem        string
}

type Task struct {
	Input, Danmaku           FileRef
	StandardPath, OutputPath string
	Standard, Output         Target
	Decision                 Decision
	Options                  Options
}

type Registration struct {
	Directory string
	Add       bool
	Covered   bool
	Problem   string
}

type Plan struct {
	Entries      []Entry
	Tasks        []Task // Populated only by Finalize.
	Registration Registration
	options      Options
	filter       Filter
	observations map[Selection]filesystem.OutputPath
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

// Finalize rechecks the reviewed standard targets before applying decisions.
// Replacements always refer to the exact regular file the preview observed.
func (r Request) Finalize(preview Plan, decisions Decisions) (Plan, error) {
	if preview.observations == nil || preview.options != r.Options || !preview.filter.equal(r.Filter) {
		return Plan{}, fmt.Errorf("preview the current export settings before finalizing")
	}
	return r.plan(&preview, decisions)
}

type plannedEntry struct {
	Entry
	standard, output filesystem.OutputPath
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
	reviewed := make(map[Selection]Entry)
	if preview != nil {
		for _, entry := range preview.Entries {
			reviewed[entry.Selection] = entry
		}
		if len(reviewed) != len(selected) {
			return Plan{}, fmt.Errorf("preview the current selection before finalizing")
		}
		for _, selection := range selected {
			if _, ok := reviewed[selection]; !ok {
				return Plan{}, fmt.Errorf("preview the current selection before finalizing: %s", selection.Path)
			}
		}
	}
	plan := Plan{options: r.Options, filter: r.Filter, observations: make(map[Selection]filesystem.OutputPath)}
	plan.Registration = registration(r.Options.Settings, r.Workspace.Directories)

	index := indexedFiles(r.Workspace)
	danmaku := indexDanmaku(index)
	entries := make([]plannedEntry, len(selected))
	var paths filesystem.OutputPaths
	guards := newInputGuards()
	for i, selection := range selected {
		input, err := paths.Inspect(selection.Path, false)
		guards.add(selection.Path, selection.Path, selection.Stamp, input)
		file := index[selection.Path]
		entry := &entries[i]
		entry.Selection = selection
		entry.Match = r.Filter.Match(file)
		switch {
		case file.Kind != fileindex.Video:
			entry.Problem = "selected video is no longer in the workspace index"
		case !file.Confirmed:
			entry.Problem = "selected video is unconfirmed"
		case selection.Stamp.Identity == "" || file.Stamp != selection.Stamp:
			entry.Problem = "selected video has changed"
		case err != nil:
			entry.Problem = err.Error()
		case input.Stamp != selection.Stamp:
			entry.Problem = "selected video has changed on disk"
		case entry.Match.Status != Matched:
			entry.Problem = entry.Match.Detail
			if entry.Problem == "" {
				entry.Problem = "selected video does not match the input filter"
			}
		default:
			entry.Input = reference(file)
		}
		if entry.Problem != "" {
			continue
		}

		group := danmaku[indexPath(stem(file.Path))]
		switch {
		case group.Ambiguous():
			entry.DanmakuNote = "ambiguous XML association"
		case len(group.XML) == 1 && !group.XML[0].Confirmed:
			entry.DanmakuNote = "associated XML is unconfirmed"
		case len(group.XML) == 1:
			xml := group.XML[0]
			observed, err := paths.Inspect(xml.Path, false)
			guards.add(xml.Path, file.Path, xml.Stamp, observed)
			if err != nil || xml.Stamp.Identity == "" || observed.Stamp != xml.Stamp {
				entry.Problem = "associated XML changed or could not be checked: " + xml.Path
				continue
			}
			entry.Danmaku = reference(xml)
		}
		entry.StandardPath, err = r.Options.target(template, file)
		if err != nil {
			entry.Standard.State = Unsafe
			entry.Problem = err.Error()
		} else {
			entry.standard, err = paths.Inspect(entry.StandardPath, true)
			entry.Standard = describeTarget(entry.standard, err)
			if err != nil {
				entry.Problem = err.Error()
			}
		}
		plan.observations[selection] = entry.standard
		if previous, ok := reviewed[selection]; ok && entry.Problem == "" {
			if previous.Problem != "" || previous.Standard != entry.Standard || previous.StandardPath != entry.StandardPath ||
				previous.Input != entry.Input || previous.Danmaku != entry.Danmaku ||
				!sameOutput(preview.observations[selection], entry.standard) {
				entry.Problem = "input association or standard target changed since preview"
			}
		}
	}

	standard, active := reserveTargets(entries, decisions.ByInput)
	numbered := make(map[string]int)
	for i := range entries {
		entry := &entries[i]
		entry.Conflicts = targetConflicts(*entry, active, guards)
		entry.Allowed = allowedDecisions(*entry)
		choice := decisions.ByInput[entry.Selection]
		if choice == "" && len(entry.Conflicts) > 0 {
			choice = decisions.Default
		}
		switch {
		case choice == Skip || entry.Problem != "":
			entry.Decision = Skip
		case choice == "" && len(entry.Conflicts) == 0:
			entry.use(Create, entry.StandardPath, entry.standard)
		case choice == "":
			entry.Decision = Skip
		case choice == KeepBoth && (slices.Contains(entry.Allowed, KeepBoth) ||
			len(entry.Conflicts) == 0 && slices.Contains(reviewed[entry.Selection].Allowed, KeepBoth)):
			if path, output, err := allocateNumber(entry.StandardPath, entry.standard.Slot, &paths, guards, standard, numbered); err != nil {
				entry.Decision, entry.Problem = Skip, err.Error()
			} else {
				entry.use(KeepBoth, path, output)
			}
		case choice == Replace && slices.Contains(entry.Allowed, Replace):
			entry.use(Replace, entry.StandardPath, entry.standard)
		default:
			entry.Decision, entry.Problem = Skip, fmt.Sprintf("%s is unavailable for this target", choice)
		}
	}

	var verification filesystem.OutputPaths
	for i := range entries {
		entry := &entries[i]
		if entry.OutputPath != "" {
			if err := verifyEntry(*entry, &verification); err != nil {
				entry.Decision, entry.Problem = Skip, err.Error()
				entry.OutputPath, entry.Output = "", Target{}
			} else if preview != nil {
				plan.Tasks = append(plan.Tasks, Task{
					Input: entry.Input, Danmaku: entry.Danmaku, Decision: entry.Decision, Options: r.Options,
					StandardPath: entry.StandardPath, OutputPath: entry.OutputPath,
					Standard: entry.Standard, Output: entry.Output,
				})
			}
		}
		plan.Entries = append(plan.Entries, entry.Entry)
	}
	return plan, nil
}

func (e *plannedEntry) use(choice Decision, path string, output filesystem.OutputPath) {
	e.Decision, e.OutputPath, e.output = choice, path, output
	e.Output = describeTarget(output, nil)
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

func describeTarget(path filesystem.OutputPath, err error) Target {
	switch {
	case errors.Is(err, filesystem.ErrUnsafeOutput):
		return Target{State: Unsafe}
	case err != nil:
		return Target{State: Unknown}
	case path.Exists:
		return Target{State: Regular, Slot: path.Slot, Stamp: path.Stamp, Mounts: path.Mounts}
	default:
		return Target{State: Missing, Slot: path.Slot, Mounts: path.Mounts}
	}
}

func sameOutput(a, b filesystem.OutputPath) bool {
	return a.Slot == b.Slot && a.Exists == b.Exists && a.Stamp == b.Stamp && a.Mounts == b.Mounts &&
		slices.Equal(a.ParentSlots, b.ParentSlots)
}

func verifyEntry(entry plannedEntry, paths *filesystem.OutputPaths) error {
	for _, ref := range []FileRef{entry.Input, entry.Danmaku} {
		if ref.Path != "" {
			observed, err := paths.Inspect(ref.Path, false)
			if err != nil || observed.Stamp != ref.Stamp {
				return fmt.Errorf("input changed or could not be checked during planning: %s", ref.Path)
			}
		}
	}
	if entry.OutputPath != entry.StandardPath {
		standard, err := paths.Inspect(entry.StandardPath, true)
		if err != nil || !sameOutput(entry.standard, standard) {
			return fmt.Errorf("standard target changed or could not be checked during planning: %s", entry.StandardPath)
		}
	}
	observed, err := paths.Inspect(entry.OutputPath, true)
	if err != nil {
		return err
	}
	if !sameOutput(entry.output, observed) {
		return fmt.Errorf("target changed during planning: %s", entry.OutputPath)
	}
	return nil
}

func registration(settings Settings, roots []string) Registration {
	result := Registration{Directory: settings.Directory}
	if settings.Directory == "" {
		return result
	}
	for _, root := range roots {
		if filesystem.CoversDirectory(root, settings.Directory) {
			result.Covered = true
			return result
		}
	}
	if !settings.AddToWorkspace {
		return result
	}
	if err := filesystem.CheckDistinctDirectories(append(slices.Clone(roots), settings.Directory)); err != nil {
		result.Problem = err.Error()
		return result
	}
	if err := filesystem.CheckOutputDirectory(settings.Directory); err != nil {
		result.Problem = err.Error()
		return result
	}
	result.Add = true
	return result
}
