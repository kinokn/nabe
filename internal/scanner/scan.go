package scanner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"nabe/internal/config"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/store"
)

// These bits are stored in SQLite.
const (
	indexConflict = 1 << iota
	indexBlocked
	indexOutputValid
	indexOutputInvalid
	_
	indexXMLPresent
	indexXMLConflict
	indexOutputPresent
)

func indexedRecording(c config.Settings, f store.File, cutoff time.Time) recording.Recording {
	path := filepath.Join(c.Source, filepath.FromSlash(f.Path))
	r := recording.Recording{
		Path:     path,
		Source:   recording.File{Path: path, Stamp: f.Input},
		Conflict: f.Flags&indexConflict != 0,
		Blocked:  f.Flags&indexBlocked != 0,
		Recent:   f.Input.MTime > cutoff.UnixNano(),
	}
	if f.XML != (filesystem.Stamp{}) || f.Flags&indexXMLPresent != 0 {
		r.Danmaku = recording.Danmaku{
			File:  recording.File{Path: filesystem.Stem(path) + ".xml", Stamp: f.XML},
			State: danmakuState(f.XML),
		}
		r.Danmaku.Recent = f.XML.MTime > cutoff.UnixNano()
	}
	if f.Flags&indexXMLConflict != 0 || (r.Conflict && r.Danmaku.Present()) {
		r.Danmaku.State = recording.DanmakuConflict
	}
	if f.Flags&indexOutputPresent != 0 {
		if out, err := c.OutputPath(path); err == nil {
			r.Output.File = recording.File{Path: out, Stamp: f.Out}
		}
	}
	switch {
	case f.Flags&indexOutputValid != 0:
		r.Output.Verification = recording.Verified
	case f.Flags&indexOutputInvalid != 0:
		r.Output.Verification = recording.Invalid
	}
	return r
}

func danmakuState(stamp filesystem.Stamp) recording.DanmakuState {
	if stamp.Size == 0 {
		return recording.DanmakuEmpty
	}
	return recording.DanmakuPresent
}

func unmatchedRecording(c config.Settings, key store.UnmatchedKey, stamp filesystem.Stamp, info fs.FileInfo) recording.Recording {
	root := c.Source
	if key.Kind == store.UnmatchedOutput {
		root = c.Output
	}
	path := filepath.Join(root, filepath.FromSlash(key.Path))
	file := recording.File{Path: path, Stamp: stamp, Info: info}
	if key.Kind == store.UnmatchedOutput {
		return recording.Recording{Path: path, Output: recording.Output{File: file}}
	}
	return recording.Recording{Path: path, Danmaku: recording.Danmaku{File: file, State: danmakuState(stamp), Recent: stamp.MTime > time.Now().Add(-c.MinimumAge()).UnixNano()}}
}

type outputProbe func(context.Context, string) (bool, error)

type walk struct {
	config  config.Settings
	old     store.Snapshot
	rebuild bool
	probe   outputProbe
	cutoff  time.Time

	files    store.Inventory
	records  []recording.Recording
	claimed  map[string]bool
	observed func(recording.Recording)
	mounts   filesystem.Mounts
}

