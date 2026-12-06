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
	"nabe/internal/deps"
	"nabe/internal/filesystem"
	"nabe/internal/recording"
	"nabe/internal/store"
)

// Keep the first five flags stable for existing index rows.
const (
	indexConflict = 1 << iota
	indexBlocked
	indexOutputValid
	indexOutputInvalid
	indexOutputUnverified
	indexXMLPresent
	indexXMLConflict
	indexOutputPresent
)

func Roots(c config.Settings) store.Roots {
	return store.Roots{Source: c.Source, Output: c.Output}
}

func LegacyOutputs(source, final string) [3]string {
	var paths [3]string
	for i, codec := range deps.VideoCodecs() {
		paths[i] = filepath.Join(filepath.Dir(final), filepath.Base(source)+"."+string(codec)+".mp4")
	}
	return paths
}

func IsSource(c config.Settings, path string) bool {
	return filesystem.Contains(c.Source, path) && recording.IsVideo(path) &&
		(!c.Paths().InPlace() || (!recording.IsInPlaceOutput(path) && !isPartial(path) &&
			!c.Paths().Reserved(filepath.Dir(path))))
}

func isPartial(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".partial.mp4")
}

// ConflictInDirectory is also used just before processing a source or deleting shared XML.
func ConflictInDirectory(c config.Settings, source string) (bool, error) {
	entries, err := os.ReadDir(filepath.Dir(source))
	if err != nil {
		return false, err
	}
	stem := filesystem.Stem(source)
	for _, entry := range entries {
		path := filepath.Join(filepath.Dir(source), entry.Name())
		if path != source && entry.Type().IsRegular() && IsSource(c, path) &&
			strings.EqualFold(filesystem.Stem(path), stem) {
			return true, nil
		}
	}
	return false, nil
}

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
		r.Recent = r.Recent || f.XML.MTime > cutoff.UnixNano()
	}
	if f.Flags&indexXMLConflict != 0 || (r.Conflict && r.Danmaku.Present()) {
		r.Danmaku.State = recording.DanmakuConflict
	}
	if f.Out != (filesystem.Stamp{}) || f.Flags&(indexOutputPresent|indexOutputValid|indexOutputInvalid|indexOutputUnverified) != 0 {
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
	return recording.Recording{Path: path, Danmaku: recording.Danmaku{File: file, State: danmakuState(stamp)}}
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
	progress func(int)
}

