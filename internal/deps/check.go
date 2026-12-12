package deps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"nabe/internal/filesystem"
	"nabe/internal/media"

	"github.com/pelletier/go-toml/v2"
)

type Manager struct {
	Base, Bin, Temp, ToolDir, SearchFile string
	Explicit                             map[string]string
}

type Status struct {
	Path, Version string
	Ready         bool
	Issues        []string
}

func (s Status) State() string {
	if s.Ready {
		return "compatible"
	}
	if s.Path != "" {
		return "incompatible"
	}
	return "missing"
}

type Report map[string]Status

func (r Report) Missing() int {
	count := 0
	for _, name := range Names {
		if !r[name].Ready {
			count++
		}
	}
	return count
}

type searchConfig struct {
	Paths []string `toml:"paths"`
}

func (m Manager) SearchPaths() ([]string, error) {
	data, err := os.ReadFile(m.SearchFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var config searchConfig
	if err == nil {
		err = toml.Unmarshal(data, &config)
	}
	return config.Paths, err
}

func (m Manager) SavePaths(paths []string) error {
	data, err := toml.Marshal(searchConfig{Paths: paths})
	if err != nil {
		return err
	}
	lock, err := filesystem.LockBatch(m.Temp)
	if err != nil {
		return err
	}
	defer lock.Close()
	return writeAtomic(m.SearchFile, data)
}

func Executable(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func (m Manager) Check(ctx context.Context) (Report, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	search, searchErr := m.SearchPaths()
	active, activeErr := m.active()
	work, err := os.MkdirTemp(m.Temp, "deps-check.")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	type result struct {
		name   string
		status Status
	}
	results := make(chan result, len(Names))
	report := make(Report, len(Names))
	for _, name := range Names {
		go func() {
			candidates := m.candidates(name, active[name], search)
			results <- result{name, checkCandidates(ctx, name, work, candidates)}
		}()
	}
	for range Names {
		result := <-results
		report[result.name] = result.status
	}
	return report, errors.Join(searchErr, activeErr, ctx.Err())
}

func (m Manager) candidates(name, active string, search []string) []string {
	var candidates []string
	if explicit := m.Explicit[name]; explicit != "" {
		candidates = append(candidates, explicit)
	}
	if m.ToolDir != "" && filepath.Clean(m.ToolDir) != filepath.Clean(m.Bin) {
		candidates = append(candidates, filepath.Join(m.ToolDir, Executable(name)))
	}
	if active != "" {
		candidates = append(candidates, filepath.Join(m.Bin, active, Executable(name)))
	}
	candidates = append(candidates, filepath.Join(m.Bin, Executable(name)))
	for _, folder := range search {
		if strings.TrimSpace(folder) == "" {
			continue
		}
		if !filepath.IsAbs(folder) {
			folder = filepath.Join(m.Base, folder)
		}
		candidates = append(candidates, filepath.Join(folder, Executable(name)))
	}
	for _, folder := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(folder) {
			candidates = append(candidates, filepath.Join(folder, Executable(name)))
		}
	}
	return candidates
}

func checkCandidates(ctx context.Context, name, work string, candidates []string) Status {
	var result Status
	var seen []string
	for i, path := range candidates {
		path = filepath.Clean(path)
		if ctx.Err() != nil {
			break
		}
		if slices.Contains(seen, path) {
			continue
		}
		seen = append(seen, path)
		status, err := checkTool(ctx, name, work, path)
		if err == nil {
			status.Issues = result.Issues
			return status
		}
		if !errors.Is(err, os.ErrNotExist) {
			result.Issues = append(result.Issues, fmt.Sprintf("%s — %v", path, err))
			if result.Path == "" {
				result.Path, result.Version = path, status.Version
			}
		} else if i == 0 {
			result.Issues = append(result.Issues, fmt.Sprintf("%s — %v", path, err))
		}
	}
	return result
}

var (
	ffVersion      = regexp.MustCompile(`(?m)^(ffmpeg|ffprobe) version ([^ \r\n]+)`)
	danmakuVersion = regexp.MustCompile(`(?m)^DanmakuFactory ([0-9][0-9.]*[^\r\n]*?CLI)`)
)

func checkTool(ctx context.Context, name, work, path string) (Status, error) {
	status := Status{Path: path}
	info, err := os.Stat(path)
	if err != nil {
		return status, err
	}
	if !info.Mode().IsRegular() {
		return status, errors.New("expected an executable regular file")
	}
	versionArgs := "-version"
	if name == Danmaku {
		versionArgs = "--help"
	}
	out, err := command(ctx, work, path, versionArgs)
	if err != nil {
		return status, fmt.Errorf("cannot execute version check: %w", err)
	}
	if name == Danmaku {
		if match := danmakuVersion.FindStringSubmatch(out); len(match) > 0 {
			status.Version = match[1]
		}
	} else if match := ffVersion.FindStringSubmatch(out); len(match) > 0 && match[1] == name {
		status.Version = match[2]
	}
	if status.Version == "" {
		return status, errors.New("unrecognized version output")
	}
	switch name {
	case FFmpeg:
		checks := []struct {
			args     []string
			expected string
		}{
			{[]string{"-hide_banner", "-h", "encoder=aac"}, "Encoder aac"},
			{[]string{"-hide_banner", "-h", "filter=ass"}, "Filter ass"},
			{[]string{"-hide_banner", "-h", "filter=color"}, "Filter color"},
			{[]string{"-hide_banner", "-h", "muxer=mp4"}, "Muxer mp4"},
		}
		for _, check := range checks {
			out, err := command(ctx, work, path, check.args...)
			if err != nil || !strings.Contains(out, check.expected) {
				return status, fmt.Errorf("required capability unavailable: %s", check.expected)
			}
		}
		available := false
		for _, codec := range media.VideoCodecs() {
			encoder := NVENCEncoder(codec)
			out, err := command(ctx, work, path, "-hide_banner", "-h", "encoder="+encoder)
			if err == nil && strings.Contains(out, "Encoder "+encoder+" ") {
				available = true
				break
			}
		}
		if !available {
			return status, errors.New("no supported NVENC video encoder found")
		}
	case Danmaku:
		if err := checkDanmaku(ctx, work, path); err != nil {
			return status, err
		}
	}
	status.Ready = true
	return status, nil
}

func checkDanmaku(ctx context.Context, work, path string) error {
	dir, err := os.MkdirTemp(work, "danmaku.")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	xml := `<?xml version="1.0" encoding="UTF-8"?><i><d p="1,1,25,16777215,1700000000,0,a1b2c3d4,100">NabeTest</d></i>`
	if err := os.WriteFile(filepath.Join(dir, "sample.xml"), []byte(xml), 0600); err != nil {
		return err
	}
	if _, err := command(ctx, dir, path, "-o", "ass", "sample.ass", "-i", "xml", "sample.xml", "-r", "640x360",
		"-N", "sans-serif", "-S", "12", "--font-size-strict", "-O", "200", "--displayarea", "0.35",
		"--scrollarea", "0.35", "--scrolltime", "12", "-L", "2", "-D", "0"); err != nil {
		return fmt.Errorf("XML to ASS conversion failed: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "sample.ass"))
	if err != nil || !bytes.Contains(data, []byte("Dialogue:")) || !bytes.Contains(data, []byte("NabeTest")) {
		return errors.New("XML to ASS validation failed")
	}
	return nil
}

func NVENCEncoder(codec media.VideoCodec) string {
	return string(codec) + "_nvenc"
}

func Hardware(ctx context.Context, work, path string, codec media.VideoCodec) error {
	if !codec.Valid() {
		return fmt.Errorf("unsupported target codec: %q", codec)
	}
	_, err := command(ctx, work, path, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=s=1280x720:r=30",
		"-frames:v", "5", "-c:v", NVENCEncoder(codec), "-f", "null", "-")
	return err
}

func command(ctx context.Context, work, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = work
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "LC_ALL=C", "TMPDIR="+work, "TMP="+work, "TEMP="+work)
	var out commandOutput
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if message := strings.TrimSpace(out.buffer.String()); message != "" {
			err = fmt.Errorf("%w: %.500s", err, message)
		}
	}
	return out.buffer.String(), err
}

type commandOutput struct{ buffer bytes.Buffer }

func (b *commandOutput) Write(data []byte) (int, error) {
	keep := min(len(data), max(0, (32<<10)-b.buffer.Len()))
	b.buffer.Write(data[:keep])
	return len(data), nil
}
