package recording

import (
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"nabe/internal/filesystem"
)

type File struct {
	Path  string
	Stamp filesystem.Stamp
	Info  fs.FileInfo // Available only after a live scan.
}

func (f File) Present() bool { return f.Path != "" }

type Verification uint8

const (
	Unverified Verification = iota
	Verified
	Invalid
)

type Output struct {
	File
	Verification Verification
}

type DanmakuState uint8

const (
	DanmakuMissing DanmakuState = iota
	DanmakuEmpty
	DanmakuPresent
	DanmakuConflict
)

type Danmaku struct {
	File
	State  DanmakuState
	Recent bool
}

// Recording represents a source and its companions, or an unmatched output or XML.
// Batch task status and history are independent of these observations.
type Recording struct {
	Path     string
	Source   File
	Danmaku  Danmaku
	Output   Output
	Recent   bool
	Conflict bool
	Blocked  bool
	Mounts   filesystem.Mounts
}

func (r Recording) OutputOnly() bool  { return !r.Source.Present() && r.Output.Present() }
func (r Recording) DanmakuOnly() bool { return !r.Source.Present() && r.Danmaku.Present() }

func (r Recording) EncodeEligible(danmaku bool) bool {
	return r.Source.Present() && !r.Conflict && !r.Blocked && !r.Recent &&
		(!danmaku || (!r.Danmaku.Recent && r.Danmaku.State != DanmakuConflict))
}

func (r Recording) Selectable() bool { return r.EncodeEligible(true) && !r.Output.Present() }

func (r Recording) CanRedo() bool { return r.EncodeEligible(true) && r.Output.Verification == Verified }

func IsVideo(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".mp4" || ext == ".flv"
}

func IsOutput(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	return strings.HasSuffix(name, ".mp4") && !strings.HasSuffix(name, ".partial.mp4")
}

func IsInPlaceOutput(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	if strings.HasSuffix(name, filesystem.InPlaceSuffix) {
		return true
	}
	if !strings.HasSuffix(name, ").mp4") {
		return false
	}
	start := strings.LastIndex(name, ".nabe (")
	if start < 0 {
		return false
	}
	number, err := strconv.ParseUint(name[start+len(".nabe ("):len(name)-len(").mp4")], 10, 64)
	return err == nil && number > 0
}

// IsSource identifies source videos within the configured root.
func IsSource(paths filesystem.Mapping, path string) bool {
	return filesystem.Contains(paths.Source, path) && IsVideo(path) &&
		!strings.HasSuffix(strings.ToLower(path), ".partial.mp4") && (!paths.InPlace() || !IsInPlaceOutput(path))
}

// SourceConflict checks for multiple videos with the same stem in a directory.
func SourceConflict(paths filesystem.Mapping, source string) (bool, error) {
	dir := filepath.Dir(source)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	stem := filesystem.Stem(source)
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if path != source && entry.Type().IsRegular() && IsSource(paths, path) &&
			strings.EqualFold(filesystem.Stem(path), stem) {
			return true, nil
		}
	}
	return false, nil
}
