package export

import (
	"maps"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"nabe/internal/filesystem"
	"nabe/internal/media"
)

type Workspace struct {
	danmaku     map[string][]string
	directories []string
	files       map[string]media.File
}

// NewWorkspace keeps only normalized candidates under registered roots.
// Planning and association lookups share this read-only file table.
func NewWorkspace(directories []string, entries []media.File) Workspace {
	roots := make(map[string]bool, len(directories))
	for _, root := range directories {
		roots[root] = filesystem.ValidateAbsolutePath(root) == nil
	}
	files := make(map[string]media.File, len(entries))
	for _, file := range entries {
		if !roots[file.Directory] || media.KindOf(file.Path) == "" || filesystem.ValidateAbsolutePath(file.Path) != nil {
			continue
		}
		relative, err := filepath.Rel(file.Directory, file.Path)
		if err == nil && filepath.IsLocal(relative) && relative != "." && filepath.Join(file.Directory, relative) == file.Path {
			files[file.Path] = file
		}
	}
	groups := make(map[string][]string)
	for _, path := range slices.Sorted(maps.Keys(files)) {
		key := indexPath(stem(path))
		groups[key] = append(groups[key], path)
	}
	return Workspace{files: files, directories: slices.Clone(directories), danmaku: groups}
}

type DanmakuLinks struct {
	Videos, XML []media.File
}

func (d DanmakuLinks) Ambiguous() bool {
	return len(d.Videos) > 0 && len(d.XML) > 0 && (len(d.Videos) > 1 || len(d.XML) > 1)
}

// Associations indexes potential file associations in memory for one workspace
// snapshot. Neither building nor querying it reads files from disk.
type Associations struct {
	Workspace
	settings         Settings
	sources, outputs map[string][]string
}

func NewAssociations(workspace Workspace, settings Settings) (*Associations, error) {
	if err := settings.Validate(); err != nil {
		return nil, err
	}
	a := &Associations{
		Workspace: workspace,
		settings:  settings,
		sources:   make(map[string][]string),
		outputs:   make(map[string][]string),
	}
	for _, path := range slices.Sorted(maps.Keys(a.files)) {
		if media.KindOf(path) != media.Video {
			continue
		}

		filename := filepath.Base(path)
		key := indexPath(filename)
		a.outputs[key] = append(a.outputs[key], path)
		if standard := unnumberedName(filename); standard != filename {
			key = indexPath(standard)
			a.outputs[key] = append(a.outputs[key], path)
		}
		if name, err := settings.filename(path); err == nil {
			key = indexPath(name)
			a.sources[key] = append(a.sources[key], path)
		}
	}
	return a, nil
}

func (a *Associations) PossibleOutputs(source string) []media.File {
	file, ok := a.files[source]
	if !ok || media.KindOf(file.Path) != media.Video {
		return nil
	}
	name, err := a.settings.filename(source)
	if err != nil {
		return nil
	}
	return a.related(file, a.outputs[indexPath(name)])
}

func (a *Associations) PossibleInputs(output string) []media.File {
	file, ok := a.files[output]
	if !ok || media.KindOf(file.Path) != media.Video {
		return nil
	}
	filename := filepath.Base(output)
	sources := a.sources[indexPath(filename)]
	if standard := unnumberedName(filename); standard != filename {
		// Each source generates just one name, so the two groups are disjoint.
		sources = slices.Concat(sources, a.sources[indexPath(standard)])
		slices.Sort(sources)
	}
	return a.related(file, sources)
}

func (a *Associations) related(file media.File, candidates []string) []media.File {
	var result []media.File
	for _, path := range candidates {
		candidate := a.files[path]
		if file.Path != candidate.Path &&
			(file.Stamp.Identity == "" || file.Stamp.Identity != candidate.Stamp.Identity) {
			result = append(result, candidate)
		}
	}
	return result
}

func indexPath(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}

var numberedSuffix = regexp.MustCompile(` \([1-9][0-9]*\)(?i:\.(mp4|mkv))$`)

func unnumberedName(filename string) string {
	if suffix := numberedSuffix.FindStringIndex(filename); suffix != nil {
		return filename[:suffix[0]] + filepath.Ext(filename)
	}
	return filename
}

func (a Workspace) Danmaku(path string) DanmakuLinks {
	var group DanmakuLinks
	if _, ok := a.files[path]; !ok {
		return group
	}
	for _, candidate := range a.danmaku[indexPath(stem(path))] {
		file := a.files[candidate]
		if media.KindOf(candidate) == media.XML {
			group.XML = append(group.XML, file)
		} else {
			group.Videos = append(group.Videos, file)
		}
	}
	return group
}
