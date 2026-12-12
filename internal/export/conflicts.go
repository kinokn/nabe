package export

import (
	"errors"
	"fmt"
	"path/filepath"

	"nabe/internal/filesystem"
)

type batchTargets struct {
	paths    filesystem.OutputPaths
	inputs   inputGuards
	reserved targetReservations
	numbered map[string]int
}

func (b *batchTargets) protectInput(sel Selection, final bool) error {
	b.inputs.paths[sel.Path] = true
	if sel.Stamp.Identity != "" {
		b.inputs.identities[sel.Stamp.Identity] = true
	}
	if !final {
		return nil
	}
	current, err := b.paths.Inspect(sel.Path)
	if current.Slot != "" {
		b.inputs.slots[current.Slot] = true
	}
	if current.Stamp.Identity != "" {
		b.inputs.identities[current.Stamp.Identity] = true
	}
	if err != nil || current.Stamp != sel.Stamp {
		return fmt.Errorf("selected video changed or could not be checked: %s", sel.Path)
	}
	return nil
}

type inputGuards struct {
	paths, slots, identities map[string]bool
}

func (g inputGuards) conflicts(path string, output filesystem.OutputPath) bool {
	return g.paths[path] || g.slots[output.Slot] || g.identities[output.Stamp.Identity]
}

type targetReservations struct {
	slots, identities map[string]int
	parents           map[string]bool
}

func (r targetReservations) reserve(output filesystem.OutputPath) {
	if output.Slot == "" {
		return
	}
	r.slots[output.Slot]++
	if output.Stamp.Identity != "" {
		r.identities[output.Stamp.Identity]++
	}
	for _, dir := range output.ParentSlots {
		r.parents[dir] = true
	}
}

func (r targetReservations) conflicts(output filesystem.OutputPath) bool {
	if r.slots[output.Slot] > 1 || r.identities[output.Stamp.Identity] > 1 || r.parents[output.Slot] {
		return true
	}
	for _, dir := range output.ParentSlots {
		if r.slots[dir] != 0 {
			return true
		}
	}
	return false
}

func (b *batchTargets) allocateNumber(path, slot string) (string, filesystem.OutputPath, error) {
	for n := b.numbered[slot] + 1; n > 0; n++ {
		candidate := filepath.Join(filepath.Dir(path), numberedName(filepath.Base(path), n))
		out, err := b.paths.InspectTarget(candidate, true)
		if err != nil && !(out.Exists && errors.Is(err, filesystem.ErrUnsafeOutput)) {
			return "", filesystem.OutputPath{}, fmt.Errorf("cannot use numbered target %s: %w", candidate, err)
		}
		if out.Exists || b.inputs.conflicts(candidate, out) || b.reserved.slots[out.Slot] != 0 || b.reserved.parents[out.Slot] {
			continue
		}
		b.reserved.reserve(out)
		b.numbered[slot] = n
		return candidate, out, nil
	}
	return "", filesystem.OutputPath{}, fmt.Errorf("no available numbered target for %s", path)
}
