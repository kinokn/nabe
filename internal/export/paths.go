package export

import (
	"fmt"
	"path/filepath"
	"strings"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/media"
)

const DefaultTemplate = "{name}.{codec}.mp4"

type Structure string

const (
	Preserve Structure = "preserve"
	Flat     Structure = "flat"
)

// An empty Directory exports each file beside its input.
type Settings struct {
	Directory string    `toml:"directory"`
	Name      string    `toml:"name"`
	Structure Structure `toml:"structure"`
}

type Options struct {
	Settings
	Codec media.VideoCodec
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
	codec media.VideoCodec
}

func CompileTemplate(pattern string, codec media.VideoCodec) (Template, error) {
	if !codec.Valid() {
		return Template{}, fmt.Errorf("target_codec must be av1, hevc or h264: %q", codec)
	}
	if !strings.HasSuffix(pattern, ".mp4") {
		return Template{}, fmt.Errorf("export.name: template must end in literal .mp4")
	}
	if err := filesystem.ValidateFilename(pattern); err != nil {
		return Template{}, fmt.Errorf("export.name: %w", err)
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
	return t, nil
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
			out.WriteString(strings.TrimSuffix(filename, ext))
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
