package config

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"nabe/configs"

	"github.com/pelletier/go-toml/v2"
)

const RootNamespace = "_nabe_roots"

type Settings struct {
	Base, Source, Initial, Output, Tools                             string
	Language, FontFile, FontName                                     string
	Opacity, DisplayArea, ScrollArea, Outline, Shadow, ScrollSeconds string
	FontSize, ReferenceHeight                                        int
	MinimumAge                                                       time.Duration
	OverwriteOutput                                                  bool
	external                                                         bool
	ThemeFile, DatabaseFile                                          string
	ExplicitTools, ResolvedTools                                     map[string]string
}

func defaults() map[string]any {
	values := make(map[string]any)
	if err := toml.Unmarshal([]byte(configs.Example), &values); err != nil {
		panic(err)
	}
	return values
}

func Load(base, path string) (Settings, error) {
	if filepath.Ext(path) == ".conf" {
		values, err := readLegacy(path)
		if err != nil {
			return Settings{}, err
		}
		return settings(base, path, values)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Settings{}, err
	}
	provided := make(map[string]any)
	if err := toml.Unmarshal(data, &provided); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", path, err)
	}
	values := defaults()
	for key, value := range provided {
		switch values[key].(type) {
		case string:
			_, ok := value.(string)
			if !ok {
				return Settings{}, fmt.Errorf("%s: %s must be a string", path, key)
			}
		case int64:
			_, ok := value.(int64)
			if !ok {
				return Settings{}, fmt.Errorf("%s: %s must be an integer", path, key)
			}
		case bool:
			if _, ok := value.(bool); !ok {
				return Settings{}, fmt.Errorf("%s: %s must be a boolean", path, key)
			}
		case float64:
			switch value.(type) {
			case int64, float64:
			default:
				return Settings{}, fmt.Errorf("%s: %s must be a number", path, key)
			}
		default:
			return Settings{}, fmt.Errorf("%s: unknown setting %s", path, key)
		}
		values[key] = value
	}
	return settings(base, path, resolveValues(Layout(base), values))
}

