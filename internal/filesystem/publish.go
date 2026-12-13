package filesystem

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// CreatedDirectories binds a missing directory slot in the plan to the
// directory created by this batch. Other writers cannot supply a parent.
type CreatedDirectories map[string]string

func (created CreatedDirectories) Prepare(out OutputPath) (OutputPath, error) {
	if len(out.ParentSlots) == 0 {
		return out, out.Check()
	}
	anchor := filepath.Dir(out.Path)
	missing := make([]string, len(out.ParentSlots))
	for i := len(missing) - 1; i >= 0; i-- {
		missing[i] = anchor
		anchor = filepath.Dir(anchor)
	}
	mounts, err := InspectMounts(anchor)
	if err != nil {
		return out, err
	}
	if mounts != out.Mounts {
		return out, fmt.Errorf("output mount changed: %s", anchor)
	}
	for i, path := range missing {
		parent := filepath.Dir(path)
		dir, err := make(OutputPaths).directory(parent)
		if err != nil {
			return out, err
		}
		slot := out.ParentSlots[i]
		if i == 0 && dir.rules.slot(dir.slot, filepath.Base(path)) != slot || i > 0 && dir.slot != created[out.ParentSlots[i-1]] {
			return out, fmt.Errorf("output ancestor changed: %s", parent)
		}
		if created[slot] == "" {
			if err := os.Mkdir(path, 0700); err != nil {
				return out, err
			}
		}
		current, err := make(OutputPaths).directory(path)
		if err != nil {
			return out, err
		}
		if current.existing != path || created[slot] != "" && created[slot] != current.slot {
			return out, fmt.Errorf("output directory changed: %s", path)
		}
		created[slot] = current.slot
	}
	current, err := make(OutputPaths).InspectTarget(out.Path, true)
	if err != nil {
		return out, err
	}
	latest, err := InspectMounts(anchor)
	if err != nil {
		return out, err
	}
	if mounts != latest || current.Exists || len(current.ParentSlots) != 0 {
		return out, fmt.Errorf("output changed: %s", out.Path)
	}
	parent, err := make(OutputPaths).directory(filepath.Dir(out.Path))
	if err != nil {
		return out, err
	}
	if parent.slot != created[out.ParentSlots[len(missing)-1]] || current.Slot != parent.rules.slot(parent.slot, filepath.Base(out.Path)) {
		return out, fmt.Errorf("output parent changed: %s", out.Path)
	}
	return current, nil
}

// Check uses a fresh observation, including directory identity and mount.
func (out OutputPath) Check() error {
	current, err := make(OutputPaths).InspectTarget(out.Path, true)
	if err != nil {
		return err
	}
	if out.Exists && out.SameTarget(current) || !out.Exists && !current.Exists && current.Slot == out.Slot && current.Mounts == out.Mounts && len(current.ParentSlots) == 0 {
		return nil
	}
	return fmt.Errorf("output or directory changed: %s", out.Path)
}

// Publish is the commit point. Once the OS move starts, report its outcome
// even if cancellation arrives. Rename cannot compare-and-swap a file version.
func (out OutputPath) Publish(ctx context.Context, path string, verified Stamp) error {
	if filepath.Dir(path) != filepath.Dir(out.Path) || verified.Size <= 0 {
		return fmt.Errorf("invalid staging file: %s", path)
	}
	if err := out.Check(); err != nil {
		return err
	}
	stamp, err := ReadStamp(path)
	if err != nil {
		return err
	}
	if stamp != verified {
		return fmt.Errorf("%w: %s", ErrFileChanged, path)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if out.Exists {
		return os.Rename(path, out.Path)
	}
	return publishNew(path, out.Path, verified, out.Mounts)
}

// RemoveStage never follows a changed path. After the writer closes a
// replacement may reuse the inode, so also compare the verified version.
// A successful hard-link publication changes ctime but keeps both names.
func (out OutputPath) RemoveStage(path string, original os.FileInfo, verified Stamp) error {
	if err := CheckPath(path); err != nil {
		return err
	}
	current, err := Regular(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !os.SameFile(original, current) {
		return ErrFileChanged
	}
	if verified.Identity != "" {
		stamp, err := Fingerprint(path, current)
		if err != nil {
			return err
		}
		if stamp != verified {
			final, err := Regular(out.Path)
			if err != nil || !os.SameFile(current, final) {
				return ErrFileChanged
			}
		}
	}
	return os.Remove(path)
}
