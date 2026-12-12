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
	files map[string]media.File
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
	files            map[string]media.File
	options          Options
	sources, outputs map[string][]media.File
	danmaku          map[string]DanmakuLinks
}

func NewAssociations(workspace Workspace, options Options) (*Associations, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	a := &Associations{
		files: workspace.files, options: options,
		sources: make(map[string][]media.File), outputs: make(map[string][]media.File),
	}
	a.danmaku = make(map[string]DanmakuLinks)
	for _, file := range slices.SortedFunc(maps.Values(a.files), comparePaths) {
		groupKey := indexPath(stem(file.Path))
		group := a.danmaku[groupKey]
		switch media.KindOf(file.Path) {
		case media.XML:
			group.XML = append(group.XML, file)
			a.danmaku[groupKey] = group
			continue
		case media.Video:
			group.Videos = append(group.Videos, file)
			a.danmaku[groupKey] = group
		default:
			continue
		}
		filename := filepath.Base(file.Path)
		key := indexPath(filename)
		a.outputs[key] = append(a.outputs[key], file)
		if standard := unnumberedName(filename); standard != filename {
			key := indexPath(standard)
			a.outputs[key] = append(a.outputs[key], file)
		}
		name, err := options.filename(file.Path)
		if err != nil {
			continue // This source cannot generate a valid name with the current template.
		}
		key = indexPath(name)
		a.sources[key] = append(a.sources[key], file)
	}
	return a, nil
}

func NewWorkspace(directories []string, entries []media.File) Workspace {
	roots := make(map[string]bool, len(directories))
	for _, root := range directories {
		roots[root] = filesystem.ValidateAbsolutePath(root) == nil
	}
	files := make(map[string]media.File, len(entries))
	for _, file := range entries {
		if roots[file.Directory] {
			if _, err := relativeInput(file); err == nil {
				files[file.Path] = file
			}
		}
	}
	return Workspace{files: files}
}

func (a *Associations) PossibleOutputs(source string) []media.File {
	file, ok := a.files[source]
	if !ok || media.KindOf(file.Path) != media.Video {
		return nil
	}
	name, err := a.options.filename(source)
	if err != nil {
		return nil
	}
	return related(file, a.outputs[indexPath(name)])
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
		slices.SortFunc(sources, comparePaths)
	}
	return related(file, sources)
}

func related(file media.File, candidates []media.File) []media.File {
	var result []media.File
	for _, candidate := range candidates {
		if file.Path != candidate.Path &&
			(file.Stamp.Identity == "" || file.Stamp.Identity != candidate.Stamp.Identity) {
			result = append(result, candidate)
		}
	}
	return result
}

func comparePaths(a, b media.File) int { return strings.Compare(a.Path, b.Path) }

func indexPath(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}

var numberedSuffix = regexp.MustCompile(` \([1-9][0-9]*\)(?i:\.mp4)$`)

func unnumberedName(filename string) string {
	if suffix := numberedSuffix.FindStringIndex(filename); suffix != nil {
		return filename[:suffix[0]] + filepath.Ext(filename)
	}
	return filename
}

func (a *Associations) Danmaku(path string) DanmakuLinks {
	if file, ok := a.files[path]; ok && (media.KindOf(file.Path) == media.Video || media.KindOf(file.Path) == media.XML) {
		group := a.danmaku[indexPath(stem(path))]
		return DanmakuLinks{Videos: slices.Clone(group.Videos), XML: slices.Clone(group.XML)}
	}
	return DanmakuLinks{}
}
