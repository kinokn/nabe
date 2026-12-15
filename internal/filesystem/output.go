package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf16"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var ErrUnsafeOutput = errors.New("unsafe output path")

// OutputPath records the observed target and its directory entry. Slot also
// identifies missing targets under aliased directories and on folded filesystems.
type OutputPath struct {
	Path        string
	Slot        string
	ParentSlots []string // Missing directories that the target would require.
	Exists      bool
	Stamp       Stamp // Set when the target is a regular file.
	Mounts      Mounts
}

// SameTarget binds overwrite approval to both the file and its location.
func (o OutputPath) SameTarget(other OutputPath) bool {
	return o.Exists && other.Exists && o.Path == other.Path && o.Slot == other.Slot &&
		o.Stamp == other.Stamp && o.Mounts == other.Mounts
}

// OutputPaths memoizes directory observations for a single planning pass.
// Use a fresh value to verify observations made in an earlier pass.
type OutputPaths map[string]*outputDirectory

// DirectoryID ignores changes to the contents of an output directory.
type DirectoryID struct {
	slot   string
	mounts Mounts
}

func ReadDirectoryID(path string) (DirectoryID, error) {
	dir, err := make(OutputPaths).directory(path)
	if err != nil {
		return DirectoryID{}, err
	}
	if dir.existing != path {
		return DirectoryID{}, fmt.Errorf("missing output directory: %s", path)
	}
	mounts, err := InspectMounts(path)
	return DirectoryID{dir.slot, mounts}, err
}

type outputDirectory struct {
	slot, existing string
	missing        []string
	rules          outputNames
	mounts         Mounts
	writable       bool
}

type outputNames struct {
	fold     bool
	windows  bool
	maxBytes int
}

func (n outputNames) slot(parent, name string) string {
	if n.fold {
		// Reserve normalized variants conservatively on folding filesystems.
		name = norm.NFD.String(cases.Fold().String(name))
	}
	return parent + "/" + name
}

func (n outputNames) validate(name string) error {
	if n.maxBytes > 0 && len(name) > n.maxBytes {
		return fmt.Errorf("filename exceeds the limit of %d bytes: %q", n.maxBytes, name)
	}
	if n.windows {
		if err := ValidateFilename(name); err != nil {
			return err
		}
		// Count UTF-16 units without allocating an encoded copy of the name.
		units := 0
		for _, r := range name {
			units += utf16.RuneLen(r)
		}
		if units > 255 {
			return fmt.Errorf("filename exceeds the limit of 255 UTF-16 units: %q", name)
		}
	}
	return nil
}

func (p OutputPaths) Inspect(path string) (OutputPath, error) {
	out := OutputPath{Path: path}
	if err := ValidateAbsolutePath(path); err != nil {
		return out, fmt.Errorf("%w: %w", ErrUnsafeOutput, err)
	}
	parent, err := p.directory(filepath.Dir(path))
	if err != nil {
		return out, err
	}
	name := filepath.Base(path)
	if err := parent.rules.validate(name); err != nil {
		return out, fmt.Errorf("%w: %w", ErrUnsafeOutput, err)
	}
	out.Slot = parent.rules.slot(parent.slot, name)
	out.ParentSlots = parent.missing
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return out, nil
	case err != nil:
		return out, outputPathError(err)
	case len(out.ParentSlots) != 0:
		return out, fmt.Errorf("directory appeared during planning: %s", filepath.Dir(path))
	case !info.Mode().IsRegular():
		out.Exists = true
		return out, fmt.Errorf("%w: expected a regular file at %s", ErrUnsafeOutput, path)
	}
	out.Exists = true
	out.Stamp, err = Fingerprint(path, info)
	return out, err
}

// InspectTarget adds evidence for destinations. Preview captures the mount of
// an existing target so later overwrite approval cannot cross a remount.
func (p OutputPaths) InspectTarget(path string, write bool) (OutputPath, error) {
	out, err := p.Inspect(path)
	if err != nil || !write && !out.Exists {
		return out, err
	}
	// Missing parents share the access check of their nearest existing ancestor.
	parent := p[filepath.Dir(path)]
	dir := p[parent.existing]
	if dir.mounts == (Mounts{}) {
		dir.mounts, err = InspectMounts(dir.existing)
		if err != nil {
			return out, err
		}
	}
	if write && !dir.writable {
		if err := DirectoryAccess(dir.existing, false); err != nil {
			return out, err
		}
		dir.writable = true
	}
	out.Mounts = dir.mounts
	return out, nil
}

func (p OutputPaths) directory(path string) (outputDirectory, error) {
	if saved, ok := p[path]; ok {
		return *saved, nil
	}
	var parent outputDirectory
	root := filepath.Dir(path) == path
	if !root {
		var err error
		parent, err = p.directory(filepath.Dir(path))
		if err != nil {
			return outputDirectory{}, err
		}
		if err := parent.rules.validate(filepath.Base(path)); err != nil {
			return outputDirectory{}, fmt.Errorf("%w: %w", ErrUnsafeOutput, err)
		}
	}
	info, err := os.Lstat(path)
	var dir outputDirectory
	switch {
	case !root && errors.Is(err, fs.ErrNotExist):
		dir = parent
		dir.slot = parent.rules.slot(parent.slot, filepath.Base(path))
		dir.missing = append(slices.Clip(parent.missing), dir.slot)
	case err != nil:
		return dir, outputPathError(err)
	case !info.IsDir() || info.Mode()&os.ModeSymlink != 0:
		return dir, fmt.Errorf("%w: expected a directory at %s", ErrUnsafeOutput, path)
	default:
		// If a missing parent appeared mid-pass, its case and identity were
		// never inspected. Restart with a fresh directory observation.
		if len(parent.missing) != 0 {
			return dir, fmt.Errorf("directory changed during planning: %s", path)
		}
		dir.existing = path
		dir.slot, dir.rules, err = inspectOutputDirectory(path, info)
		if err != nil {
			return dir, err
		}
	}
	p[path] = &dir
	return dir, nil
}
