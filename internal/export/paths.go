package export

import (
	"fmt"
	"path/filepath"
	"strings"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
)

const DefaultTemplate = "{name}.{codec}.mp4"

type Codec string

const (
	AV1  Codec = "av1"
	HEVC Codec = "hevc"
	H264 Codec = "h264"
)

type Structure string

const (
	Preserve Structure = "preserve"
	Flat     Structure = "flat"
)

// An empty Directory exports each file beside its input.
type Settings struct {
	Directory      string    `toml:"directory"`
	Name           string    `toml:"name"`
	Structure      Structure `toml:"structure"`
	AddToWorkspace bool      `toml:"add_to_workspace"`
}

type Options struct {
	Settings
	Codec Codec
}

func (o Options) compile() (Template, error) {
	if o.Structure != Preserve && o.Structure != Flat {
		return Template{}, fmt.Errorf("export.structure must be preserve or flat")
	}
	if o.Directory != "" {
		if err := filesystem.ValidateAbsolutePath(o.Directory); err != nil {
			return Template{}, fmt.Errorf("export.directory: %w", err)
		}
	}
	return CompileTemplate(o.Name, o.Codec)
}

func (o Options) Validate() error {
	_, err := o.compile()
	return err
}

type templatePart struct {
	text     string
	variable bool
}

type Template struct {
	parts []templatePart
	codec Codec
}

func CompileTemplate(pattern string, codec Codec) (Template, error) {
	switch codec {
	case AV1, HEVC, H264:
	default:
		return Template{}, fmt.Errorf("target_codec must be av1, hevc or h264: %q", codec)
	}
	t := Template{codec: codec}
	for pattern != "" {
		i := strings.IndexAny(pattern, "{}")
		if i == -1 {
			t.parts = append(t.parts, templatePart{text: pattern})
			break
		}
		if i != 0 {
			t.parts = append(t.parts, templatePart{text: pattern[:i]})
		}
		if pattern[i] == '}' {
			return Template{}, fmt.Errorf("export.name: unexpected closing brace")
		}
		name, rest, ok := strings.Cut(pattern[i+1:], "}")
		if !ok {
			return Template{}, fmt.Errorf("export.name: missing closing brace")
		}
		switch name {
		case "name", "ext", "filename", "codec":
			t.parts = append(t.parts, templatePart{text: name, variable: true})
		default:
			return Template{}, fmt.Errorf("export.name: unknown variable %q", name)
		}
		pattern = rest
	}
	// Check the literal filename characters, keeping the braces in input data
	// distinct from the template syntax.
	if err := filesystem.ValidateFilename(t.render("video.mkv")); err != nil {
		return Template{}, fmt.Errorf("export.name: %w", err)
	}
	// An input variable can supply part or all of the extension. Reject
	// incompatible fixed suffixes here and verify every substituted name.
	lastInputPart := -1
	for i, part := range t.parts {
		if part.variable && part.text != "codec" {
			lastInputPart = i
		}
	}
	fixed := Template{parts: t.parts[lastInputPart+1:], codec: codec}
	suffix := strings.ToLower(fixed.render(""))
	if strings.HasSuffix(suffix, ".mp4") || lastInputPart >= 0 && strings.HasSuffix(".mp4", suffix) {
		return t, nil
	}
	return Template{}, fmt.Errorf("export.name: template must produce an .mp4 filename")
}

func (t Template) render(filename string) string {
	ext := filepath.Ext(filename)
	var out strings.Builder
	for _, part := range t.parts {
		if !part.variable {
			out.WriteString(part.text)
			continue
		}
		switch part.text {
		case "name":
			out.WriteString(stem(filename))
		case "ext":
			out.WriteString(strings.TrimPrefix(ext, "."))
		case "filename":
			out.WriteString(filename)
		case "codec":
			out.WriteString(string(t.codec))
		}
	}
	return out.String()
}

func (t Template) Filename(input string) (string, error) {
	name := t.render(filepath.Base(input))
	if err := filesystem.ValidateFilename(name); err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(name), ".mp4") {
		return "", fmt.Errorf("expected an .mp4 filename, got %q", name)
	}
	return name, nil
}

func (o Options) Target(file fileindex.File) (string, error) {
	t, err := o.compile()
	if err != nil {
		return "", err
	}
	return o.target(t, file)
}

func (o Options) target(t Template, file fileindex.File) (string, error) {
	relative, err := relativeInput(file)
	if err != nil {
		return "", err
	}
	name, err := t.Filename(file.Path)
	if err != nil {
		return "", err
	}
	dir := o.Directory
	switch {
	case dir == "":
		dir = filepath.Dir(file.Path)
	case o.Structure == Preserve:
		dir = filepath.Join(dir, filepath.Dir(relative))
	}
	root := o.Directory
	if root == "" {
		root = filepath.Dir(file.Path)
	}
	target := filepath.Join(dir, name)
	if !filesystem.Contains(root, target) || target == root {
		return "", fmt.Errorf("target escapes output directory: %s", target)
	}
	return target, nil
}

func relativeInput(file fileindex.File) (string, error) {
	relative := filepath.FromSlash(file.RelativePath)
	if !filepath.IsAbs(file.Directory) || filepath.Clean(file.Directory) != file.Directory ||
		!filepath.IsLocal(relative) || relative == "." || filepath.ToSlash(filepath.Clean(relative)) != file.RelativePath ||
		filepath.Join(file.Directory, relative) != file.Path {
		return "", fmt.Errorf("input path is outside its working directory: %s", file.Path)
	}
	return relative, nil
}

func stem(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) }

func numberedName(name string, n int) string {
	return fmt.Sprintf("%s (%d)%s", stem(name), n, filepath.Ext(name))
}
