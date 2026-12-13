package export

import (
	"fmt"
	"path/filepath"
	"strings"

	"nabe/internal/filesystem"
	"nabe/internal/media"
)

type Structure string

const (
	Preserve Structure = "preserve"
	Flat     Structure = "flat"
)

// An empty Directory exports each file beside its input.
type Options struct {
	Container      string    `toml:"container"`
	Directory      string    `toml:"directory"`
	Name           string    `toml:"name"`
	Structure      Structure `toml:"structure"`
	AddToWorkspace bool      `toml:"add_to_workspace"`
}

func (o Options) Muxer() string {
	if o.Container == "mkv" {
		return "matroska"
	}
	return o.Container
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
	pattern := o.Name
	if o.Container != "mp4" && o.Container != "mkv" {
		return fmt.Errorf("export.container must be mp4 or mkv")
	}
	if err := filesystem.ValidateFilename(pattern); err != nil {
		return fmt.Errorf("export.name: %w", err)
	}
	// With an empty input, only unknown or unmatched braces can survive.
	if strings.ContainsAny(o.render("", ""), "{}") {
		return fmt.Errorf("export.name: invalid placeholder in %q", pattern)
	}
	return nil
}

func (o Options) render(filename string, codec media.VideoCodec) string {
	// Replace once. Braces in the source filename are literal characters.
	return strings.NewReplacer(
		"{name}", stem(filename),
		"{ext}", strings.TrimPrefix(filepath.Ext(filename), "."),
		"{filename}", filename,
		"{codec}", string(codec),
	).Replace(o.Name)
}

func (s Settings) filename(input string) (string, error) {
	name := s.Export.render(filepath.Base(input), s.Encoding.Codec) + "." + s.Export.Container
	if err := filesystem.ValidateFilename(name); err != nil {
		return "", err
	}
	return name, nil
}

func (s Settings) target(file media.File) (string, error) {
	o := s.Export
	name, err := s.filename(file.Path)
	if err != nil {
		return "", err
	}
	root := o.Directory
	if root == "" {
		root = filepath.Dir(file.Path)
	}
	dir := root
	if o.Directory != "" && o.Structure == Preserve {
		relative, err := filepath.Rel(file.Directory, filepath.Dir(file.Path))
		if err != nil {
			return "", err
		}
		dir = filepath.Join(root, relative)
	}
	target := filepath.Join(dir, name)
	if !filesystem.Contains(root, target) || target == root {
		return "", fmt.Errorf("target escapes output directory: %s", target)
	}
	return target, nil
}

func stem(name string) string { return strings.TrimSuffix(name, filepath.Ext(name)) }

func numberedName(name string, n int) string {
	return fmt.Sprintf("%s (%d)%s", stem(name), n, filepath.Ext(name))
}
