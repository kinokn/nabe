package workspace

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"nabe/internal/filesystem"
	"nabe/internal/media"
)

// Overrides maps an XML or output path to its video. An empty target blocks
// automatic matching even if the old candidate disappears and returns.
type Overrides map[string]string

func (o Overrides) Validate() error {
	for path, target := range o {
		if filesystem.ValidateAbsolutePath(path) != nil || media.KindOf(path) == "" ||
			target != "" && (filesystem.ValidateAbsolutePath(target) != nil || media.KindOf(target) != media.Video || path == target) {
			return fmt.Errorf("links: invalid association %q → %q", path, target)
		}
	}
	return nil
}

type Links struct {
	Inputs, Outputs map[string][]string
	Videos, XML     map[string][]string
}

// Associate uses every indexed path. Only direct edges have meaning, including
// when a naming template produces multiple sources or cycles.
func Associate(files map[string]media.File, overrides Overrides, filename func(string) (string, error)) Links {
	links := Links{make(map[string][]string), make(map[string][]string), make(map[string][]string), make(map[string][]string)}
	paths := slices.Sorted(maps.Keys(files))
	videos, sources := make(map[string][]string), make(map[string][]string)
	for _, path := range paths {
		if media.KindOf(path) != media.Video {
			continue
		}
		key := StemKey(path)
		videos[key] = append(videos[key], path)
		if name, err := filename(path); err == nil {
			key = indexPath(name)
			sources[key] = append(sources[key], path)
		}
	}
	for _, path := range paths {
		target, manual := overrides[path]
		var candidates []string
		xml := media.KindOf(path) == media.XML
		switch {
		case manual:
			if _, ok := files[target]; ok && media.KindOf(target) == media.Video {
				candidates = []string{target}
			}
		case xml:
			candidates = videos[StemKey(path)]
		default:
			name := filepath.Base(path)
			candidates = sources[indexPath(name)]
			if suffix := numberedSuffix.FindStringIndex(name); suffix != nil {
				standard := name[:suffix[0]] + filepath.Ext(name)
				candidates = slices.Concat(candidates, sources[indexPath(standard)])
				slices.Sort(candidates)
			}
		}
		for _, source := range candidates {
			if id := files[path].Stamp.Identity; source == path || id != "" && id == files[source].Stamp.Identity {
				continue
			}
			if xml {
				links.Videos[path] = append(links.Videos[path], source)
				links.XML[source] = append(links.XML[source], path)
			} else {
				links.Inputs[path] = append(links.Inputs[path], source)
				links.Outputs[source] = append(links.Outputs[source], path)
			}
		}
	}
	return links
}

func StemKey(path string) string { return indexPath(strings.TrimSuffix(path, filepath.Ext(path))) }

func indexPath(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}

var numberedSuffix = regexp.MustCompile(` \([1-9][0-9]*\)(?i:\.(mp4|mkv))$`)
