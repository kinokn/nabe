package export

import (
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
)

type Workspace struct {
	Directories []string
	Files       []fileindex.File
}

type DanmakuLinks struct {
	Videos, XML []fileindex.File
}

func (d DanmakuLinks) Ambiguous() bool {
	return len(d.Videos) > 0 && len(d.XML) > 0 && (len(d.Videos) > 1 || len(d.XML) > 1)
}

// Associations indexes possible path matches in memory for one workspace
// snapshot. Neither building nor querying it reads files from disk.
type Associations struct {
	files            map[string]fileindex.File
	sourceTargets    map[string][]string
	sources, outputs map[string][]fileindex.File
	danmaku          map[string]DanmakuLinks
}

func NewAssociations(workspace Workspace, template Template) *Associations {
	a := &Associations{
		files: indexedFiles(workspace), sourceTargets: make(map[string][]string),
		sources: make(map[string][]fileindex.File), outputs: make(map[string][]fileindex.File),
	}
	a.danmaku = indexDanmaku(a.files)
	for _, file := range a.files {
		if file.Kind != fileindex.Video {
			continue
		}
		a.outputs[indexPath(file.Path)] = append(a.outputs[indexPath(file.Path)], file)
		if standard, ok := unnumberedPath(file.Path); ok {
			key := indexPath(standard)
			a.outputs[key] = append(a.outputs[key], file)
		}
		name, err := template.Filename(file.Path)
		if err != nil {
			continue // This source cannot generate a valid name with the current template.
		}
		relative, _ := relativeInput(file)
		targets := map[string]struct{}{indexPath(filepath.Join(filepath.Dir(file.Path), name)): {}}
		for _, root := range workspace.Directories {
			targets[indexPath(filepath.Join(root, filepath.Dir(relative), name))] = struct{}{}
			targets[indexPath(filepath.Join(root, name))] = struct{}{}
		}
		for target := range targets {
			a.sources[target] = append(a.sources[target], file)
			a.sourceTargets[file.Path] = append(a.sourceTargets[file.Path], target)
		}
	}
	return a
}

func indexedFiles(workspace Workspace) map[string]fileindex.File {
	roots := make(map[string]bool, len(workspace.Directories))
	for _, root := range workspace.Directories {
		roots[root] = filesystem.ValidateAbsolutePath(root) == nil
	}
	files := make(map[string]fileindex.File, len(workspace.Files))
	for _, file := range workspace.Files {
		if roots[file.Directory] {
			if _, err := relativeInput(file); err == nil {
				files[file.Path] = file
			}
		}
	}
	return files
}

func (a *Associations) PossibleOutputs(source string) []fileindex.File {
	file, ok := a.files[source]
	if !ok || file.Kind != fileindex.Video {
		return nil
	}
	found := make(map[string]fileindex.File)
	for _, key := range a.sourceTargets[source] {
		collectRelated(found, file, a.outputs[key])
	}
	return sortedFiles(found)
}

func (a *Associations) PossibleInputs(output string) []fileindex.File {
	file, ok := a.files[output]
	if !ok || file.Kind != fileindex.Video {
		return nil
	}
	found := make(map[string]fileindex.File)
	collectRelated(found, file, a.sources[indexPath(output)])
	if standard, ok := unnumberedPath(output); ok {
		collectRelated(found, file, a.sources[indexPath(standard)])
	}
	return sortedFiles(found)
}

func collectRelated(found map[string]fileindex.File, file fileindex.File, candidates []fileindex.File) {
	for _, candidate := range candidates {
		if file.Path != candidate.Path &&
			(file.Stamp.Identity == "" || file.Stamp.Identity != candidate.Stamp.Identity) {
			found[candidate.Path] = candidate
		}
	}
}

func sortedFiles(files map[string]fileindex.File) []fileindex.File {
	result := make([]fileindex.File, 0, len(files))
	for _, file := range files {
		result = append(result, file)
	}
	sortFiles(result)
	return result
}

func sortFiles(files []fileindex.File) {
	slices.SortFunc(files, func(a, b fileindex.File) int { return strings.Compare(a.Path, b.Path) })
}

func indexPath(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}

func unnumberedPath(path string) (string, bool) {
	ext := filepath.Ext(path)
	if !strings.EqualFold(ext, ".mp4") {
		return "", false
	}
	base, ok := strings.CutSuffix(stem(filepath.Base(path)), ")")
	if !ok {
		return "", false
	}
	i := strings.LastIndex(base, " (")
	if i < 0 {
		return "", false
	}
	number := base[i+2:]
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 || strconv.Itoa(n) != number {
		return "", false
	}
	return filepath.Join(filepath.Dir(path), base[:i]+ext), true
}

func indexDanmaku(files map[string]fileindex.File) map[string]DanmakuLinks {
	groups := make(map[string]DanmakuLinks)
	for _, file := range files {
		key := indexPath(stem(file.Path))
		group := groups[key]
		switch file.Kind {
		case fileindex.Video:
			group.Videos = append(group.Videos, file)
		case fileindex.XML:
			group.XML = append(group.XML, file)
		default:
			continue
		}
		groups[key] = group
	}
	for _, group := range groups {
		sortFiles(group.Videos)
		sortFiles(group.XML)
	}
	return groups
}

func (a *Associations) Danmaku(path string) DanmakuLinks {
	if file, ok := a.files[path]; ok && (file.Kind == fileindex.Video || file.Kind == fileindex.XML) {
		group := a.danmaku[indexPath(stem(path))]
		return DanmakuLinks{Videos: slices.Clone(group.Videos), XML: slices.Clone(group.XML)}
	}
	return DanmakuLinks{}
}
