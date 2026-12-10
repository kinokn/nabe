package export

import (
	"errors"
	"fmt"
	"path/filepath"

	"nabe/internal/filesystem"
)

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

func allocateNumber(path, slot string, paths *filesystem.OutputPaths, guards inputGuards,
	reserved targetReservations, numbered map[string]int) (string, filesystem.OutputPath, error) {
	for n := numbered[slot] + 1; n > 0; n++ {
		candidate := filepath.Join(filepath.Dir(path), numberedName(filepath.Base(path), n))
		out, err := paths.InspectTarget(candidate, true)
		if err != nil && !(out.Exists && errors.Is(err, filesystem.ErrUnsafeOutput)) {
			return "", filesystem.OutputPath{}, fmt.Errorf("cannot use numbered target %s: %w", candidate, err)
		}
		if out.Exists || guards.conflicts(candidate, out) || reserved.slots[out.Slot] != 0 || reserved.parents[out.Slot] {
			continue
		}
		reserved.reserve(out)
		numbered[slot] = n
		return candidate, out, nil
	}
	return "", filesystem.OutputPath{}, fmt.Errorf("no available numbered target for %s", path)
}
