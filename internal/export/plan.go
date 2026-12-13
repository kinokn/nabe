package export

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync/atomic"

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
	// A zero Selection explicitly disables danmaku for this input.
	XML     map[Selection]Selection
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
	Input                  Selection
	XML                    Selection
	InputMounts, XMLMounts filesystem.Mounts
	Source                 media.Info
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

// The reviewed snapshot is private. Even copies of a plan share one use.
type Plan struct {
	review Review
	used   *atomic.Bool
}

type Confirmed struct{ plan Plan }

func (p Plan) Confirm() Confirmed { return Confirmed{plan: p} }

func (c Confirmed) Take() (Review, error) {
	p := c.plan
	if p.used == nil || !p.used.CompareAndSwap(false, true) {
		return Review{}, errors.New("finalize and confirm a fresh plan")
	}
	return p.Review(), nil
}

func (p Plan) Review() Review {
	r := p.review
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
		e.Source.Chapters = slices.Clone(e.Source.Chapters)
		e.Source.Streams = slices.Clone(e.Source.Streams)
		for j := range e.Source.Streams {
			stream := &e.Source.Streams[j]
			stream.Disposition = maps.Clone(stream.Disposition)
			stream.SideData = slices.Clone(stream.SideData)
		}
	}
	return result
}

type Preview struct {
	entries   []Entry
	settings  Settings
	filter    Filter
	workspace Workspace
}

func (p Preview) Entries() []Entry { return cloneEntries(p.entries) }

type Request struct {
	Workspace Workspace
	Selected  map[string]filesystem.Stamp
	Filter    Filter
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
	if preview.settings != r.Settings || !preview.filter.equal(r.Filter) {
		return Plan{}, errors.New("preview the current export settings before finalizing")
	}
	if len(preview.entries) != len(r.Selected) {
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
	for input := range decisions.XML {
		if stamp, ok := r.Selected[input.Path]; !ok || stamp != input.Stamp || !r.Danmaku.Enabled {
			return Plan{}, fmt.Errorf("invalid XML choice for %s", input.Path)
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
		if choice := decisions.ByInput[entry.Input]; choice != "" {
			entry.Decision = choice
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
				choice, explicit := decisions.XML[entry.Input]
				entry.XML, entry.Problem = chooseXML(preview.workspace.Danmaku(entry.Input.Path), r.Workspace.Danmaku(entry.Input.Path), choice, explicit)
			}
			if entry.Problem == nil {
				entry.Problem = r.inspectMedia(ctx, &entry, ffprobe)
			}
			if ctx.Err() != nil {
				return Plan{}, ctx.Err()
			}
		}
		if entry.Problem != nil || entry.Decision == Skip {
			entry.Decision = Skip
			plan.Skipped = append(plan.Skipped, entry)
		} else {
			plan.Tasks = append(plan.Tasks, entry)
		}
	}
	// XML is selected after conflict resolution. A target may be a hard
	// link to another task's XML even though its suffix is different.
	for _, entry := range plan.Tasks {
		if entry.XML.Path != "" {
			batch.inputIDs[entry.XML.Stamp.Identity] = true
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
	return Plan{review: plan, used: new(atomic.Bool)}, nil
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
			if match := r.Filter.Match(file); match.Status != Matched {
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

func chooseXML(before, now DanmakuLinks, choice Selection, explicit bool) (Selection, error) {
	if !explicit {
		if before.Ambiguous() || now.Ambiguous() {
			return Selection{}, errors.New("choose a danmaku XML or explicitly disable it for this video")
		}
		if len(before.XML) == 0 && len(now.XML) == 0 {
			return Selection{}, nil
		}
		if len(before.XML) != 1 || len(now.XML) != 1 {
			return Selection{}, errors.New("danmaku candidates changed since preview")
		}
		choice = Selection{before.XML[0].Path, before.XML[0].Stamp}
	} else if choice == (Selection{}) {
		return choice, nil
	}
	for _, group := range []DanmakuLinks{before, now} {
		if !slices.ContainsFunc(group.XML, func(f media.File) bool {
			return f.Confirmed && f.Path == choice.Path && f.Stamp == choice.Stamp && f.Stamp.Identity != ""
		}) {
			return Selection{}, fmt.Errorf("unconfirmed or changed danmaku XML: %s", choice.Path)
		}
	}
	return choice, nil
}

func (r Request) inspectMedia(ctx context.Context, e *Entry, tool string) error {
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
	e.Source, err = media.ProbeForExport(ctx, tool, e.Input.Path)
	if err != nil {
		return fmt.Errorf("probe %s: %w", e.Input.Path, err)
	}
	if err := e.CheckInputs(); err != nil {
		return err
	}
	file := r.Workspace.files[e.Input.Path]
	file.Media = &e.Source
	if r.Filter.Match(file).Status != Matched {
		return fmt.Errorf("probed input no longer matches filter: %s", file.Path)
	}
	e.Streams, err = r.mappings(e.Source, e.XML.Stamp.Size > 0)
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
