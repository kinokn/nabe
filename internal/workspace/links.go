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

// An empty target detaches this file from automatic matching.
type Override struct {
	Identity       string `toml:"identity"`
	Target         string `toml:"target,omitempty"`
	TargetIdentity string `toml:"target_identity,omitempty"`
}

func (link Override) Matches(target media.File) bool {
	return target.Stamp.Identity != "" && target.Stamp.LinkID() == link.TargetIdentity && media.KindOf(target.Path) == media.Video
}

type Overrides map[string]Override

func (o Overrides) Validate() error {
	for path, link := range o {
		target := link.Target
		if filesystem.ValidateAbsolutePath(path) != nil || media.KindOf(path) == "" ||
			link.Identity == "" || (target == "") != (link.TargetIdentity == "") ||
			target != "" && (filesystem.ValidateAbsolutePath(target) != nil || media.KindOf(target) != media.Video || path == target || link.Identity == link.TargetIdentity) {
			return fmt.Errorf("links: invalid association %q → %q", path, target)
		}
	}
	return nil
}

func (o Overrides) For(file media.File) (Override, bool) {
	link, ok := o[file.Path]
	return link, ok && link.Identity != "" && link.Identity == file.Stamp.LinkID()
}

type Links struct {
	Inputs, Outputs map[string][]string
	Videos, XML     map[string][]string
}

// Automatic uses every indexed path. Only direct edges have meaning, including
// when a naming template produces multiple sources or cycles.
func Automatic(files map[string]media.File, filename func(string) (string, error)) Links {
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
		var candidates []string
		xml := media.KindOf(path) == media.XML
		if xml {
			candidates = videos[StemKey(path)]
		} else {
			name := filepath.Base(path)
			candidates = sources[indexPath(name)]
			if suffix := numberedSuffix.FindStringIndex(name); suffix != nil {
				standard := name[:suffix[0]] + filepath.Ext(name)
				candidates = slices.Concat(candidates, sources[indexPath(standard)])
				slices.Sort(candidates)
			}
		}
		for _, source := range candidates {
			// All same-stem videos count towards XML ambiguity, even if one
			// aliases the XML. Dropping it would implicitly select another.
			if id := files[path].Stamp.Identity; !xml && (source == path || id != "" && id == files[source].Stamp.Identity) {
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

// Apply changes just the direct edges. A missing or replaced target must
// not silently redirect the original file to a different same-name video.
func (links Links) Apply(files map[string]media.File, overrides Overrides) {
	for path := range overrides {
		link, ok := overrides.For(files[path])
		if !ok {
			continue
		}
		forward, reverse := links.Inputs, links.Outputs
		if media.KindOf(path) == media.XML {
			forward, reverse = links.Videos, links.XML
		}
		for _, src := range forward[path] {
			reverse[src] = slices.DeleteFunc(reverse[src], func(p string) bool { return p == path })
		}
		delete(forward, path)
		target := files[link.Target]
		if !link.Matches(target) || target.Stamp.Identity == files[path].Stamp.Identity {
			continue
		}
		forward[path] = []string{link.Target}
		i, _ := slices.BinarySearch(reverse[link.Target], path)
		reverse[link.Target] = slices.Insert(reverse[link.Target], i, path)
	}
}

func StemKey(path string) string { return indexPath(strings.TrimSuffix(path, filepath.Ext(path))) }

func indexPath(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}

var numberedSuffix = regexp.MustCompile(` \([1-9][0-9]*\)(?i:\.(mp4|mkv))$`)
