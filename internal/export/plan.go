package export

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"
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
	Default Decision // Applies to conflicts without an individual decision.
	ByInput map[Selection]Choice
}

type Choice struct {
	Decision Decision
	XML      *Selection // nil selects automatically, a zero Selection disables danmaku.
	Omit     []int      // Indices of extra streams to leave out.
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
	Input                  Selection
	XML                    Selection
	InputMounts, XMLMounts filesystem.Mounts
	Duration               float64
	Streams                []media.Mapping
	Output                 filesystem.OutputPath
	Conflicts              []Conflict
	Decision               Decision
	Problem                error
}

type Review struct {
	Settings
	Tasks, Skipped []Entry
	Directories    []string
}

// Copies of a plan refer to the same private snapshot. Only the serial
// batch runner takes ownership. The caller reviews a separate copy.
type Plan struct{ review *Review }

func (p Plan) Take() (Review, error) {
	if p.review == nil || len(p.review.Tasks) == 0 {
		return Review{}, errors.New("finalize and confirm a fresh plan with executable tasks")
	}
	r := *p.review
	*p.review = Review{}
	return r, nil
}

func (p Plan) Review() Review {
	if p.review == nil {
		return Review{}
	}
	r := *p.review
	r.Tasks = cloneEntries(r.Tasks)
	r.Skipped = cloneEntries(r.Skipped)
	r.Directories = slices.Clone(r.Directories)
	return r
}

func cloneEntries(entries []Entry) []Entry {
	result := slices.Clone(entries)
	for i := range result {
		e := &result[i]
		e.Conflicts = slices.Clone(e.Conflicts)
		e.Output.ParentSlots = slices.Clone(e.Output.ParentSlots)
		e.Streams = slices.Clone(e.Streams)
		for j := range e.Streams {
			e.Streams[j].SideData = slices.Clone(e.Streams[j].SideData)
		}
	}
	return result
}

type Preview struct {
	entries   []Entry
	settings  Settings
	filter    workspace.Filter
	workspace Workspace
}

func (p Preview) Entries() []Entry { return cloneEntries(p.entries) }

type Request struct {
	Workspace Workspace
	Selected  map[string]filesystem.Stamp
	Filter    workspace.Filter
	Settings
}

func (r Request) Preview() (Preview, error) {
	entries, _, err := r.review(nil)
	if err != nil {
		return Preview{}, err
	}
	return Preview{entries: entries, settings: r.Settings, filter: r.Filter, workspace: r.Workspace}, nil
}

// Finalize rechecks the whole batch. Only an overwrite requires approval
// of the very same file and directory entry seen at preview time.
func (r Request) Finalize(ctx context.Context, preview Preview, decisions Decisions, ffprobe string) (Plan, error) {
	if preview.settings != r.Settings || !preview.filter.Equal(r.Filter) {
		return Plan{}, errors.New("preview the current export settings before finalizing")
	}
	if len(preview.entries) != len(r.Selected) {
		return Plan{}, errors.New("preview the current selection before finalizing")
	}
	if !validDecision(decisions.Default) {
		return Plan{}, fmt.Errorf("invalid batch decision %q", decisions.Default)
	}
	for input, choice := range decisions.ByInput {
		if stamp, ok := r.Selected[input.Path]; !ok || stamp != input.Stamp {
			return Plan{}, fmt.Errorf("stale choice for %s", input.Path)
		}
		if !validDecision(choice.Decision) || choice.XML != nil && !r.Danmaku.Enabled {
			return Plan{}, fmt.Errorf("invalid choice for %s", input.Path)
		}
	}
	entries, batch, err := r.review(&preview)
	if err != nil {
		return Plan{}, err
	}
	plan := Review{Settings: r.Settings, Directories: r.Workspace.directories}
	for i, entry := range entries {
		if entry.Problem != nil {
			plan.Skipped = append(plan.Skipped, entry)
			continue
		}
		choice := decisions.ByInput[entry.Input]
		if choice.Decision != "" {
			entry.Decision = choice.Decision
		} else if len(entry.Conflicts) != 0 && decisions.Default != "" {
			entry.Decision = decisions.Default
		}
		switch entry.Decision {
		case Replace:
			previous := preview.entries[i]
			if !entry.CanReplace() || !previous.CanReplace() || !entry.Output.SameTarget(previous.Output) {
				entry.Problem = fmt.Errorf("overwrite unavailable or target changed since preview: %s", entry.Output.Path)
			}
		case KeepBoth:
			entry.Output, entry.Problem = batch.allocateNumber(entry.Output)
			if entry.Problem == nil {
				entry.Conflicts = nil
			}
		}
		if entry.Problem == nil && entry.Decision != Skip {
			if r.Danmaku.Enabled {
				entry.XML, entry.Problem = chooseXML(preview.workspace, r.Workspace, entry.Input.Path, choice.XML)
			}
			if entry.Problem == nil {
				entry.Problem = r.inspectMedia(ctx, &entry, ffprobe, choice.Omit)
			}
			if ctx.Err() != nil {
				return Plan{}, ctx.Err()
			}
		}
		// Even an XML selected for a failed task may be a hard link
		// to another destination.
		if entry.XML.Path != "" {
			batch.inputIDs[entry.XML.Stamp.Identity] = true
		}
		if entry.Problem != nil || entry.Decision == Skip {
			entry.Decision = Skip
			plan.Skipped = append(plan.Skipped, entry)
		} else {
			plan.Tasks = append(plan.Tasks, entry)
		}
	}
	plan.Tasks = slices.DeleteFunc(plan.Tasks, func(e Entry) bool {
		if !batch.isInput(e.Output) {
			return false
		}
		e.Problem = fmt.Errorf("output aliases a batch input: %s", e.Output.Path)
		e.Decision = Skip
		plan.Skipped = append(plan.Skipped, e)
		return true
	})
	return Plan{review: &plan}, nil
}

