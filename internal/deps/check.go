package deps

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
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

	"github.com/pelletier/go-toml/v2"
)

// One synthetic 64×64 HEVC frame in a legacy Codec ID 12 FLV video tag.
//
//go:embed hevc-flv.bin
var hevcFLV []byte

type Manager struct {
	Base, Bin, Temp, ToolDir, SearchFile string
	Explicit                             map[string]string
}

type Status struct {
	Path, Version string
	Ready         bool
	Issues        []string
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

func (r Report) Paths() map[string]string {
	result := make(map[string]string)
	for name, status := range r {
		if status.Ready {
			result[name] = status.Path
		}
	}
	return result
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
			var candidates []string
			if explicit := m.Explicit[name]; explicit != "" {
				candidates = append(candidates, explicit)
			}
			if m.ToolDir != "" && filepath.Clean(m.ToolDir) != filepath.Clean(m.Bin) {
				candidates = append(candidates, filepath.Join(m.ToolDir, Executable(name)))
			}
			if folder := active[name]; folder != "" {
				candidates = append(candidates, filepath.Join(m.Bin, folder, Executable(name)))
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
			results <- result{name, checkCandidates(ctx, name, work, candidates)}
		}()
	}
	for range Names {
		result := <-results
		report[result.name] = result.status
	}
	return report, errors.Join(searchErr, activeErr, ctx.Err())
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
	out, err := command(ctx, work, path, nil, versionArgs)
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
	if name == FFmpeg || name == FFprobe {
		out, err := command(ctx, work, path, nil, "-hide_banner", "-h", "demuxer=mov")
		if err != nil || !strings.Contains(out, "Demuxer mov,mp4") {
			return status, errors.New("MP4 input demuxer unavailable")
		}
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
			out, err := command(ctx, work, path, nil, check.args...)
			if err != nil || !strings.Contains(out, check.expected) {
				return status, fmt.Errorf("required capability unavailable: %s", check.expected)
			}
		}
		available := false
		for _, codec := range VideoCodecs() {
			encoder := codec.Encoder()
			out, err := command(ctx, work, path, nil, "-hide_banner", "-h", "encoder="+encoder)
			if err == nil && strings.Contains(out, "Encoder "+encoder+" ") {
				available = true
				break
			}
		}
		if !available {
			return status, errors.New("no supported NVENC video encoder found")
		}
		if _, err := command(ctx, work, path, hevcFLV, "-nostdin", "-v", "error", "-xerror", "-f", "flv", "-i", "pipe:0",
			"-frames:v", "1", "-fps_mode", "passthrough", "-f", "null", "-"); err != nil {
			return status, fmt.Errorf("legacy HEVC FLV decode failed: %w", err)
		}
	case FFprobe:
		out, err := command(ctx, work, path, hevcFLV, "-v", "error", "-f", "flv", "-show_entries",
			"stream=codec_type,codec_name,width,height,avg_frame_rate:format=duration", "-of", "json", "pipe:0")
		// Require the legacy HEVC stream and dimensions used by the media workflow.
		var streams struct {
			Streams []struct {
				Codec         string `json:"codec_name"`
				Width, Height int
			}
		}
		if err != nil || json.Unmarshal([]byte(out), &streams) != nil || len(streams.Streams) != 1 ||
			streams.Streams[0].Codec != "hevc" || streams.Streams[0].Width != 64 || streams.Streams[0].Height != 64 {
			return status, errors.New("legacy HEVC FLV metadata check failed")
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
	if _, err := command(ctx, dir, path, nil, "-o", "ass", "sample.ass", "-i", "xml", "sample.xml", "-r", "640x360",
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

func Hardware(ctx context.Context, work, path string, codec VideoCodec) error {
	_, err := command(ctx, work, path, nil, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=s=1280x720:r=30",
		"-frames:v", "5", "-c:v", codec.Encoder(), "-f", "null", "-")
	return err
}

func command(ctx context.Context, work, path string, input []byte, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = work
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(input)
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
