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

func (o Options) Validate() error {
	if o.Structure != Preserve && o.Structure != Flat {
		return fmt.Errorf("export.structure must be preserve or flat")
	}
	if o.Directory != "" {
		if err := filesystem.ValidateAbsolutePath(o.Directory); err != nil {
			return fmt.Errorf("export.directory: %w", err)
		}
	}
	pattern, codec := o.Name, o.Codec
	if !codec.Valid() {
		return fmt.Errorf("target_codec must be av1, hevc or h264: %q", codec)
	}
	if !strings.HasSuffix(pattern, ".mp4") {
		return fmt.Errorf("export.name: template must end in literal .mp4")
	}
	if err := filesystem.ValidateFilename(pattern); err != nil {
		return fmt.Errorf("export.name: %w", err)
	}
	// With an empty input, only unknown or unmatched braces can survive.
	if strings.ContainsAny(o.render(""), "{}") {
		return fmt.Errorf("export.name: invalid placeholder in %q", pattern)
	}
	return nil
}

func (o Options) render(filename string) string {
	// Replace once. Braces in the source filename are literal characters.
	return strings.NewReplacer(
		"{name}", stem(filename),
		"{ext}", strings.TrimPrefix(filepath.Ext(filename), "."),
		"{filename}", filename,
		"{codec}", string(o.Codec),
	).Replace(o.Name)
}

func (o Options) filename(input string) (string, error) {
	name := o.render(filepath.Base(input))
	if err := filesystem.ValidateFilename(name); err != nil {
		return "", err
	}
	return name, nil
}

func (o Options) target(file fileindex.File) (string, error) {
	relative, err := relativeInput(file)
	if err != nil {
		return "", err
	}
	name, err := o.filename(file.Path)
	if err != nil {
		return "", err
	}
	root := o.Directory
	if root == "" {
		root = filepath.Dir(file.Path)
	}
	dir := root
	if o.Directory != "" && o.Structure == Preserve {
		dir = filepath.Join(root, filepath.Dir(relative))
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
