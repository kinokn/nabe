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

type Decisions map[Selection]Choice

type Choice struct {
	Decision Decision
	Target   filesystem.OutputPath // The standard destination when the decision was made.
	XML      *Selection            // nil selects automatically, a zero Selection means video only.
	Omit     []int
}

var (
	ErrAmbiguousXML     = errors.New("choose a danmaku XML or explicitly disable it for this video")
	ErrProbe            = errors.New("probe failed")
	ErrOverwriteChanged = errors.New("overwrite unavailable or target changed since preview")
)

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
	XMLProblem             error
	Estimated              string // Preview only. Output retains the standard path and its conflicts.
}

type Review struct {
	Settings
	Tasks, Skipped []Entry
	Directories    []string
	protected      map[string]filesystem.Stamp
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
		if e.Source.Streams != nil {
			e.Source.Streams = make([]media.Stream, len(e.Streams))
		}
		e.Streams = slices.Clone(e.Streams)
		for j := range e.Streams {
			e.Streams[j].SideData = slices.Clone(e.Streams[j].SideData)
			e.Source.Streams[j] = e.Streams[j].Stream
		}
	}
	return result
}

type Preview struct {
	entries  []Entry
	settings Settings
	filter   workspace.Filter
	selected map[string]filesystem.Stamp
	excluded map[string]bool
	choices  Decisions
}

func (p Preview) Entries() []Entry { return cloneEntries(p.entries) }

type Request struct {
	Workspace Workspace
	Selected  map[string]filesystem.Stamp // Includes XML and excluded files for input protection.
	Excluded  map[string]bool
	Filter    workspace.Filter
	Settings
}

func (r Request) Preview(ctx context.Context, choices Decisions) (Preview, error) {
	for input, choice := range choices {
		if stamp, ok := r.Selected[input.Path]; !ok || stamp != input.Stamp || media.KindOf(input.Path) != media.Video {
			return Preview{}, fmt.Errorf("stale choice for %s", input.Path)
		}
		switch choice.Decision {
		case "", Skip, Replace, KeepBoth:
		default:
			return Preview{}, fmt.Errorf("invalid choice for %s", input.Path)
		}
	}
	entries, err := r.review(ctx, choices, nil)
	if err != nil {
		return Preview{}, err
	}
	saved := maps.Clone(choices)
	for input, c := range saved {
		c.Omit = slices.Clone(c.Omit)
		if c.XML != nil {
			xml := *c.XML
			c.XML = &xml
		}
		saved[input] = c
	}
	return Preview{
		entries: entries, settings: r.Settings, filter: r.Filter,
		selected: maps.Clone(r.Selected), excluded: maps.Clone(r.Excluded), choices: saved,
	}, nil
}

// Finalize rechecks the whole batch using only decisions from this preview.
func (r Request) Finalize(ctx context.Context, preview Preview, ffprobe string) (Plan, error) {
	if preview.settings != r.Settings || !preview.filter.Equal(r.Filter) {
		return Plan{}, errors.New("preview the current export settings before finalizing")
	}
	if !maps.Equal(preview.selected, r.Selected) || !maps.Equal(preview.excluded, r.Excluded) {
		return Plan{}, errors.New("preview the current selection before finalizing")
	}
	entries, err := r.review(ctx, preview.choices, &preview)
	if err != nil {
		return Plan{}, err
	}
	plan := Review{Settings: r.Settings, Directories: r.Workspace.directories, protected: preview.selected}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return Plan{}, err
		}
		if entry.Problem == nil && entry.Decision != Skip {
			entry.Problem = entry.XMLProblem
			if entry.Problem == nil {
				entry.Problem = r.inspectMedia(ctx, &entry, ffprobe, preview.choices[entry.Input].Omit)
			}
		}
		if entry.Problem != nil || entry.Decision == Skip {
			entry.Decision = Skip
			plan.Skipped = append(plan.Skipped, entry)
		} else {
			plan.Tasks = append(plan.Tasks, entry)
		}
	}
	if err := ctx.Err(); err != nil {
		return Plan{}, err
	}
	return Plan{review: &plan}, nil
}

func (e Entry) CanReplace() bool {
	return e.Problem == nil && len(e.Conflicts) == 1 && e.Conflicts[0] == ExistingTarget
}

