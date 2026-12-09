package scanner

import (
	"context"
	"errors"
	"fmt"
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

// Updates are called serially. Cached is called before filesystem access,
// followed by Directory and Discovered during the walk, then Probed whenever
// a probe status is saved. A failed scan can leave partial observations.
type Updates struct {
	Cached     func(store.Snapshot)
	Directory  func(string)
	Discovered func(fileindex.File)
	Probed     func(fileindex.File)
}

func (i *Index) Refresh(ctx context.Context, directory, tool string, updates Updates) (map[string]fileindex.File, error) {
	old, err := i.db.Load(ctx, directory)
	if err != nil {
		return nil, err
	}
	if updates.Cached != nil {
		updates.Cached(old)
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
	if err := w.discover(ctx, updates.Directory, func(f fileindex.File) {
		if cached, ok := old.Files[f.RelativePath]; ok && cached.Kind == f.Kind && cached.Stamp == f.Stamp {
			f.ProbeStatus, f.Media, f.ProbeError = cached.ProbeStatus, cached.Media, cached.ProbeError
		}
		found[f.RelativePath] = f
		if updates.Discovered != nil {
			updates.Discovered(f)
		}
	}); err != nil {
		return nil, err
	}
	if err := w.verify(ctx, found); err != nil {
		return nil, err
	}
	// An empty first scan cannot establish that the intended filesystem is mounted.
	if len(found) == 0 && old.Revision == 0 {
		return found, nil
	}
	revision, err := i.db.SaveDiscovery(ctx, directory, mounts.Stable, old, found)
	if err != nil {
		return nil, err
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

type probeResult struct {
	file fileindex.File
	err  error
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
	results := make(chan probeResult)
	var workers sync.WaitGroup
	count := min(probeConcurrency, len(pending))
	workers.Add(count)
	for worker := range count {
		go func() {
			defer workers.Done()
			for idx := worker; idx < len(pending) && ctx.Err() == nil; idx += count {
				f, err := i.probeFile(ctx, tool, pending[idx])
				select {
				case results <- probeResult{f, err}:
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
	for r := range results {
		if firstErr != nil || ctx.Err() != nil {
			continue
		}
		if r.err != nil {
			firstErr = r.err
			cancel()
			continue
		}
		if err := i.db.SaveProbe(ctx, directory, revision, r.file); err != nil {
			firstErr = err
			cancel()
			continue
		}
		found[r.file.RelativePath] = r.file
		if publish != nil {
			publish(r.file)
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

func (i *Index) probeFile(ctx context.Context, tool string, f fileindex.File) (fileindex.File, error) {
	select {
	case i.slots <- struct{}{}:
		defer func() { <-i.slots }()
	case <-ctx.Done():
		return f, ctx.Err()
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
		return f, nil
	}
	info, err := media.Probe(ctx, tool, f.Path)
	if ctx.Err() != nil {
		return f, ctx.Err()
	}
	if !matches() {
		f.Confirmed = false
		return f, nil
	}
	f.ProbeStatus, f.Media, f.ProbeError = fileindex.Ready, &info, ""
	if err != nil {
		f.ProbeStatus, f.Media, f.ProbeError = fileindex.Failed, nil, err.Error()
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && errors.Is(err, os.ErrNotExist) {
			f.ProbeStatus, f.ProbeError = fileindex.Pending, ""
		}
	}
	return f, nil
}
