package recording

import (
	"io/fs"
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
	State DanmakuState
}

// Recording represents a source and its companions, or an unmatched output or XML.
// Batch task status and history are independent of these observations.
type Recording struct {
	Path         string
	Source       File
	Danmaku      Danmaku
	Output       Output
	OtherOutputs []File
	Recent       bool
	Conflict     bool
	Blocked      bool
}

func (r Recording) OutputOnly() bool  { return !r.Source.Present() && r.Output.Present() }
func (r Recording) DanmakuOnly() bool { return !r.Source.Present() && r.Danmaku.Present() }

func (r Recording) Selectable() bool {
	return r.Source.Present() && !r.Conflict && !r.Blocked && !r.Recent && !r.Output.Present()
}

func (r Recording) CanRedo() bool {
	return r.Source.Present() && !r.Conflict && !r.Blocked && !r.Recent && r.Output.Verification == Verified
}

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
