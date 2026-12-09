package export

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"nabe/internal/fileindex"
)

type InputFilter struct {
	Include []string `toml:"include"`
	Exclude []string `toml:"exclude"`
	Codec   []string `toml:"codec"`
}

type Filter struct {
	include, exclude, codec []string
}

func (rules InputFilter) Compile() (Filter, error) {
	include, err := compileGlobs("include", rules.Include)
	if err != nil {
		return Filter{}, err
	}
	exclude, err := compileGlobs("exclude", rules.Exclude)
	if err != nil {
		return Filter{}, err
	}
	codecs := make([]string, len(rules.Codec))
	for i, value := range rules.Codec {
		codec := strings.ToLower(value)
		if codec == "" || strings.ContainsFunc(codec, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_')
		}) {
			return Filter{}, fmt.Errorf("input_filter.codec: invalid ffprobe codec name %q", value)
		}
		codecs[i] = codec
	}
	return Filter{include: include, exclude: exclude, codec: codecs}, nil
}

func compileGlobs(field string, globs []string) ([]string, error) {
	result := make([]string, len(globs))
	for i, glob := range globs {
		if glob == "" || strings.ContainsAny(glob, "/\\\x00") {
			return nil, fmt.Errorf("input_filter.%s: expected a filename glob, got %q", field, glob)
		}
		result[i] = foldGlob(glob)
		if _, err := path.Match(result[i], ""); err != nil {
			return nil, fmt.Errorf("input_filter.%s: invalid glob %q: %w", field, glob, err)
		}
	}
	return result, nil
}

type MatchStatus string

const (
	Matched      MatchStatus = "matched"
	Excluded     MatchStatus = "excluded"
	Waiting      MatchStatus = "waiting_for_probe"
	Undetermined MatchStatus = "undetermined"
)

type Match struct {
	Status MatchStatus
	Detail string
}

func (f Filter) equal(other Filter) bool {
	return slices.Equal(f.include, other.include) && slices.Equal(f.exclude, other.exclude) && slices.Equal(f.codec, other.codec)
}

func (f Filter) Match(file fileindex.File) Match {
	name := foldGlob(filepath.Base(file.Path))
	switch {
	case file.Kind != fileindex.Video, matchesAny(f.exclude, name), len(f.include) != 0 && !matchesAny(f.include, name):
		return Match{Status: Excluded}
	case len(f.codec) == 0:
		return Match{Status: Matched}
	case file.ProbeStatus == fileindex.Pending || file.ProbeStatus == "":
		return Match{Status: Waiting, Detail: "waiting for video codec information"}
	case file.ProbeStatus == fileindex.Failed:
		detail := file.ProbeError
		if detail == "" {
			detail = "media probe failed"
		}
		return Match{Status: Undetermined, Detail: detail}
	case file.ProbeStatus != fileindex.Ready || file.Media == nil || file.Media.Video().Codec == "":
		return Match{Status: Undetermined, Detail: "main video codec is missing"}
	case slices.Contains(f.codec, strings.ToLower(file.Media.Video().Codec)):
		return Match{Status: Matched}
	default:
		return Match{Status: Excluded}
	}
}

func foldGlob(value string) string {
	return strings.Map(func(r rune) rune {
		folded := unicode.ToLower(r)
		for variant := unicode.SimpleFold(r); variant != r; variant = unicode.SimpleFold(variant) {
			folded = min(folded, unicode.ToLower(variant))
		}
		return folded
	}, value)
}

func matchesAny(globs []string, name string) bool {
	for _, glob := range globs {
		if match, _ := path.Match(glob, name); match {
			return true
		}
	}
	return false
}
