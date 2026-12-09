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
	directories map[string]outputDirectory
	writable    map[string]Mounts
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

func (p *OutputPaths) Inspect(path string, write bool) (OutputPath, error) {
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
	if write {
		out.Mounts, err = p.checkWritable(parent.existing)
		if err != nil {
			return out, err
		}
	}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return out, nil
	case err != nil:
		return out, outputPathError(err)
	case !info.Mode().IsRegular():
		out.Exists = true
		return out, fmt.Errorf("%w: expected a regular file at %s", ErrUnsafeOutput, path)
	}
	out.Exists = true
	out.Stamp, err = Fingerprint(path, info)
	return out, err
}

func (p *OutputPaths) checkWritable(path string) (Mounts, error) {
	if observed, ok := p.writable[path]; ok {
		return observed, nil
	}
	if err := DirectoryAccess(path, false); err != nil {
		return Mounts{}, err
	}
	mounts, err := InspectMounts(path)
	if err != nil {
		return Mounts{}, err
	}
	if p.writable == nil {
		p.writable = make(map[string]Mounts)
	}
	p.writable[path] = mounts
	return mounts, nil
}

// CheckOutputDirectory checks the nearest existing ancestor of a prospective directory.
func CheckOutputDirectory(path string) error {
	if err := ValidateAbsolutePath(path); err != nil {
		return err
	}
	var paths OutputPaths
	dir, err := paths.directory(path)
	if err != nil {
		return err
	}
	return DirectoryAccess(dir.existing, false)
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

func ReadStamp(path string) (Stamp, error) {
	if err := CheckPath(path); err != nil {
		return Stamp{}, err
	}
	info, err := Regular(path)
	if err != nil {
		return Stamp{}, err
	}
	return Fingerprint(path, info)
}

// CoversDirectory includes existing directory aliases as well as lexical
// descendants. Overlapping ancestors are checked separately at registration.
func CoversDirectory(root, path string) bool {
	if Contains(root, path) {
		return true
	}
	rootInfo, err := os.Stat(root)
	if err == nil && rootInfo.IsDir() {
		for dir := path; ; dir = filepath.Dir(dir) {
			if info, err := os.Stat(dir); err == nil && os.SameFile(rootInfo, info) {
				return true
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	locations := mountedDirectoryLocations([]string{root, path})
	a, b := locations[0], locations[1]
	return a.device != "" && a.device == b.device && Contains(a.path, b.path)
}

func foldOutputName(name string) string {
	// Use a conservative folding key where the underlying implementation can
	// normalize Unicode. OS lookup and fingerprints decide existing occupancy.
	return norm.NFD.String(cases.Fold().String(name))
}
