package fileindex

import (
	"path/filepath"
	"strings"

	"nabe/internal/filesystem"
	"nabe/internal/media"
)

type Kind string

const (
	Video Kind = "video"
	XML   Kind = "xml"
)

// KindOf identifies scan candidates. The container and streams come from ffprobe.
func KindOf(path string) Kind {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mkv", ".flv", ".mov", ".avi", ".webm", ".ts", ".m4v",
		".mpeg", ".mpg", ".m2ts", ".mts", ".wmv", ".asf", ".3gp", ".3g2", ".ogv", ".vob", ".mxf":
		return Video
	case ".xml":
		return XML
	default:
		return ""
	}
}

type ProbeStatus string

const (
	Pending ProbeStatus = "pending"
	Ready   ProbeStatus = "ready"
	Failed  ProbeStatus = "failed"
)

type File struct {
	Path         string
	Directory    string
	RelativePath string // Slash-delimited path within the working directory.
	Kind         Kind
	Stamp        filesystem.Stamp
	Confirmed    bool        // This scan observed the fingerprint. Never restored from cache.
	ProbeStatus  ProbeStatus // Empty for XML.
	Media        *media.Info
	ProbeError   string
}
