package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nabe/internal/config"
	"nabe/internal/deps"
	"nabe/internal/store"

	tea "github.com/charmbracelet/bubbletea"
)

type fileIndex struct {
	settings config.Settings
	once     sync.Once
	db       *store.Store
	err      error
	probes   chan struct{}
}

func (i *fileIndex) open() (*store.Store, error) {
	i.once.Do(func() {
		c := i.settings
		path, err := config.ResolvePath(c.DatabaseFile)
		if err != nil {
			i.err = err
			return
		}
		if config.Contains(c.Source, path) || config.Contains(c.Output, path) {
			i.err = fmt.Errorf("database must be outside the recording and output directories: %s", path)
			return
		}
		if err := localDatabase(path); err != nil {
			i.err = err
			return
		}
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			i.err = err
			return
		}
		// Recovery is best-effort when another Nabe batch holds the lock.
		ctx := context.Background()
		i.db, i.err = store.Open(ctx, path)
		if i.err == nil {
			if lock, err := lockBatch(c); err == nil {
				defer lock.Close()
				i.err = i.db.Recover(ctx)
			}
		}
	})
	return i.db, i.err
}

type scanMsg struct {
	tree     *node
	index    map[string]*node
	history  []store.Task
	count    int
	done     bool
	err      error
	cacheErr error
}

func (i *fileIndex) scan(ctx context.Context, c config.Settings, directory string, rebuild bool, results chan<- scanMsg) {
	defer close(results)
	send := func(msg scanMsg) bool {
		select {
		case results <- msg:
			return true
		case <-ctx.Done():
			return false
		}
	}
	db, cacheErr := i.open()
	if err := ctx.Err(); err != nil {
		return
	}
	roots, prefix := scopeRoots(c), relativeKey(c.Source, directory)
	var old store.Snapshot
	var tasks []store.Task
	if db != nil {
		var err error
		old, err = db.Load(ctx, roots, prefix)
		if err != nil {
			cacheErr = err
			db = nil // A failed read cannot provide the baseline for a write.
		} else {
			tasks, err = db.Latest(ctx, roots, prefix)
			if err != nil {
				cacheErr = err
			}
		}
	}
	cutoff := time.Now().Add(-c.MinimumAge)
	cached := make([]recording, 0, len(old.Files))
	for _, f := range old.Files {
		cached = append(cached, indexedRecording(c, f, nil, cutoff))
	}
	tree, index := makeTree(directory, cached)
	if !send(scanMsg{tree: tree, index: index, history: tasks, cacheErr: cacheErr}) {
		return
	}

	files := make([]store.File, 0, len(old.Files))
	recordings := make([]recording, 0, len(old.Files))
	last := time.Now()
	var validateOutput outputProbe = func(ctx context.Context, path string) (bool, error) {
		info, err := i.probe(ctx, c, path)
		if err != nil {
			message := err.Error()
			// Structural media errors can be cached. Operational errors abort reconciliation.
			if strings.Contains(message, "Invalid data found when processing input") || strings.Contains(message, "moov atom not found") {
				return false, nil
			}
			return false, fmt.Errorf("probe output %s: %w", path, err)
		}
		video := info.video()
		return deps.VideoCodec(video.Codec).Encoder() != "", nil
	}
	if c.Tool("ffprobe") == "" {
		validateOutput = nil
	}
	volume, err := walkRecordings(ctx, c, directory, old, rebuild, validateOutput, func(file store.File, r recording) {
		if !r.outputOnly {
			files = append(files, file)
		}
		recordings = append(recordings, r)
		if time.Since(last) >= 200*time.Millisecond {
			send(scanMsg{count: len(files)})
			last = time.Now()
		}
	})
	if err != nil {
		send(scanMsg{done: true, err: err})
		return
	}
	// A first empty scan provides no evidence that an empty mountpoint is the intended filesystem.
	if db != nil && (old.Volume != "" || len(files) > 0) {
		err = db.Reconcile(ctx, roots, prefix, volume, old, files, rebuild)
		if errors.Is(err, store.ErrScanChanged) || errors.Is(err, store.ErrVolumeChanged) {
			send(scanMsg{done: true, err: err})
			return
		}
		if err != nil {
			cacheErr = err
		}
	}
	tree, index = makeTree(directory, recordings)
	send(scanMsg{tree: tree, index: index, done: true, cacheErr: cacheErr})
}

func (i *fileIndex) probe(ctx context.Context, c config.Settings, path string) (mediaInfo, error) {
	select {
	case i.probes <- struct{}{}:
		defer func() { <-i.probes }()
	case <-ctx.Done():
		return mediaInfo{}, ctx.Err()
	}
	return inspectMedia(ctx, c, path)
}

func (i *fileIndex) sourceMedia(ctx context.Context, c config.Settings, r recording, online bool) (mediaInfo, error) {
	var info mediaInfo
	db, _ := i.open()
	roots, path := scopeRoots(c), relativeKey(c.Source, r.Path)
	if db != nil {
		data, err := db.Metadata(ctx, roots, path, r.fingerprint)
		if err == nil && len(data) != 0 && json.Unmarshal(data, &info) == nil {
			return info, nil
		}
	}
	if !online || c.Tool("ffprobe") == "" {
		return mediaInfo{}, nil
	}
	if err := checkPath(r.Path); err != nil {
		return info, err
	}
	before, err := regular(r.Path)
	if err != nil {
		return info, err
	}
	if fingerprint(before) != r.fingerprint {
		return info, fmt.Errorf("recording changed: %s", r.Path)
	}
	info, err = i.probe(ctx, c, r.Path)
	if err == nil {
		err = unchanged(r.Path, before)
	}
	if err == nil && db != nil {
		data, _ := json.Marshal(info)
		_ = db.SaveMetadata(ctx, roots, path, r.fingerprint, data)
	}
	return info, err
}

func (i *fileIndex) details(ctx context.Context, c config.Settings, r recording, online bool, generation uint64) tea.Cmd {
	return func() tea.Msg {
		result := detailMsg{path: r.Path, online: online, fingerprint: r.fingerprint, generation: generation}
		if online {
			select {
			case <-time.After(180 * time.Millisecond):
			case <-ctx.Done():
				return result
			}
		}
		result.info, result.err = i.sourceMedia(ctx, c, r, online)
		return result
	}
}
