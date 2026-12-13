package tui

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"nabe/internal/media"
	"nabe/internal/workspace"

	"github.com/charmbracelet/x/ansi"
)

func codecName(codec string) string {
	if strings.EqualFold(codec, "h264") {
		return "H.264"
	}
	return strings.ToUpper(codec)
}

func frameRate(value string) float64 {
	n, d, fraction := strings.Cut(value, "/")
	rate, err := strconv.ParseFloat(n, 64)
	if err != nil {
		return 0
	}
	if fraction {
		den, err := strconv.ParseFloat(d, 64)
		if err != nil || den <= 0 {
			return 0
		}
		rate /= den
	}
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return 0
	}
	return rate
}

func resolution(v media.Stream) string {
	if v.Width <= 0 || v.Height <= 0 {
		return ""
	}
	return fmt.Sprintf("%d×%d", v.Width, v.Height)
}

func clock(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	s := int64(math.Round(seconds))
	return fmt.Sprintf("%02d:%02d:%02d", s/3600, s/60%60, s%60)
}

func (m *model) detailLines(width int) []string {
	n := m.current()
	if n == nil {
		return nil
	}
	if n.path == "" {
		return strings.Split(ansi.Wrap(m.text("help.select"), width, ""), "\n")
	}
	var lines []string
	section := func(key string) {
		lines = append(lines, "", m.skin.Secondary.Bold(true).Render(m.text(key)))
	}
	add := func(s string) { lines = append(lines, wrap(safe(s), width)...) }
	if n.group {
		add(n.name + " · " + m.text("detail.group"))
		for _, c := range n.children {
			if m.showAll || c.matched {
				file := m.files[c.fileKey]
				label := m.fileLabel(c) + " · " + FormatSize(file.Stamp.Size)
				if status := m.fileStatus(file); status != "" {
					label += " · " + status
				}
				add(label)
			}
		}
		return lines
	}
	if n.fileKey == "" {
		add(n.path)
		if n.dir != nil && n.dir.err != nil {
			add(m.text("status.directory_scan_failed"))
			add(n.dir.err.Error())
		}
		return lines
	}
	f := m.files[n.fileKey]
	add(filepath.Base(f.Path))
	if !f.Confirmed || f.Stamp.Identity == "" {
		add(m.text("detail.unconfirmed_hint"))
	}
	if state := m.matches[f.Path]; state != workspace.Matched {
		add(m.text("match." + string(state)))
	}
	size := FormatSize(f.Stamp.Size)
	if f.Media != nil {
		v := f.Media.Video()
		var parts []string
		if v.Codec != "" {
			parts = append(parts, codecName(v.Codec))
		}
		if res := resolution(v); res != "" {
			parts = append(parts, res)
		}
		if fps := frameRate(v.FPS); fps > 0 {
			parts = append(parts, fmt.Sprintf("%.4g fps", fps))
		}
		if len(parts) > 0 {
			add(strings.Join(parts, " · "))
		}
	}
	if media.KindOf(f.Path) == media.Video {
		d := "—"
		if f.Media != nil && f.Media.Duration() > 0 {
			d = clock(f.Media.Duration())
		}
		size += " · " + d
	}
	add(size)
	modified := time.Unix(0, f.Stamp.MTime).Local().Format("2006-01-02 15:04")
	if media.KindOf(f.Path) == media.Video {
		present := "no"
		if len(m.links.XML[f.Path]) > 0 {
			present = "yes"
		}
		modified += " · " + m.text("filter.danmaku") + ": " + m.text("filter."+present)
	}
	add(modified)
	if f.ProbeError != "" {
		add(m.text("probe.failed"))
		add(f.ProbeError)
	} else if f.Media == nil && media.KindOf(f.Path) == media.Video && m.matches[f.Path] != workspace.Waiting {
		add(m.text("probe.pending"))
	}
	if link, manual := m.config.Links[f.Path]; manual {
		switch {
		case link.Identity != f.Stamp.LinkID():
			add(m.text("link.replaced"))
		case link.Target == "":
			add(m.text("link.detached"))
		case !link.Matches(m.files[link.Target]) || !m.files[link.Target].Confirmed:
			add(m.text("link.missing"))
			add(link.Target)
		}
	}
	for _, related := range []struct {
		title string
		paths []string
	}{
		{"detail.outputs", m.links.Outputs[f.Path]},
		{"detail.inputs", m.links.Inputs[f.Path]},
		{"detail.videos", m.links.Videos[f.Path]},
	} {
		if len(related.paths) == 0 {
			continue
		}
		section(related.title)
		for _, path := range related.paths {
			other := m.files[path]
			from, to := f, other
			if related.title != "detail.outputs" {
				from, to = other, f
			}
			label := filepath.Base(path)
			if link, ok := m.config.Links.For(to); ok && link.Target == from.Path {
				label += " * " + m.text("link.manual")
			}
			if other.Media == nil && media.KindOf(other.Path) == media.Video {
				state := "probe.pending"
				if other.ProbeError != "" {
					state = "probe.failed"
				}
				label += " · " + m.text(state)
			}
			if !other.Confirmed {
				label += " · " + m.text("detail.unconfirmed")
			}
			remote := filepath.Dir(f.Path) != filepath.Dir(path)
			if remote {
				label += " ↗"
			}
			add(label)
			if remote {
				add(filepath.Dir(path))
			}
			if media.KindOf(f.Path) == media.Video {
				for _, diff := range differences(from, to) {
					add(diff)
				}
			}
		}
	}
	if info := f.Media; info != nil {
		section("detail.media")
		description := containerLabel(info.Format.Name)
		if description == "" {
			description = "—"
		}
		if bps, err := strconv.ParseFloat(info.Format.Bitrate, 64); err == nil && bps > 0 {
			description += fmt.Sprintf(" · %.0f kb/s", bps/1000)
		}
		add(description)
		for _, stream := range info.Streams {
			if stream.Type != "audio" {
				continue
			}
			audio := m.text("detail.audio") + " · " + strings.ToUpper(stream.Codec)
			if stream.Channels > 0 {
				audio += fmt.Sprintf(" · %d ch", stream.Channels)
			}
			if stream.SampleRate != "" {
				audio += " · " + stream.SampleRate + " Hz"
			}
			add(audio)
		}
	}
	section("detail.path")
	add(f.Path)
	return lines
}

