package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"nabe/internal/config"
	"nabe/internal/store"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type recording struct {
	Path, Status, Output     string
	Size, OutputSize         int64
	NoXML, SharedXML, Recent bool
	outputInfo               fs.FileInfo
	fingerprint              store.Stamp
}

func (r recording) selectable() bool { return r.Status == "pending" || r.Status == "no-xml" }
func (r recording) canRedo() bool    { return r.Status == "done" && !r.Recent && !r.SharedXML }

func stem(path string) string { return strings.TrimSuffix(path, filepath.Ext(path)) }
func isVideo(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".mp4" || ext == ".flv"
}

var errNonRegular = errors.New("expected a regular file")

func regular(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%w: %s", errNonRegular, path)
	}
	return info, err
}

func optionalFile(path string) (fs.FileInfo, error) {
	info, err := regular(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return info, err
}

func checkPath(path string) error {
	resolved, err := config.ResolvePath(path)
	if err != nil {
		return err
	}
	if resolved != path {
		return fmt.Errorf("symlink path refused: %s", path)
	}
	return nil
}

const (
	indexConflict = 1 << iota
	indexBlocked
	indexOutputValid
	indexOutputInvalid
	indexOutputUnverified
)

func fingerprint(info fs.FileInfo) store.Stamp {
	if info == nil {
		return store.Stamp{}
	}
	return store.Stamp{Size: info.Size(), MTime: info.ModTime().UnixNano()}
}

func scopeRoots(c config.Settings) store.Roots {
	return store.Roots{Source: c.Source, Output: c.Output}
}

func relativeKey(root, path string) string {
	rel, _ := filepath.Rel(root, path)
	if rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

func indexedRecording(c config.Settings, f store.File, out fs.FileInfo, cutoff time.Time) recording {
	r := recording{Path: filepath.Join(c.Source, filepath.FromSlash(f.Path)), Size: f.Input.Size,
		SharedXML: f.Flags&indexConflict != 0, NoXML: f.XML.Size == 0, fingerprint: f.Input, outputInfo: out}
	r.Recent = f.Input.MTime > cutoff.UnixNano() || (f.XML != (store.Stamp{}) && f.XML.MTime > cutoff.UnixNano())
	switch {
	case r.SharedXML:
		r.Status = "conflict"
	case f.Flags&(indexBlocked|indexOutputInvalid|indexOutputUnverified) != 0:
		r.Status = "blocked"
	case f.Flags&indexOutputValid != 0:
		r.Status, r.OutputSize = "done", f.Out.Size
		r.Output, _ = c.OutputPath(r.Path)
	case r.Recent:
		r.Status = "recent"
	case r.NoXML:
		r.Status = "no-xml"
	default:
		r.Status = "pending"
	}
	return r
}

type outputProbe func(context.Context, string) (bool, error)

func walkRecordings(ctx context.Context, c config.Settings, directory string, old store.Snapshot, rebuild bool,
	probe outputProbe, observe func(store.File, recording)) (string, error) {
	if !config.Contains(c.Source, directory) {
		return "", fmt.Errorf("scan directory is outside the source root: %s", directory)
	}
	volume, err := filesystems(c.Source, c.Output)
	if err != nil {
		return "", err
	}
	if old.Volume != "" && old.Volume != volume {
		return "", store.ErrVolumeChanged
	}
	if err := checkPath(directory); err != nil {
		return "", err
	}
	root, err := os.Stat(directory)
	if err != nil {
		return "", err
	}
	if !root.IsDir() {
		return "", fmt.Errorf("not a directory: %s", directory)
	}
	if err := checkPath(c.Output); err != nil {
		return "", err
	}
	output, err := scanOutputRoot(c.Output)
	if err != nil {
		return "", err
	}
	if output == nil {
		for _, f := range old.Files {
			if f.Out != (store.Stamp{}) {
				return "", fmt.Errorf("previously indexed output directory is unavailable: %s", c.Output)
			}
		}
	}
	cutoff := time.Now().Add(-c.MinimumAge)
	var scanFolder func(string) error
	scanFolder = func(path string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		var dirs []string
		var videos []fs.DirEntry
		counts := make(map[string]int)
		xmlNames := make(map[string]bool)
		for _, entry := range entries {
			if entry.IsDir() {
				dirs = append(dirs, filepath.Join(path, entry.Name()))
			}
			if strings.EqualFold(filepath.Ext(entry.Name()), ".xml") {
				xmlNames[strings.ToLower(entry.Name())] = true
			}
			if entry.Type().IsRegular() && isVideo(entry.Name()) {
				videos = append(videos, entry)
				counts[strings.ToLower(stem(entry.Name()))]++
			}
		}
		var names map[string]string
		var reservedOutput bool
		if len(videos) > 0 {
			sample, err := c.OutputPath(filepath.Join(path, videos[0].Name()))
			reservedOutput = err != nil
			if !reservedOutput && output != nil {
				names, err = outputNames(filepath.Dir(sample))
				if err != nil {
					return err
				}
			}
		}
		for _, entry := range videos {
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			name := filepath.Join(path, entry.Name())
			f := store.File{Path: relativeKey(c.Source, name), Input: fingerprint(info)}
			xmlPath := stem(name) + ".xml"
			if xmlNames[strings.ToLower(filepath.Base(xmlPath))] {
				xml, xmlErr := optionalFile(xmlPath)
				if xmlErr != nil && !errors.Is(xmlErr, errNonRegular) {
					return xmlErr
				}
				if xmlErr != nil {
					f.Flags = indexBlocked
				}
				f.XML = fingerprint(xml)
			}
			var out fs.FileInfo
			switch {
			case counts[strings.ToLower(stem(entry.Name()))] > 1:
				f.Flags = indexConflict
			case reservedOutput || f.Flags&indexBlocked != 0:
				f.Flags = indexBlocked
			default:
				final, err := c.OutputPath(name)
				if err != nil {
					return err
				}
				expected := filepath.Base(final)
				if present, exists := names[strings.ToLower(expected)]; exists {
					if present != expected {
						f.Flags = indexBlocked
					} else {
						out, err = regular(final)
						switch {
						case errors.Is(err, errNonRegular):
							f.Flags = indexBlocked
						case err != nil:
							return err
						default:
							f.Out = fingerprint(out)
							before := old.Files[f.Path]
							switch {
							case os.SameFile(info, out):
								f.Flags = indexBlocked
							case (!rebuild || probe == nil) && before.Out == f.Out && before.Flags&(indexOutputValid|indexOutputInvalid) != 0:
								f.Flags = before.Flags & (indexOutputValid | indexOutputInvalid)
							case probe == nil:
								// Preserve cached verdicts above and treat unverified outputs as blocked.
								f.Flags = indexOutputUnverified
							default:
								valid, err := probe(ctx, final)
								if err != nil {
									return err
								}
								if err := unchanged(final, out); err != nil {
									return err
								}
								f.Flags = indexOutputInvalid
								if valid {
									f.Flags = indexOutputValid
								}
							}
						}
					}
				}
			}
			observe(f, indexedRecording(c, f, out, cutoff))
		}
		for _, dir := range dirs {
			if err := scanFolder(dir); err != nil {
				return err
			}
		}
		return nil
	}
	if err := scanFolder(directory); err != nil {
		return "", err
	}
	current, err := filesystems(c.Source, c.Output)
	if err != nil {
		return "", err
	}
	if current != volume {
		return "", store.ErrVolumeChanged
	}
	after, err := os.Stat(directory)
	if err != nil {
		return "", err
	}
	if !os.SameFile(root, after) {
		return "", fmt.Errorf("source directory changed during scan: %s", directory)
	}
	outAfter, err := scanOutputRoot(c.Output)
	if err != nil {
		return "", err
	}
	if (output == nil) != (outAfter == nil) || (output != nil && !os.SameFile(output, outAfter)) {
		return "", fmt.Errorf("output directory changed during scan: %s", c.Output)
	}
	return volume, ctx.Err()
}

func scanOutputRoot(path string) (fs.FileInfo, error) {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err == nil && !info.IsDir() {
		err = fmt.Errorf("not a directory: %s", path)
	}
	return info, err
}

func conflictInDirectory(source string) (bool, error) {
	entries, err := os.ReadDir(filepath.Dir(source))
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Name() != filepath.Base(source) && entry.Type().IsRegular() && isVideo(entry.Name()) &&
			strings.EqualFold(stem(entry.Name()), stem(filepath.Base(source))) {
			return true, nil
		}
	}
	return false, nil
}

func outputNames(path string) (map[string]string, error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(entries))
	for _, entry := range entries {
		key := strings.ToLower(entry.Name())
		if _, duplicate := names[key]; duplicate {
			names[key] = ""
		} else {
			names[key] = entry.Name()
		}
	}
	return names, nil
}