func readLegacy(path string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	base := filepath.Dir(path)
	values := resolveValues(Layout(base), defaults())
	values["base"] = base
	delete(values, "source_dir")
	delete(values, "output_dir")
	delete(values, "database_file")
	values["font_name"] = ""
	scan := bufio.NewScanner(file)
	for line := 1; scan.Scan(); line++ {
		raw := strings.TrimSpace(scan.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		key, val, ok := strings.Cut(raw, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if !ok || key == "" {
			return nil, fmt.Errorf("%s:%d: expected key=value", path, line)
		}
		switch {
		case strings.HasPrefix(val, "'") && strings.HasSuffix(val, "'") && len(val) >= 2:
			val = val[1 : len(val)-1]
		case strings.HasPrefix(val, "\"") && strings.HasSuffix(val, "\"") && len(val) >= 2:
			val = os.Expand(val[1:len(val)-1], func(name string) string { return values[name] })
		case strings.ContainsAny(val, "\"'"):
			return nil, fmt.Errorf("%s:%d: enclose the entire value in quotes", path, line)
		default:
			val = os.Expand(val, func(name string) string { return values[name] })
		}
		values[key] = val
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}

	for _, key := range pathKeys {
		values[key] = Layout(base).Path(values[key])
	}
	return values, nil
}

var pathKeys = []string{"source_dir", "output_dir", "scan_dir", "tool_dir", "font_file", "theme_file", "database_file",
	"ffmpeg_path", "ffprobe_path", "danmaku_factory_path"}

func resolveValues(layout Layout, source map[string]any) map[string]string {
	values := make(map[string]string, len(source))
	for key, value := range source {
		values[key] = fmt.Sprint(value)
	}
	for _, key := range pathKeys {
		values[key] = layout.Path(values[key])
	}
	return values
}

func settings(base, path string, values map[string]string) (Settings, error) {
	c := Settings{Base: base}
	var err error
	c.OverwriteOutput, err = strconv.ParseBool(values["overwrite_output"])
	if err != nil {
		return c, fmt.Errorf("invalid overwrite_output in %s", path)
	}
	if values["source_dir"] == "" || values["output_dir"] == "" || values["tool_dir"] == "" {
		return c, fmt.Errorf("source_dir, output_dir and tool_dir are required in %s", path)
	}
	c.Source, c.Output = filepath.Clean(values["source_dir"]), filepath.Clean(values["output_dir"])
	if Contains(c.Source, c.Output) || Contains(c.Output, c.Source) {
		return c, fmt.Errorf("source_dir and output_dir must be disjoint")
	}
	c.Initial = c.Source
	if values["scan_dir"] != "" {
		initial := filepath.Clean(values["scan_dir"])
		if !Contains(c.Source, initial) {
			return c, fmt.Errorf("scan_dir must be inside source_dir")
		}
		c.Initial = initial
	}
	c.Tools, c.FontFile, c.FontName = values["tool_dir"], values["font_file"], values["font_name"]
	c.ExplicitTools = map[string]string{
		"ffmpeg": values["ffmpeg_path"], "ffprobe": values["ffprobe_path"], "DanmakuFactory": values["danmaku_factory_path"],
	}
	c.DatabaseFile = values["database_file"]
	if c.DatabaseFile == "" {
		c.DatabaseFile = c.Layout().Database()
		if filepath.Ext(path) == ".conf" {
			c.DatabaseFile = filepath.Join(c.Tools, "nabe.sqlite3")
		}
	}
	c.Language, c.ThemeFile = values["language"], values["theme_file"]
	if c.Language != "en" && c.Language != "zh" {
		return c, fmt.Errorf("language must be en or zh")
	}
	for _, number := range []struct {
		key      string
		to       *int
		min, max int
	}{{"font_size", &c.FontSize, 1, 10000}, {"font_reference_height", &c.ReferenceHeight, 1, 100000}} {
		n, err := strconv.Atoi(values[number.key])
		if err != nil || n < number.min || n > number.max {
			return c, fmt.Errorf("invalid %s in %s", number.key, path)
		}
		*number.to = n
	}
	age, err := strconv.ParseInt(values["minimum_age"], 10, 64)
	if err != nil || age < 0 || age > int64((1<<63-1)/time.Second) {
		return c, fmt.Errorf("invalid minimum_age in %s", path)
	}
	c.MinimumAge = time.Duration(age) * time.Second
	for _, number := range []struct {
		key      string
		min, max float64
	}{{"opacity", 0, 255}, {"display_area", 0, 1}, {"scroll_area", 0, 1},
		{"outline", 0, math.MaxFloat64}, {"shadow", 0, math.MaxFloat64}, {"scroll_seconds", 0, math.MaxFloat64}} {
		n, err := strconv.ParseFloat(values[number.key], 64)
		if err != nil || math.IsNaN(n) || n < number.min || n > number.max || (number.key == "scroll_seconds" && n == 0) {
			return c, fmt.Errorf("invalid %s in %s", number.key, path)
		}
	}
	c.Opacity, c.DisplayArea, c.ScrollArea = values["opacity"], values["display_area"], values["scroll_area"]
	c.Outline, c.Shadow, c.ScrollSeconds = values["outline"], values["shadow"], values["scroll_seconds"]
	return c, nil
}

func Contains(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Resolve existing components and retain a missing tail for an output that has yet to be created.
func ResolvePath(path string) (string, error) {
	path = filepath.Clean(path)
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil || !os.IsNotExist(err) {
		return resolved, err
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		if err == nil {
			err = fmt.Errorf("dangling symlink: %s", path)
		}
		return "", err
	}
	parent, err := ResolvePath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func (c Settings) OutputPath(source string) (string, error) {
	if source == c.Source || !Contains(c.Source, source) {
		return "", fmt.Errorf("recording is outside the source root: %s", source)
	}
	rel, err := filepath.Rel(c.Source, source)
	if err != nil {
		return "", err
	}
	rel = strings.TrimSuffix(rel, filepath.Ext(rel)) + ".mp4"
	if !c.external && strings.HasPrefix(rel, RootNamespace+string(filepath.Separator)) {
		return "", fmt.Errorf("reserved output directory: %s", RootNamespace)
	}
	return filepath.Join(c.Output, rel), nil
}

func (c Settings) Layout() Layout { return Layout(c.Base) }

func (c Settings) Tool(name string) string {
	if c.ResolvedTools != nil {
		return c.ResolvedTools[name]
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(c.Tools, name)
}

func (c Settings) withExternalRoot(path string) Settings {
	digest := sha256.Sum256([]byte(path))
	c.Source, c.Initial = path, path
	c.Output = filepath.Join(c.Output, RootNamespace, fmt.Sprintf("%x", digest[:16]))
	c.external = true
	return c
}

func (c Settings) SelectRoot(path string) (Settings, string, error) {
	directory, err := filepath.Abs(path)
	if err != nil {
		return c, "", err
	}
	directory, err = filepath.EvalSymlinks(directory)
	if err != nil {
		return c, "", err
	}
	info, err := os.Stat(directory)
	if err != nil {
		return c, "", err
	}
	if !info.IsDir() {
		return c, "", errors.New("expected a directory")
	}
	return c.Scope(directory)
}

// Scope computes the cache and output namespace without touching the source filesystem.
func (c Settings) Scope(path string) (Settings, string, error) {
	directory, err := filepath.Abs(path)
	if err != nil {
		return c, "", err
	}
	if !Contains(c.Source, directory) {
		if Contains(c.Output, directory) || Contains(directory, c.Output) {
			return c, "", errors.New("source and output must be disjoint")
		}
		c = c.withExternalRoot(directory)
	}
	return c, directory, nil
}

// LegacyTOML preserves legacy path semantics before writing application-relative TOML.
func LegacyTOML(base, path string) ([]byte, string, error) {
	values, err := readLegacy(path)
	if err != nil {
		return nil, "", err
	}
	if _, err := settings(base, path, values); err != nil {
		return nil, "", err
	}
	legacyDatabase := ""
	layout := Layout(base)
	if values["tool_dir"] == Layout(filepath.Dir(path)).Tools() {
		if values["database_file"] == "" {
			legacyDatabase = filepath.Join(values["tool_dir"], "nabe.sqlite3")
		}
		values["tool_dir"] = "bin"
	} else if values["database_file"] == "" {
		values["database_file"] = filepath.Join(values["tool_dir"], "nabe.sqlite3")
	}
	if values["database_file"] == "" || values["database_file"] == layout.Database() {
		values["database_file"] = "data/nabe.db"
	}
	result := defaults()
	for key, kind := range result {
		switch kind.(type) {
		case string:
			result[key] = values[key]
		case int64:
			result[key], err = strconv.ParseInt(values[key], 10, 64)
		case bool:
			result[key], err = strconv.ParseBool(values[key])
		case float64:
			result[key], err = strconv.ParseFloat(values[key], 64)
		}
		if err != nil {
			return nil, "", fmt.Errorf("convert %s from %s: %w", key, path, err)
		}
	}
	data, err := toml.Marshal(result)
	return data, legacyDatabase, err
}