func walkRecordings(ctx context.Context, c config.Settings, old store.Snapshot, rebuild bool,
	probe outputProbe, observed func(recording.Recording)) (*walk, string, error) {
	if err := c.Paths().Validate(); err != nil {
		return nil, "", err
	}
	if err := filesystem.CheckPath(c.Source); err != nil {
		return nil, "", err
	}
	mounts, err := filesystem.InspectMounts(c.Source, c.Output)
	if err != nil {
		return nil, "", err
	}
	if old.Volume != "" && old.Volume != mounts.Stable {
		return nil, "", store.ErrVolumeChanged
	}
	root, err := filesystem.OptionalDirectory(c.Source)
	if err != nil {
		return nil, "", err
	}
	if root == nil {
		return nil, "", fmt.Errorf("scan directory is unavailable: %w", &fs.PathError{Op: "stat", Path: c.Source, Err: fs.ErrNotExist})
	}
	output, err := filesystem.OptionalDirectory(c.Output)
	if err != nil {
		return nil, "", err
	}
	if output == nil && hadOutputs(old) {
		return nil, "", fmt.Errorf("previously indexed output directory is unavailable: %s", c.Output)
	}
	w := &walk{
		config: c, old: old, rebuild: rebuild, probe: probe, cutoff: time.Now().Add(-c.MinimumAge()),
		files: store.Inventory{Files: make(map[string]store.File, len(old.Files)),
			Unmatched: make(map[store.UnmatchedKey]filesystem.Stamp, len(old.Unmatched))},
		claimed: make(map[string]bool), observed: observed, mounts: mounts,
	}
	if err := w.scanFolder(ctx, c.Source); err != nil {
		return nil, "", err
	}
	if !c.Paths().InPlace() && output != nil {
		if err := w.walkUnmatchedOutputs(ctx, c.Output); err != nil {
			return nil, "", err
		}
	}
	current, err := filesystem.InspectMounts(c.Source, c.Output)
	if err != nil {
		return nil, "", err
	}
	if current != mounts {
		return nil, "", store.ErrVolumeChanged
	}
	if err := filesystem.SameDirectory(c.Source, root); err != nil {
		return nil, "", err
	}
	if err := filesystem.SameDirectory(c.Output, output); err != nil {
		return nil, "", err
	}
	return w, mounts.Stable, ctx.Err()
}

func hadOutputs(old store.Snapshot) bool {
	for _, f := range old.Files {
		if f.Flags&indexOutputPresent != 0 {
			return true
		}
	}
	for key := range old.Unmatched {
		if key.Kind == store.UnmatchedOutput {
			return true
		}
	}
	return false
}

