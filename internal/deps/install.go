package deps

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"nabe/internal/filesystem"

	"github.com/ulikunitz/xz"
)

type Progress struct {
	Stage, Name string
	Done, Total int64
}

func MissingAssets(report Report) []Asset {
	var selected []Asset
	for _, asset := range Assets() {
		for _, member := range asset.Files {
			if !report[member.Name].Ready {
				selected = append(selected, asset)
				break
			}
		}
	}
	return selected
}

func (m Manager) activePath() string {
	return filepath.Join(m.Bin, ".nabe-dependencies.json")
}

func (m Manager) active() (map[string]string, error) {
	result := make(map[string]string)
	data, err := os.ReadFile(m.activePath())
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("read managed dependencies: %w", err)
	}
	if result == nil {
		return nil, errors.New("invalid managed dependency index")
	}
	for name, folder := range result {
		if !slices.Contains(Names[:], name) || !strings.HasPrefix(folder, ".nabe-tools.") || !filepath.IsLocal(folder) || filepath.Base(folder) != folder {
			return nil, errors.New("invalid managed dependency entry")
		}
	}
	return result, nil
}

// Install stages immutable binaries and activates all selected assets in one rename.
func (m Manager) Install(ctx context.Context, assets []Asset, progress func(Progress)) error {
	if len(assets) == 0 {
		return errors.New("no dependency downloads selected for this platform")
	}
	if err := filesystem.CheckPath(m.Bin); err != nil {
		return err
	}
	lock, err := filesystem.LockBatch(m.Temp)
	if err != nil {
		return err
	}
	defer lock.Close()
	active, err := m.active()
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(m.Bin, ".nabe-tools.")
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 20 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) >= 10 {
				return errors.New("refused download redirect")
			}
			return nil
		},
	}

	published := false
	defer func() {
		if !published {
			os.RemoveAll(stage)
		}
	}()
	for _, asset := range assets {
		if err := installAsset(ctx, client, asset, stage, progress); err != nil {
			return fmt.Errorf("%s: %w", asset.Name, err)
		}
		for _, member := range asset.Files {
			active[member.Name] = filepath.Base(stage)
		}
	}
	progress(Progress{Stage: "activate"})
	if err := ctx.Err(); err != nil {
		return err
	}
	directory, err := os.Open(stage)
	if err != nil {
		return err
	}
	if err := errors.Join(directory.Sync(), directory.Close()); err != nil {
		return err
	}
	data, err := json.MarshalIndent(active, "", "  ")
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := filesystem.ReplaceFile(m.activePath(), data, 0600, nil); err != nil {
		return err
	}
	published = true
	return nil
}

