package export

import (
	"path/filepath"
	"slices"

	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/workspace"
)

type Workspace struct {
	links       workspace.Links
	directories []string
	files       map[string]media.File
}

// NewWorkspace keeps only normalized candidates under registered roots.
// Planning and association lookups share this read-only file table.
func NewWorkspace(directories []string, entries []media.File, settings Settings, overrides workspace.Overrides) Workspace {
	roots := make(map[string]bool, len(directories))
	for _, root := range directories {
		roots[root] = filesystem.ValidateAbsolutePath(root) == nil
	}
	files := make(map[string]media.File, len(entries))
	for _, file := range entries {
		if !roots[file.Directory] || media.KindOf(file.Path) == "" || filesystem.ValidateAbsolutePath(file.Path) != nil {
			continue
		}
		relative, err := filepath.Rel(file.Directory, file.Path)
		if err == nil && filepath.IsLocal(relative) && relative != "." && filepath.Join(file.Directory, relative) == file.Path {
			files[file.Path] = file
		}
	}
	links := workspace.Automatic(files, settings.Filename)
	links.Apply(files, overrides)
	return Workspace{files: files, directories: slices.Clone(directories), links: links}
}