func (e Entry) CanReplace() bool {
	return e.Problem == nil && len(e.Conflicts) == 1 && e.Conflicts[0] == ExistingTarget
}

// Reserve every selected input and standard target before assigning any
// decisions. A skipped selection still protects its paths from other tasks.
func (r Request) review(previous *Preview) ([]Entry, *batchTargets, error) {
	if err := r.Settings.Validate(); err != nil {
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
		if final && previous.entries[i].Input != input {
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
			if match := r.Filter.Match(file, r.Workspace.links); match.Status != workspace.Matched {
				entry.Problem = fmt.Errorf("input filter: %s %s", match.Status, match.Detail)
			}
		}
		if entry.Problem != nil {
			continue
		}
		target, err := r.target(file)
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

func chooseXML(before, now Workspace, video string, explicit *Selection) (Selection, error) {
	var choice Selection
	if explicit == nil {
		previous, current := before.links.XML[video], now.links.XML[video]
		if len(previous) == 0 && len(current) == 0 {
			return choice, nil
		}
		if len(previous) == 0 || len(current) == 0 {
			return choice, errors.New("danmaku candidates changed since preview")
		}
		if len(previous) > 1 || len(current) > 1 || len(before.links.Videos[previous[0]]) > 1 || len(now.links.Videos[current[0]]) > 1 {
			return choice, errors.New("choose a danmaku XML or explicitly disable it for this video")
		}
		choice = Selection{previous[0], before.files[previous[0]].Stamp}
	} else {
		choice = *explicit
		if choice == (Selection{}) {
			return choice, nil
		}
	}
	for _, w := range []Workspace{before, now} {
		file := w.files[choice.Path]
		if file.Stamp.Identity == w.files[video].Stamp.Identity {
			return Selection{}, fmt.Errorf("danmaku XML aliases its video: %s", choice.Path)
		}
		if !slices.Contains(w.links.XML[video], choice.Path) || !file.Confirmed || file.Stamp != choice.Stamp || file.Stamp.Identity == "" {
			return Selection{}, fmt.Errorf("unconfirmed or changed danmaku XML: %s", choice.Path)
		}
	}
	return choice, nil
}

func (r Request) inspectMedia(ctx context.Context, e *Entry, tool string, omit []int) error {
	var err error
	e.InputMounts, err = filesystem.InspectMounts(e.Input.Path)
	if err != nil {
		return err
	}
	if e.XML.Path != "" {
		e.XMLMounts, err = filesystem.InspectMounts(e.XML.Path)
		if err != nil {
			return err
		}
	}
	if err := e.CheckInputs(); err != nil {
		return err
	}
	source, err := media.ProbeForExport(ctx, tool, e.Input.Path)
	if err != nil {
		return fmt.Errorf("probe %s: %w", e.Input.Path, err)
	}
	if err := e.CheckInputs(); err != nil {
		return err
	}
	file := r.Workspace.files[e.Input.Path]
	file.Media = &source
	if r.Filter.Match(file, r.Workspace.links).Status != workspace.Matched {
		return fmt.Errorf("probed input no longer matches filter: %s", file.Path)
	}
	e.Duration = source.Duration()
	e.Streams, err = r.mappings(source, e.XML.Stamp.Size > 0, omit)
	return err
}

func (e Entry) CheckInputs() error {
	for _, input := range []struct {
		Selection
		mounts filesystem.Mounts
	}{{e.Input, e.InputMounts}, {e.XML, e.XMLMounts}} {
		if input.Path == "" {
			continue
		}
		stamp, err := filesystem.ReadStamp(input.Path)
		if err != nil {
			return err
		}
		mounts, err := filesystem.InspectMounts(input.Path)
		if err != nil {
			return err
		}
		if stamp != input.Stamp || mounts != input.mounts {
			return fmt.Errorf("input or filesystem changed: %s", input.Path)
		}
	}
	return nil
}