// ffprobe reports demuxer aliases, not a verified filename extension.
func containerLabel(name string) string {
	switch name {
	case "mov,mp4,m4a,3gp,3g2,mj2":
		return "MOV/MP4"
	case "matroska,webm":
		return "Matroska/WebM"
	}
	return name
}

func differences(from, to media.File) []string {
	var result []string
	diff := func(a, b string) {
		if a != "" && b != "" && a != b {
			result = append(result, a+" → "+b)
		}
	}
	if from.Media != nil && to.Media != nil {
		diff(codecName(from.Media.Video().Codec), codecName(to.Media.Video().Codec))
	}
	if from.Stamp.Size != to.Stamp.Size {
		a, b := FormatSize(from.Stamp.Size), FormatSize(to.Stamp.Size)
		if a == b {
			a, b = fmt.Sprintf("%d B", from.Stamp.Size), fmt.Sprintf("%d B", to.Stamp.Size)
		}
		diff(a, b)
	}
	if from.Media != nil && to.Media != nil {
		a, b := from.Media.Video(), to.Media.Video()
		diff(resolution(a), resolution(b))
		if x, y := frameRate(a.FPS), frameRate(b.FPS); x > 0 && y > 0 {
			diff(fmt.Sprintf("%.5g fps", x), fmt.Sprintf("%.5g fps", y))
		}
		diff(clock(from.Media.Duration()), clock(to.Media.Duration()))
		diff(containerLabel(from.Media.Format.Name), containerLabel(to.Media.Format.Name))
	}
	return result
}
