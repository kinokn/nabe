package export

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"nabe/internal/filesystem"
)

type batchTargets struct {
	paths                filesystem.OutputPaths
	inputs               map[string]filesystem.Stamp
	inputSlots, inputIDs map[string]bool
	slots, identities    map[string]int
	parents              map[string]bool
	numbered             map[string]int
}

func (b *batchTargets) protectInput(sel Selection, final bool) error {
	if sel.Stamp.Identity != "" {
		b.inputIDs[sel.Stamp.Identity] = true
	}
	if !final {
		return nil
	}
	current, err := b.paths.Inspect(sel.Path)
	for _, parent := range current.ParentSlots {
		b.inputSlots[parent] = true
	}
	if current.Slot != "" {
		b.inputSlots[current.Slot] = true
	}
	if current.Stamp.Identity != "" {
		b.inputIDs[current.Stamp.Identity] = true
	}
	if err != nil {
		return fmt.Errorf("check selected video %s: %w", sel.Path, err)
	}
	if current.Stamp != sel.Stamp {
		return fmt.Errorf("selected video changed: %s", sel.Path)
	}
	return nil
}

func (b *batchTargets) isInput(out filesystem.OutputPath) bool {
	_, selected := b.inputs[out.Path]
	return selected || b.inputSlots[out.Slot] || b.inputIDs[out.Stamp.Identity]
}

func (b *batchTargets) reserve(output filesystem.OutputPath) {
	if output.Slot == "" {
		return
	}
	b.slots[output.Slot]++
	if output.Stamp.Identity != "" {
		b.identities[output.Stamp.Identity]++
	}
	for _, dir := range output.ParentSlots {
		b.parents[dir] = true
	}
}

func (b *batchTargets) conflicts(out filesystem.OutputPath) []Conflict {
	var conflicts []Conflict
	if out.Exists {
		conflicts = append(conflicts, ExistingTarget)
	}
	if b.slots[out.Slot] > 1 || b.identities[out.Stamp.Identity] > 1 || b.parents[out.Slot] ||
		slices.ContainsFunc(out.ParentSlots, func(dir string) bool { return b.slots[dir] > 0 }) {
		conflicts = append(conflicts, BatchTarget)
	}
	if b.isInput(out) {
		conflicts = append(conflicts, InputTarget)
	}
	return conflicts
}

func (b *batchTargets) allocateNumber(standard filesystem.OutputPath) (filesystem.OutputPath, error) {
	dir, name := filepath.Split(standard.Path)
	for n := b.numbered[standard.Slot] + 1; n > 0; n++ {
		candidate := filepath.Join(dir, numberedName(name, n))
		out, err := b.paths.InspectTarget(candidate, true)
		if err != nil && !(out.Exists && errors.Is(err, filesystem.ErrUnsafeOutput)) {
			return standard, fmt.Errorf("cannot use numbered target %s: %w", candidate, err)
		}
		if out.Exists || b.isInput(out) || b.slots[out.Slot] != 0 || b.parents[out.Slot] {
			continue
		}
		b.reserve(out)
		b.numbered[standard.Slot] = n
		return out, nil
	}
	return standard, fmt.Errorf("no available numbered target for %s", standard.Path)
}

// CheckTarget checks aliases again without allocating new names. Even a
// skipped input could have moved onto a previously authorized output.
func (r Review) CheckTarget(out filesystem.OutputPath) error {
	paths := make(filesystem.OutputPaths)
	for _, group := range [][]Entry{r.Tasks, r.Skipped} {
		for _, e := range group {
			for _, input := range []Selection{e.Input, e.XML} {
				if input.Path == "" {
					continue
				}
				// Inspect checks each parent once in this pass. Resolve only
				// unsafe paths so a redirected input still protects its referent.
				current, err := paths.Inspect(input.Path)
				if errors.Is(err, filesystem.ErrUnsafeOutput) {
					path, resolveErr := filesystem.ResolvePath(input.Path)
					if resolveErr != nil {
						return resolveErr
					}
					current, err = paths.Inspect(path)
				}
				if err != nil {
					return err
				}
				if current.Path == out.Path || current.Slot == out.Slot ||
					slices.Contains(current.ParentSlots, out.Slot) || slices.Contains(out.ParentSlots, current.Slot) ||
					out.Exists && (current.Stamp.Identity == out.Stamp.Identity || input.Stamp.Identity == out.Stamp.Identity) {
					return fmt.Errorf("destination aliases protected input %s", input.Path)
				}
			}
		}
	}
	for _, e := range r.Tasks {
		if e.Output.Path == out.Path {
			continue
		}
		current, err := paths.Inspect(e.Output.Path)
		if err != nil && !errors.Is(err, filesystem.ErrUnsafeOutput) {
			return err
		}
		if current.Slot == out.Slot || slices.Contains(current.ParentSlots, out.Slot) || out.Exists && current.Stamp.Identity == out.Stamp.Identity {
			return fmt.Errorf("destination conflicts with %s", e.Output.Path)
		}
	}
	return nil
}