// Reserve every selected input and standard target before assigning any
// decisions. A skipped selection still protects its paths from other tasks.
func (r Request) review(ctx context.Context, choices Decisions, previous *Preview) ([]Entry, error) {
	if err := r.Settings.Validate(); err != nil {
		return nil, err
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
	entries := make([]Entry, 0, len(r.Selected))
	for _, path := range slices.Sorted(maps.Keys(r.Selected)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := filesystem.ValidateAbsolutePath(path); err != nil {
			return nil, err
		}
		input := Selection{path, r.Selected[path]}
		err := batch.protectInput(input, final)
		if r.Excluded[path] || media.KindOf(path) == media.XML {
			continue
		}
		entries = append(entries, Entry{Input: input, Decision: Skip})
		entry := &entries[len(entries)-1]
		file := r.Workspace.files[path]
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
		target, err := r.Workspace.Target(path, r.Settings)
		if err != nil {
			entry.Problem = err
			continue
		}
		entry.Output, entry.Problem = batch.paths.InspectTarget(target, final)
		batch.reserve(entry.Output)
	}
	for i := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := &entries[i]
		if e.Problem != nil {
			continue
		}
		c := choices[e.Input]
		e.XML, e.XMLProblem = r.chooseXML(e.Input.Path, c.XML)
		e.Conflicts = batch.conflicts(e.Output)
		if len(e.Conflicts) == 0 {
			e.Decision = Create
		}
		if final {
			prior := previous.entries[i]
			if prior.XMLProblem != nil {
				e.XMLProblem = prior.XMLProblem
			}
			if e.XMLProblem == nil && prior.XML != e.XML {
				e.XMLProblem = errors.New("danmaku candidates changed since preview")
			}
			// Refreshing a target cannot revive a rejected approval.
			if prior.Problem != nil {
				e.Problem = prior.Problem
				continue
			}
			if prior.Output.Path != e.Output.Path {
				e.Problem = errors.New("output path changed since preview")
				continue
			}
			// A newly occupied Create target keeps its safe default (Skip).
			c.Decision, c.Target = prior.Decision, prior.Output
		} else if c.Target.Path != "" && c.Target.Path != e.Output.Path {
			// Changing the template or directory discards decisions for the old path.
			continue
		}
		switch c.Decision {
		case Replace:
			if !e.CanReplace() || !e.Output.SameTarget(c.Target) {
				e.Problem = ErrOverwriteChanged
				e.Decision = Skip
			} else {
				e.Decision = Replace
			}
		case Skip:
			if final || len(e.Conflicts) > 0 || c.Target.Path == "" {
				e.Decision = Skip
			}
		case KeepBoth:
			if !final && len(e.Conflicts) == 0 {
				continue
			}
			e.Decision = KeepBoth
			numbered, err := batch.allocateNumber(ctx, e.Output, final)
			if err != nil {
				e.Problem = err
				continue
			}
			if final {
				e.Output = numbered
				e.Conflicts = nil
			} else {
				e.Estimated = numbered.Path
			}
		}
	}
	return entries, ctx.Err()
}

func (r Request) chooseXML(video string, explicit *Selection) (Selection, error) {
	w := r.Workspace
	var choice Selection
	if explicit != nil {
		choice = *explicit
		// Temporarily excluding an explicitly assigned XML means video only.
		// Restoring it can reuse that assignment, never a different candidate.
		if r.Excluded[choice.Path] && r.Selected[choice.Path] == choice.Stamp {
			return Selection{}, nil
		}
	} else {
		for _, path := range w.links.XML[video] {
			stamp, selected := r.Selected[path]
			if !selected || r.Excluded[path] {
				continue
			}
			// A hidden or unselected video still makes ownership ambiguous.
			if choice.Path != "" || len(w.links.Videos[path]) > 1 {
				return Selection{}, ErrAmbiguousXML
			}
			choice = Selection{path, stamp}
		}
	}
	if choice == (Selection{}) {
		return choice, nil
	}
	file := w.files[choice.Path]
	if file.Stamp.Identity == w.files[video].Stamp.Identity {
		return Selection{}, fmt.Errorf("danmaku XML aliases its video: %s", choice.Path)
	}
	if !slices.Contains(w.links.XML[video], choice.Path) || r.Selected[choice.Path] != choice.Stamp ||
		!file.Confirmed || file.Stamp != choice.Stamp || choice.Stamp.Identity == "" || r.Filter.Match(file, w.links).Status != workspace.Matched {
		return Selection{}, fmt.Errorf("unselected, unconfirmed or changed danmaku XML: %s", choice.Path)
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
		return fmt.Errorf("%w %s: %w", ErrProbe, e.Input.Path, err)
	}
	if err := e.CheckInputs(); err != nil {
		return err
	}
	file := r.Workspace.files[e.Input.Path]
	file.Media = &source
	if r.Filter.Match(file, r.Workspace.links).Status != workspace.Matched {
		return fmt.Errorf("probed input no longer matches filter: %s", file.Path)
	}
	e.Streams, err = r.mappings(source, e.XML.Stamp.Size > 0, omit)
	if err == nil {
		e.Source = source
	}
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