func installAsset(ctx context.Context, client *http.Client, a Asset, stage string, progress func(Progress)) error {
	update := func(phase string, done, total int64) {
		progress(Progress{Stage: phase, Name: a.Name, Done: done, Total: total})
	}
	archive, err := os.CreateTemp(stage, ".archive.")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	update("download", 0, a.Bytes)
	if err := download(ctx, client, a, archive, func(n int64) { update("download", n, a.Bytes) }); err != nil {
		return err
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	update("verify", 0, a.Bytes)
	digest := sha256.New()
	n, err := transfer(ctx, digest, archive, a.Bytes, func(n int64) { update("verify", n, a.Bytes) })
	if err != nil {
		return err
	}
	if n != a.Bytes || fmt.Sprintf("%x", digest.Sum(nil)) != a.SHA256 {
		return errors.New("archive SHA256 or size does not match the lock")
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	update("extract", 0, a.Bytes)
	if err := extract(ctx, a, archive, stage, func(n int64) { update("extract", n, a.Bytes) }); err != nil {
		return err
	}
	update("validate", 0, int64(len(a.Files)))
	for i, member := range a.Files {
		status, err := checkTool(ctx, member.Name, stage, filepath.Join(stage, executable(member.Name)), setupRequirements)
		if err != nil {
			return fmt.Errorf("validate %s: %w", member.Name, err)
		}
		if !strings.HasPrefix(a.Version, status.Version) {
			return fmt.Errorf("unexpected version for %s: %s", member.Name, status.Version)
		}
		update("validate", int64(i+1), int64(len(a.Files)))
	}
	return nil
}

func download(ctx context.Context, client *http.Client, a Asset, file *os.File, progress func(int64)) error {
	req, err := http.NewRequestWithContext(ctx, "GET", a.URL, nil)
	if err != nil {
		return err
	}
	if a.Accept != "" {
		req.Header.Set("Accept", a.Accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	// GitHub's asset API may return metadata or throttle anonymous requests.
	// The browser URL follows a moving release tag, so use the same lock below.
	if a.FallbackURL != "" && (resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusOK && strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "json")) {
		resp.Body.Close()
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, a.FallbackURL, nil)
		if err != nil {
			return err
		}
		resp, err = client.Do(req)
		if err != nil {
			return err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength >= 0 && resp.ContentLength != a.Bytes {
		return fmt.Errorf("unexpected download size: %d bytes, expected %d", resp.ContentLength, a.Bytes)
	}
	n, err := transfer(ctx, file, resp.Body, a.Bytes+1, progress)
	if err == nil && n != a.Bytes {
		err = fmt.Errorf("download size mismatch: got %d bytes, expected %d", n, a.Bytes)
	}
	return err
}

func extract(ctx context.Context, a Asset, archive io.Reader, stage string, progress func(int64)) error {
	// Count compressed input bytes so skipping unlisted entries advances progress too.
	counter := &progressReader{ctx: ctx, src: archive, notify: progress, last: time.Now()}
	// LZMA requests individual compressed bytes while decoding.
	source := bufio.NewReaderSize(counter, 64<<10)
	var stream io.Reader
	switch a.Archive {
	case "tar.xz":
		// The validated upstream FFmpeg build uses a 256 MiB XZ dictionary.
		reader, err := (xz.ReaderConfig{DictCap: 256 << 20, SingleStream: true}).NewReader(source)
		if err != nil {
			return err
		}
		stream = reader
	case "tar.gz":
		reader, err := gzip.NewReader(source)
		if err != nil {
			return err
		}
		defer reader.Close()
		stream = reader
	default:
		return fmt.Errorf("unsupported archive type %q", a.Archive)
	}
	// Only materialize the listed regular files, under fixed application names.
	// Bound total decompression including entries discarded by tar.Next.
	limited := &io.LimitedReader{R: &progressReader{ctx: ctx, src: stream}, N: 1 << 30}
	container := tar.NewReader(limited)
	extracted := 0
	for {
		entry, err := container.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := path.Clean(entry.Name)
		i := slices.IndexFunc(a.Files, func(file Member) bool { return path.Clean(file.Member) == name })
		if i < 0 {
			continue
		}
		member := a.Files[i]
		if entry.Typeflag != tar.TypeReg || entry.Size != member.Bytes ||
			!slices.Contains(Names[:], member.Name) {
			return fmt.Errorf("invalid archive member %q", entry.Name)
		}
		// O_EXCL also rejects repeated entries for the same tool.
		target, err := os.OpenFile(filepath.Join(stage, executable(member.Name)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
		if err != nil {
			return err
		}
		digest := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(target, digest), container)
		if err := errors.Join(copyErr, target.Sync(), target.Close()); err != nil {
			return err
		}
		if n != member.Bytes || fmt.Sprintf("%x", digest.Sum(nil)) != member.SHA256 {
			return fmt.Errorf("archive member %q failed verification", entry.Name)
		}
		extracted++
	}
	if extracted != len(a.Files) {
		return errors.New("archive does not contain all required binaries")
	}
	if _, err := io.Copy(io.Discard, limited); err != nil {
		return err
	}
	if limited.N == 0 {
		return errors.New("archive exceeds the expansion limit")
	}
	progress(counter.done)
	return ctx.Err()
}

// Check cancellation on both compressed and expanded reads, including
// bytes skipped by tar.Next. Only the compressed side reports progress.
type progressReader struct {
	ctx    context.Context
	src    io.Reader
	notify func(int64)
	done   int64
	last   time.Time
}

func (r *progressReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.src.Read(p)
	r.done += int64(n)
	if r.notify != nil && time.Since(r.last) >= 125*time.Millisecond {
		r.notify(r.done)
		r.last = time.Now()
	}
	return n, err
}

func transfer(ctx context.Context, out io.Writer, in io.Reader, limit int64, progress func(int64)) (int64, error) {
	reader := &progressReader{ctx: ctx, src: in, notify: progress, last: time.Now()}
	n, err := io.Copy(out, io.LimitReader(reader, limit))
	progress(n)
	return n, err
}