func (w *walk) scanFolder(ctx context.Context, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c := w.config
	if err := filesystem.CheckPath(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var dirs, videos, xmlFiles, outputs []string
	counts := make(map[string]int)
	xmlNames := make(map[string]string)
	var outputNames map[string]string
	if c.Paths().InPlace() {
		outputNames = make(map[string]string, len(entries))
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if outputNames != nil {
			key := strings.ToLower(entry.Name())
			if _, duplicate := outputNames[key]; duplicate {
				outputNames[key] = ""
			} else {
				outputNames[key] = entry.Name()
			}
			if entry.Type().IsRegular() && recording.IsInPlaceOutput(path) {
				outputs = append(outputs, path)
			}
		}
		switch {
		case entry.IsDir():
			dirs = append(dirs, path)
		case entry.Type().IsRegular() && recording.IsSource(c.Paths(), path):
			videos = append(videos, path)
			counts[foldedStem(path)]++
		}
		if strings.EqualFold(filepath.Ext(path), ".xml") {
			key := strings.ToLower(path)
			if _, exists := xmlNames[key]; exists {
				xmlNames[key] = ""
			} else {
				xmlNames[key] = path
			}
			if entry.Type().IsRegular() {
				xmlFiles = append(xmlFiles, path)
			}
		}
	}
	if len(videos) != 0 && !c.Paths().InPlace() {
		outDir, err := c.Paths().OutputDir(dir)
		if err != nil {
			return err
		}
		outputNames, err = filesystem.Names(outDir)
		if err != nil {
			return err
		}
	}
	for _, path := range videos {
		if err := w.scanSource(ctx, path, outputNames, xmlNames, counts); err != nil {
			return err
		}
	}
	for _, path := range xmlFiles {
		if !w.claimed[path] {
			if err := w.addUnmatched(path, c.Source, store.UnmatchedDanmaku); err != nil {
				return err
			}
		}
	}
	for _, path := range outputs {
		if !w.claimed[path] {
			if err := w.addUnmatched(path, c.Output, store.UnmatchedOutput); err != nil {
				return err
			}
		}
	}
	for _, path := range dirs {
		if err := w.scanFolder(ctx, path); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func foldedStem(path string) string {
	return strings.ToLower(filesystem.Stem(filepath.Base(path)))
}

func (w *walk) scanSource(ctx context.Context, path string, outputNames, xmlNames map[string]string, counts map[string]int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := filesystem.Regular(path)
	if err != nil {
		return err
	}
	f := store.File{Path: filesystem.RelativeKey(w.config.Source, path), Input: filesystem.Fingerprint(info)}
	if counts[foldedStem(path)] > 1 {
		f.Flags |= indexConflict
	}
	xmlPath := filesystem.Stem(path) + ".xml"
	var xml fs.FileInfo
	if present, exists := xmlNames[strings.ToLower(xmlPath)]; exists {
		switch {
		case present != xmlPath:
			f.Flags |= indexXMLConflict
		default:
			xml, err = filesystem.Regular(xmlPath)
			if errors.Is(err, filesystem.ErrNonRegular) {
				f.Flags |= indexXMLConflict
				xml = nil
			} else if err != nil {
				return err
			} else {
				w.claimed[xmlPath] = f.Flags&indexConflict == 0
				f.Flags |= indexXMLPresent
				f.XML = filesystem.Fingerprint(xml)
			}
		}
	}
	var out fs.FileInfo
	if f.Flags&(indexConflict|indexBlocked) == 0 {
		final, err := w.config.OutputPath(path)
		if err != nil {
			return err
		}
		out, err = w.matchOutput(ctx, &f, final, outputNames, info)
		if err != nil {
			return err
		}
	}
	r := indexedRecording(w.config, f, w.cutoff)
	r.Source.Info, r.Danmaku.Info, r.Output.Info = info, xml, out
	w.files.Files[f.Path] = f
	w.observe(r)
	return nil
}

func (w *walk) matchOutput(ctx context.Context, f *store.File, path string, names map[string]string, source fs.FileInfo) (fs.FileInfo, error) {
	base := filepath.Base(path)
	name, exists := names[strings.ToLower(base)]
	if !exists {
		return nil, nil
	}
	if name != base {
		f.Flags |= indexBlocked
		return nil, nil
	}
	out, err := filesystem.Regular(path)
	if errors.Is(err, filesystem.ErrNonRegular) {
		f.Flags |= indexBlocked
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	w.claimed[path] = true
	f.Out = filesystem.Fingerprint(out)
	f.Flags |= indexOutputPresent
	before := w.old.Files[f.Path]
	switch {
	case os.SameFile(source, out):
		f.Flags |= indexBlocked
	case (!w.rebuild || w.probe == nil) && before.Out == f.Out && before.Flags&(indexOutputValid|indexOutputInvalid) != 0:
		f.Flags |= before.Flags & (indexOutputValid | indexOutputInvalid)
	case w.probe != nil:
		if err := filesystem.CheckPath(path); err != nil {
			return nil, err
		}
		valid, err := w.probe(ctx, path)
		if err != nil {
			return nil, err
		}
		if err := filesystem.Unchanged(path, out); err != nil {
			return nil, err
		}
		if valid {
			f.Flags |= indexOutputValid
		} else {
			f.Flags |= indexOutputInvalid
		}
	}
	return out, nil
}

func (w *walk) addUnmatched(path, root string, kind store.UnmatchedKind) error {
	info, err := filesystem.Regular(path)
	if err != nil {
		return err
	}
	key := store.UnmatchedKey{Path: filesystem.RelativeKey(root, path), Kind: kind}
	stamp := filesystem.Fingerprint(info)
	w.files.Unmatched[key] = stamp
	w.observe(unmatchedRecording(w.config, key, stamp, info))
	return nil
}

func (w *walk) walkUnmatchedOutputs(ctx context.Context, dir string) error {
	info, err := filesystem.OptionalDirectory(dir)
	if err != nil || info == nil {
		return err
	}
	c := w.config
	return filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return filesystem.CheckPath(path)
		}
		if !entry.Type().IsRegular() || !recording.IsOutput(path) || w.claimed[path] {
			return nil
		}
		return w.addUnmatched(path, c.Output, store.UnmatchedOutput)
	})
}

func (w *walk) observe(r recording.Recording) {
	r.Mounts = w.mounts
	w.records = append(w.records, r)
	if w.observed != nil {
		w.observed(r)
	}
}
