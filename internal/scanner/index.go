package scanner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"sync"

	"nabe/internal/fileindex"
	"nabe/internal/filesystem"
	"nabe/internal/media"
	"nabe/internal/store"
)

const probeConcurrency = 2

var ErrVolumeChanged = errors.New("working directory filesystem changed")

type Index struct {
	db    *store.Store
	slots chan struct{}
}

func NewIndex(db *store.Store) *Index {
	return &Index{db: db, slots: make(chan struct{}, probeConcurrency)}
}

// Updates run serially: cache, verified discovery, then each saved probe.
// Callback maps belong to the recipient. Media metadata is shared read-only.
type Updates struct {
	Cached     func(map[string]fileindex.File)
	Discovered func(map[string]fileindex.File, []string)
	Probed     func(fileindex.File)
}

func (i *Index) Refresh(ctx context.Context, directory, tool string, updates Updates) (map[string]fileindex.File, error) {
	old, err := i.db.Load(ctx, directory)
	if err != nil {
		return nil, err
	}
	if updates.Cached != nil {
		updates.Cached(maps.Clone(old.Files))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := filesystem.CheckDirectory(directory); err != nil {
		return nil, err
	}
	root, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !root.IsDir() {
		return nil, fmt.Errorf("not a directory: %s", directory)
	}
	mounts, err := filesystem.InspectMounts(directory)
	if err != nil {
		return nil, err
	}
	if old.Volume != "" && old.Volume != mounts.Stable {
		return nil, ErrVolumeChanged
	}

	w := walk{root: directory, start: root, mounts: mounts}
	found := make(map[string]fileindex.File, len(old.Files))
	if err := w.discover(ctx, func(f fileindex.File) {
		if cached, ok := old.Files[f.RelativePath]; ok && cached.Kind == f.Kind && cached.Stamp == f.Stamp {
			f.ProbeStatus, f.Media, f.ProbeError = cached.ProbeStatus, cached.Media, cached.ProbeError
		}
		found[f.RelativePath] = f
	}); err != nil {
		return nil, err
	}
	if err := w.verify(ctx, found); err != nil {
		return nil, err
	}
	// An empty first scan cannot establish that the intended filesystem is mounted.
	empty := len(found) == 0 && old.Revision == 0
	var revision int64
	if !empty {
		revision, err = i.db.SaveDiscovery(ctx, directory, mounts.Stable, old, found)
		if err != nil {
			return nil, err
		}
	}
	if updates.Discovered != nil {
		folders := make([]string, 0, len(w.dirs)-1)
		for path := range w.dirs {
			if path != directory {
				folders = append(folders, path)
			}
		}
		updates.Discovered(maps.Clone(found), folders)
	}
	if empty {
		return found, nil
	}

	// A missing executable leaves new files pending and keeps cached results.
	if tool != "" {
		tool, err = exec.LookPath(tool)
		if err == nil {
			if err := i.probeFiles(ctx, directory, tool, revision, found, updates.Probed); err != nil {
				return nil, err
			}
		}
	}
	if err := w.verify(ctx, found); err != nil {
		return nil, err
	}
	// Keep unobserved entries if any phase is cancelled or the filesystem
	// cannot be verified. Discovery and completed probe updates can be reused.
	if err := i.db.Prune(ctx, directory, revision, old, found); err != nil {
		return nil, err
	}
	return found, nil
}

func (i *Index) probeFiles(ctx context.Context, directory, tool string, revision int64,
	found map[string]fileindex.File, publish func(fileindex.File)) error {
	var pending []fileindex.File
	for _, file := range found {
		if file.Kind == fileindex.Video && file.Media == nil {
			pending = append(pending, file)
		}
	}

	if len(pending) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan fileindex.File)
	var workers sync.WaitGroup
	count := min(probeConcurrency, len(pending))
	workers.Add(count)
	for worker := range count {
		go func() {
			defer workers.Done()
			for idx := worker; idx < len(pending) && ctx.Err() == nil; idx += count {
				file := i.probeFile(ctx, tool, pending[idx])
				select {
				case results <- file:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		workers.Wait()
		close(results)
	}()

	var firstErr error
	for file := range results {
		if firstErr != nil || ctx.Err() != nil {
			continue
		}
		if err := i.db.SaveProbe(ctx, directory, revision, file); err != nil {
			firstErr = err
			cancel()
			continue
		}
		found[file.RelativePath] = file
		if publish != nil {
			publish(file)
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

func (i *Index) probeFile(ctx context.Context, tool string, f fileindex.File) fileindex.File {
	select {
	case i.slots <- struct{}{}:
		defer func() { <-i.slots }()
	case <-ctx.Done():
		return f
	}
	matches := func() bool {
		stamp, err := filesystem.ReadStamp(f.Path)
		return err == nil && stamp == f.Stamp
	}
	// Keep the discovery fingerprint if the file changes or cannot be rechecked.
	// The next walk can confirm the new attributes; other probes can continue.
	f.ProbeStatus, f.Media, f.ProbeError = fileindex.Pending, nil, ""
	if !matches() {
		f.Confirmed = false
		return f
	}
	info, err := media.Probe(ctx, tool, f.Path)
	if ctx.Err() != nil {
		return f
	}
	if !matches() {
		f.Confirmed = false
		return f
	}
	f.ProbeStatus, f.Media, f.ProbeError = fileindex.Ready, &info, ""
	if err != nil {
		f.ProbeStatus, f.Media, f.ProbeError = fileindex.Failed, nil, err.Error()
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && errors.Is(err, os.ErrNotExist) {
			f.ProbeStatus, f.ProbeError = fileindex.Pending, ""
		}
	}
	return f
}
