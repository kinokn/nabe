package export

import (
	"errors"
	"fmt"
	"path/filepath"

	"nabe/internal/filesystem"
)

type inputGuards struct {
	paths, slots, identities map[string]string
}

func newInputGuards() inputGuards {
	return inputGuards{make(map[string]string), make(map[string]string), make(map[string]string)}
}

func (g inputGuards) add(input Selection, observed filesystem.OutputPath) {
	protect(g.paths, input.Path, input.Path)
	protect(g.slots, observed.Slot, input.Path)
	protect(g.identities, input.Stamp.Identity, input.Path)
	protect(g.identities, observed.Stamp.Identity, input.Path)
}

func protect(entries map[string]string, key, owner string) {
	if key == "" {
		return
	}
	if previous, ok := entries[key]; ok && previous != owner {
		owner = "" // More than one input depends on it.
	}
	entries[key] = owner
}

func (g inputGuards) conflicts(path string, output filesystem.OutputPath, input string) (self, other bool) {
	owners := [3]string{}
	var found [3]bool
	owners[0], found[0] = g.paths[path]
	owners[1], found[1] = g.slots[output.Slot]
	owners[2], found[2] = g.identities[output.Stamp.Identity]
	for i, ok := range found {
		if ok && owners[i] == input {
			self = true
		} else if ok {
			other = true
		}
	}
	return self, other
}

type targetReservations struct {
	slots, parents, identities map[string]int
}

func reserveTargets(entries []Entry, decisions map[Selection]Decision) (all, active targetReservations) {
	all = targetReservations{make(map[string]int), make(map[string]int), make(map[string]int)}
	active = targetReservations{make(map[string]int), make(map[string]int), make(map[string]int)}
	for _, entry := range entries {
		all.reserve(entry.Standard.observed)
		if entry.Problem == "" && decisions[entry.Selection] != Skip {
			active.reserve(entry.Standard.observed)
		}
	}
	return all, active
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
		r.parents[dir]++
	}
}

func (r targetReservations) conflicts(output filesystem.OutputPath) bool {
	if r.slots[output.Slot] > 1 || r.identities[output.Stamp.Identity] > 1 || r.parents[output.Slot] != 0 {
		return true
	}
	for _, dir := range output.ParentSlots {
		if r.slots[dir] != 0 {
			return true
		}
	}
	return false
}

func targetConflicts(entry Entry, active targetReservations, guards inputGuards) []Conflict {
	var result []Conflict
	switch entry.Standard.State {
	case Unsafe:
		result = append(result, UnsafeTarget)
	case Unknown:
		result = append(result, UnknownTarget)
	case Regular:
		result = append(result, ExistingTarget)
	}
	if active.conflicts(entry.Standard.observed) {
		result = append(result, BatchTarget)
	}
	self, other := guards.conflicts(entry.StandardPath, entry.Standard.observed, entry.Selection.Path)
	if self {
		result = append(result, SameInput)
	}
	if other {
		result = append(result, OtherInput)
	}
	return result
}

func allowedDecisions(entry Entry) []Decision {
	allowed := []Decision{Skip}
	if entry.Problem != "" || len(entry.Conflicts) == 0 {
		return allowed
	}
	if entry.Standard.State == Regular && len(entry.Conflicts) == 1 {
		allowed = append(allowed, Replace)
	}
	if entry.Standard.State == Missing || entry.Standard.State == Regular {
		allowed = append(allowed, KeepBoth)
	}
	return allowed
}

func allocateNumber(path, slot string, paths *filesystem.OutputPaths, guards inputGuards,
	reserved targetReservations, numbered map[string]int) (string, filesystem.OutputPath, error) {
	for n := numbered[slot] + 1; n > 0; n++ {
		candidate := filepath.Join(filepath.Dir(path), numberedName(filepath.Base(path), n))
		out, err := paths.Inspect(candidate, true)
		if err != nil && !(out.Exists && errors.Is(err, filesystem.ErrUnsafeOutput)) {
			return "", filesystem.OutputPath{}, fmt.Errorf("cannot use numbered target %s: %w", candidate, err)
		}
		self, other := guards.conflicts(candidate, out, "")
		if out.Exists || self || other || reserved.slots[out.Slot] != 0 || reserved.parents[out.Slot] != 0 {
			continue
		}
		reserved.reserve(out)
		numbered[slot] = n
		return candidate, out, nil
	}
	return "", filesystem.OutputPath{}, fmt.Errorf("no available numbered target for %s", path)
}