func walkRecordings(ctx context.Context, c config.Settings, directory string, old store.Snapshot, rebuild bool,
	probe outputProbe, progress func(int)) (*walk, string, error) {
	if !filesystem.Contains(c.Source, directory) {
		return nil, "", fmt.Errorf("scan directory is outside the source root: %s", directory)
	}
	if err := c.Paths().Validate(); err != nil {
		return nil, "", err
	}
	if c.Paths().InPlace() && c.Paths().Reserved(directory) {
		return nil, "", fmt.Errorf("reserved output directory: %s", directory)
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
	root, err := filesystem.OptionalDirectory(directory)
	if err != nil {
		return nil, "", err
	}
	if root == nil {
		return nil, "", fmt.Errorf("scan directory is unavailable: %w", &fs.PathError{Op: "stat", Path: directory, Err: fs.ErrNotExist})
	}
	output, err := filesystem.OptionalDirectory(c.Output)
	if err != nil {
		return nil, "", err
	}
	if output == nil && hadOutputs(old) {
		return nil, "", fmt.Errorf("previously indexed output directory is unavailable: %s", c.Output)
	}
	w := &walk{
		config: c, old: old, rebuild: rebuild, probe: probe, cutoff: time.Now().Add(-c.MinimumAge),
		files: store.Inventory{Files: make(map[string]store.File, len(old.Files)),
			Unmatched: make(map[store.UnmatchedKey]filesystem.Stamp, len(old.Unmatched))},
		claimed: make(map[string]bool), progress: progress,
	}
	if err := w.scanFolder(ctx, directory); err != nil {
		return nil, "", err
	}
	if outputDir, err := c.Paths().OutputDir(directory); err == nil && output != nil {
		if err := w.walkUnmatchedOutputs(ctx, outputDir); err != nil {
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
	if err := filesystem.SameDirectory(directory, root); err != nil {
		return nil, "", err
	}
	if err := filesystem.SameDirectory(c.Output, output); err != nil {
		return nil, "", err
	}
	return w, mounts.Stable, ctx.Err()
}

func hadOutputs(old store.Snapshot) bool {
	for _, f := range old.Files {
		if f.Out != (filesystem.Stamp{}) || f.Flags&indexOutputPresent != 0 {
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
	if c.Paths().InPlace() && c.Paths().Reserved(dir) {
		return nil
	}
	if err := filesystem.CheckPath(dir); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var dirs, videos, xmlFiles []string
	counts := make(map[string]int)
	xmlNames := make(map[string]string)
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		switch {
		case entry.IsDir():
			dirs = append(dirs, path)
		case entry.Type().IsRegular() && IsSource(c, path):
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
	outDir, reserved := c.Paths().OutputDir(dir)
	var outputNames map[string]string
	if reserved == nil && len(videos) != 0 {
		outputNames, err = filesystem.Names(outDir)
		if err != nil {
			return err
		}
	}
	for _, path := range videos {
		if err := w.scanSource(ctx, path, outputNames, xmlNames, counts, reserved != nil); err != nil {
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

func (w *walk) scanSource(ctx context.Context, path string, outputNames, xmlNames map[string]string, counts map[string]int, reserved bool) error {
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
			f.Flags |= indexXMLConflict | indexBlocked
		default:
			xml, err = filesystem.Regular(xmlPath)
			if errors.Is(err, filesystem.ErrNonRegular) {
				f.Flags |= indexXMLConflict | indexBlocked
				xml = nil
			} else if err != nil {
				return err
			} else {
				w.claimed[xmlPath] = true
				f.Flags |= indexXMLPresent
				f.XML = filesystem.Fingerprint(xml)
			}
		}
	}
	if reserved {
		f.Flags |= indexBlocked
	}
	var out fs.FileInfo
	var legacy []recording.File
	if f.Flags&(indexConflict|indexBlocked) == 0 {
		final, err := w.config.OutputPath(path)
		if err != nil {
			return err
		}
		out, err = w.matchOutput(ctx, &f, final, outputNames, info)
		if err != nil {
			return err
		}
		if !w.config.Paths().InPlace() {
			for _, candidate := range LegacyOutputs(path, final) {
				base := filepath.Base(candidate)
				if outputNames[strings.ToLower(base)] != base || counts[foldedStem(base)] != 0 {
					continue
				}
				legacyInfo, err := filesystem.Regular(candidate)
				if errors.Is(err, filesystem.ErrNonRegular) {
					continue
				}
				if err != nil {
					return err
				}
				w.claimed[candidate] = true
				if !os.SameFile(info, legacyInfo) {
					legacy = append(legacy, recording.File{Path: candidate, Stamp: filesystem.Fingerprint(legacyInfo), Info: legacyInfo})
				}
			}
		}
	}
	r := indexedRecording(w.config, f, w.cutoff)
	r.Source.Info, r.Danmaku.Info, r.Output.Info, r.OtherOutputs = info, xml, out, legacy
	w.files.Files[f.Path] = f
	w.records = append(w.records, r)
	if w.progress != nil {
		w.progress(len(w.records))
	}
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
	case w.probe == nil:
		f.Flags |= indexOutputUnverified
	default:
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
	w.records = append(w.records, unmatchedRecording(w.config, key, stamp, info))
	if w.progress != nil {
		w.progress(len(w.records))
	}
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
		if entry.IsDir() && path == filepath.Join(c.Output, filesystem.RootNamespace) {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			return filesystem.CheckPath(path)
		}
		if !entry.Type().IsRegular() || !recording.IsOutput(path) || w.claimed[path] ||
			(c.Paths().InPlace() && !recording.IsInPlaceOutput(path)) {
			return nil
		}
		return w.addUnmatched(path, c.Output, store.UnmatchedOutput)
	})
}
