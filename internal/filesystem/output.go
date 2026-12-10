package filesystem

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var ErrUnsafeOutput = errors.New("unsafe output path")

// OutputPath records the observed target and its directory entry. Slot also
// identifies missing targets under aliased directories and on folded filesystems.
type OutputPath struct {
	Slot        string
	ParentSlots []string // Missing directories that the target would require.
	Exists      bool
	Stamp       Stamp // Set when the target is a regular file.
	Mounts      Mounts
}

// OutputPaths memoizes directory observations for a single planning pass.
// Use a fresh value to verify observations made in an earlier pass.
type OutputPaths struct {
	directories  map[string]outputDirectory
	destinations map[string]outputAccess
}

type outputAccess struct {
	mounts   Mounts
	writable bool
}

type outputDirectory struct {
	slot, existing string
	missing        []string
	rules          outputNames
}

type outputNames struct {
	fold     bool
	windows  bool
	maxBytes int
}

func (n outputNames) slot(parent, name string) string {
	if n.fold {
		name = foldOutputName(name)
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
			units++
			if r > 0xffff {
				units++
			}
		}
		if units > 255 {
			return fmt.Errorf("filename exceeds the limit of 255 UTF-16 units: %q", name)
		}
	}
	return nil
}

func (p *OutputPaths) Inspect(path string) (OutputPath, error) {
	if err := ValidateAbsolutePath(path); err != nil {
		return OutputPath{}, fmt.Errorf("%w: %w", ErrUnsafeOutput, err)
	}
	parent, err := p.directory(filepath.Dir(path))
	if err != nil {
		return OutputPath{}, err
	}
	name := filepath.Base(path)
	if err := parent.rules.validate(name); err != nil {
		return OutputPath{}, fmt.Errorf("%w: %w", ErrUnsafeOutput, err)
	}
	out := OutputPath{Slot: parent.rules.slot(parent.slot, name), ParentSlots: parent.missing}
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
func (p *OutputPaths) InspectTarget(path string, write bool) (OutputPath, error) {
	out, err := p.Inspect(path)
	if err != nil || !write && !out.Exists {
		return out, err
	}
	parent := p.directories[filepath.Dir(path)].existing
	observed, cached := p.destinations[parent]
	if !cached {
		observed.mounts, err = InspectMounts(parent)
		if err != nil {
			return out, err
		}
	}
	if write && !observed.writable {
		if err := DirectoryAccess(parent, false); err != nil {
			return out, err
		}
		observed.writable = true
	}
	if p.destinations == nil {
		p.destinations = make(map[string]outputAccess)
	}
	p.destinations[parent] = observed
	out.Mounts = observed.mounts
	return out, nil
}

func (p *OutputPaths) directory(path string) (outputDirectory, error) {
	if saved, ok := p.directories[path]; ok {
		return saved, nil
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
		dir.missing = append(append([]string(nil), parent.missing...), dir.slot)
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
	if p.directories == nil {
		p.directories = make(map[string]outputDirectory)
	}
	p.directories[path] = dir
	return dir, nil
}

func foldOutputName(name string) string {
	// Use a conservative folding key where the underlying implementation can
	// normalize Unicode. OS lookup and fingerprints decide existing occupancy.
	return norm.NFD.String(cases.Fold().String(name))
}
