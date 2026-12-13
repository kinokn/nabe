package media

import (
	"path/filepath"
	"slices"
	"strings"

	"nabe/internal/filesystem"
)

type Kind string

const (
	Video Kind = "video"
	XML   Kind = "xml"
)

var Extensions = []string{".xml", ".mp4", ".mkv", ".flv", ".mov", ".avi", ".webm", ".ts", ".m4v",
	".mpeg", ".mpg", ".m2ts", ".mts", ".wmv", ".asf", ".3gp", ".3g2", ".ogv", ".vob", ".mxf"}

// KindOf identifies scan candidates. The container and streams come from ffprobe.
func KindOf(path string) Kind {
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".xml" {
		return XML
	}
	if slices.Contains(Extensions, ext) {
		return Video
	}
	return ""
}

type File struct {
	Path       string `json:"-"`
	Directory  string `json:"-"`
	Stamp      filesystem.Stamp
	Confirmed  bool   `json:"-"` // This scan observed the fingerprint. Never restored from cache.
	Media      *Info  `json:",omitempty"`
	ProbeError string `json:",omitempty"`
}
