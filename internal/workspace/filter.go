package workspace

import (
	"fmt"
	"math"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"nabe/internal/media"
)

type Rules struct {
	Extensions []string `toml:"extensions"`
	Include    []string `toml:"include"`
	Exclude    []string `toml:"exclude"`
	Codec      []string `toml:"codec"`
	Size       string   `toml:"size"`
	Modified   string   `toml:"modified"`
	Width      string   `toml:"width"`
	Height     string   `toml:"height"`
	Duration   string   `toml:"duration"`
	Output     string   `toml:"output"`
	Danmaku    string   `toml:"danmaku"`
}

type bounds struct {
	min, max float64
	enabled  bool
}

func (b bounds) outside(n float64) bool { return n < b.min || n > b.max }

type Filter struct {
	extensions, include, exclude, codec []string
	size, width, height, duration       bounds
	since, until                        time.Time
	output, danmaku                     string
}

func (f Filter) Equal(other Filter) bool {
	return slices.Equal(f.extensions, other.extensions) &&
		slices.Equal(f.include, other.include) && slices.Equal(f.exclude, other.exclude) &&
		slices.Equal(f.codec, other.codec) && f.size == other.size &&
		f.width == other.width && f.height == other.height && f.duration == other.duration &&
		f.since == other.since && f.until == other.until &&
		f.output == other.output && f.danmaku == other.danmaku
}

func (rules Rules) Compile() (Filter, error) {
	var f Filter
	var err error
	if f.include, err = compileGlobs("include", rules.Include); err != nil {
		return f, err
	}
	if f.exclude, err = compileGlobs("exclude", rules.Exclude); err != nil {
		return f, err
	}
	for _, ext := range rules.Extensions {
		if filepath.Ext(ext) != ext || media.KindOf(ext) == "" {
			return f, fmt.Errorf("filter.extensions: invalid extension %q", ext)
		}
		f.extensions = append(f.extensions, strings.ToLower(ext))
	}
	for _, value := range rules.Codec {
		codec := strings.ToLower(value)
		if codec == "" || strings.ContainsFunc(codec, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') }) {
			return f, fmt.Errorf("filter.codec: invalid ffprobe codec %q", value)
		}
		f.codec = append(f.codec, codec)
	}
	for _, field := range []struct {
		name, value string
		dst         *bounds
	}{
		{"size", rules.Size, &f.size}, {"width", rules.Width, &f.width}, {"height", rules.Height, &f.height}, {"duration", rules.Duration, &f.duration},
	} {
		if field.value == "" {
			continue
		}
		lo, hi, ok := strings.Cut(field.value, "..")
		b := bounds{max: math.Inf(1), enabled: true}
		for _, end := range []struct {
			value string
			dst   *float64
		}{{lo, &b.min}, {hi, &b.max}} {
			if end.value == "" {
				continue
			}
			n, err := strconv.ParseFloat(end.value, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || field.name != "duration" && field.name != "size" && n != math.Trunc(n) {
				return f, fmt.Errorf("filter.%s: invalid number %q", field.name, end.value)
			}
			*end.dst = n
		}
		if !ok || lo == "" && hi == "" || b.min > b.max {
			return f, fmt.Errorf("filter.%s: expected min..max", field.name)
		}
		*field.dst = b
	}
	if rules.Modified != "" {
		f.since, f.until, err = modifiedRange(rules.Modified)
		if err != nil {
			return f, err
		}
	}
	for _, v := range []string{rules.Output, rules.Danmaku} {
		if v != "" && v != "yes" && v != "no" {
			return f, fmt.Errorf("filter: invalid presence %q", v)
		}
	}
	f.output, f.danmaku = rules.Output, rules.Danmaku
	return f, nil
}

// Local calendar days can span more or less than 24 hours.
func modifiedRange(value string) (since, until time.Time, err error) {
	invalid := fmt.Errorf("filter.modified: expected YYYY-MM-DD..YYYY-MM-DD or Nd")
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 20)
		if err != nil || n == 0 {
			return since, until, invalid
		}
		now := time.Now()
		y, m, d := now.Date()
		until = time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
		return until.AddDate(0, 0, -int(n)), until, nil
	}
	start, end, ok := strings.Cut(value, "..")
	if !ok || start == "" && end == "" {
		return since, until, invalid
	}
	if start != "" {
		since, err = time.ParseInLocation(time.DateOnly, start, time.Local)
		if err != nil {
			return since, until, invalid
		}
	}
	if end != "" {
		until, err = time.ParseInLocation(time.DateOnly, end, time.Local)
		if err != nil || until.Before(since) {
			return since, until, invalid
		}
		until = until.AddDate(0, 0, 1)
	}
	return since, until, nil
}

func compileGlobs(field string, globs []string) ([]string, error) {
	result := make([]string, len(globs))
	for i, glob := range globs {
		if glob == "" || strings.ContainsAny(glob, "/\\\x00") {
			return nil, fmt.Errorf("filter.%s: expected a filename glob, got %q", field, glob)
		}
		result[i] = foldGlob(glob)
		if _, err := path.Match(result[i], ""); err != nil {
			return nil, fmt.Errorf("filter.%s: invalid glob %q: %w", field, glob, err)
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

func (f Filter) NeedsMedia() bool {
	return len(f.codec) != 0 || f.width.enabled || f.height.enabled || f.duration.enabled
}

func (f Filter) Match(file media.File, links Links) Match {
	var name string
	if len(f.exclude) > 0 || len(f.include) > 0 {
		name = foldGlob(filepath.Base(file.Path))
	}
	modified := time.Unix(0, file.Stamp.MTime)
	excluded := Match{Status: Excluded}
	switch {
	case matchesAny(f.exclude, name), len(f.include) != 0 && !matchesAny(f.include, name),
		len(f.extensions) != 0 && !slices.Contains(f.extensions, strings.ToLower(filepath.Ext(file.Path))),
		f.size.enabled && f.size.outside(float64(file.Stamp.Size)/(1<<20)),
		!f.since.IsZero() && modified.Before(f.since), !f.until.IsZero() && !modified.Before(f.until):
		return excluded
	case media.KindOf(file.Path) == media.XML:
		return Match{Status: Matched}
	case media.KindOf(file.Path) != media.Video,
		f.output != "" && (f.output == "yes") != (len(links.Outputs[file.Path]) > 0),
		f.danmaku != "" && (f.danmaku == "yes") != (len(links.XML[file.Path]) > 0):
		return excluded
	case !f.NeedsMedia():
		return Match{Status: Matched}
	case file.Media == nil:
		if file.ProbeError != "" {
			return Match{Undetermined, file.ProbeError}
		}
		return Match{Waiting, "waiting for media information"}
	}
	v := file.Media.Video()
	missing := len(f.codec) > 0 && v.Codec == ""
	if len(f.codec) > 0 && v.Codec != "" && !slices.Contains(f.codec, strings.ToLower(v.Codec)) {
		return excluded
	}
	var seconds float64
	if f.duration.enabled {
		seconds = file.Media.Duration()
	}
	for _, attr := range []struct {
		b bounds
		n float64
	}{{f.width, float64(v.Width)}, {f.height, float64(v.Height)}, {f.duration, seconds}} {
		if !attr.b.enabled {
			continue
		}
		if attr.n <= 0 {
			missing = true
		} else if attr.b.outside(attr.n) {
			return excluded
		}
	}
	if missing {
		return Match{Undetermined, "missing video properties"}
	}
	return Match{Status: Matched}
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
