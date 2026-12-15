package encoder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"nabe/internal/export"
	"nabe/internal/media"
)

// Use the locked muxers, probe, filters and XML converter. Substitute the
// hardware encoder only, including in the five-frame GPU check.
func TestRealMedia(t *testing.T) {
	tools, font := os.Getenv("NABE_TEST_TOOLS"), os.Getenv("NABE_TEST_FONT")
	if tools == "" || font == "" {
		t.Skip("set NABE_TEST_TOOLS and NABE_TEST_FONT to run media integration")
	}
	m, s := setup(t)
	write(t, filepath.Join(m.Bin, "ffmpeg"), `#!/bin/bash
if [[ "$2" = -h ]]; then exec "$NABE_TEST_TOOLS/ffmpeg" "$@"; fi
exec "$NABE_TEST_TOOLS/ffmpeg" "${@/h264_nvenc/libx264}"`)
	write(t, filepath.Join(m.Bin, "ffprobe"), `#!/bin/sh
exec "$NABE_TEST_TOOLS/ffprobe" "$@"`)
	m.ToolDir = m.Bin
	m.Explicit = map[string]string{"DanmakuFactory": filepath.Join(tools, "DanmakuFactory")}
	write(t, filepath.Join(m.Base, "a.srt"), "1\n00:00:00,000 --> 00:00:01,500\nText\n")
	write(t, filepath.Join(m.Base, "chapters"), ";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=2000\ntitle=Test\n")
	name := "show '[1]"
	write(t, filepath.Join(m.Base, name+".xml"), `<?xml version="1.0" encoding="UTF-8"?><i><d p="0.1,1,25,16777215,1700000000,0,a1b2c3d4,100">NabeTest</d></i>`)
	cmd := exec.CommandContext(t.Context(), filepath.Join(tools, "ffmpeg"), "-v", "error", "-nostdin",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=2",
		"-f", "lavfi", "-i", "sine=duration=2", "-i", "a.srt", "-i", "chapters",
		"-map", "0:v", "-map", "1:a", "-map", "1:a", "-map", "2:s", "-map_chapters", "3",
		"-c:v", "libx264", "-vf", "setparams=color_primaries=bt709:color_trc=bt709:colorspace=bt709",
		"-c:a", "flac", "-metadata:s:a:1", "language=jpn", "-metadata:s:a:0", "title=Original",
		"-c:s", "ass", "-disposition:s:0", "forced", "-attach", font,
		"-metadata:s:t", "mimetype=application/x-truetype-font", name+".mkv")
	cmd.Dir = m.Base
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %s, %v", out, err)
	}
	s.Encoding.Codec = media.H264
	s.Danmaku.FontFile = font
	s.Danmaku.FontName = "Go"
	for _, container := range []string{"mkv", "mp4"} {
		t.Run(container, func(t *testing.T) {
			s := s
			s.Export.Container = container
			var decisions export.Decisions
			if container == "mp4" {
				s.Encoding.Audio = "aac"
				// The muxer must reject the original ASS and attachment mapping.
				plan := finalize(t, m, s, decisions, "", name+".mkv", name+".xml")
				input := plan.Review().Tasks[0].Input
				batch, err := RunConfirmed(t.Context(), m, plan, nil)
				if err != nil || batch.Results[0].Status != Failed || !strings.Contains(batch.Results[0].Error, "FFmpeg") {
					t.Fatalf("incompatible copy: %+v, %v", batch, err)
				}
				if _, err := os.Lstat(batch.Results[0].Output); !os.IsNotExist(err) {
					t.Fatalf("published an incompatible output: %v", err)
				}
				decisions = export.Decisions{input: {Omit: []int{3, 4}}}
			}
			plan := finalize(t, m, s, decisions, "", name+".mkv", name+".xml")
			batch, err := RunConfirmed(t.Context(), m, plan, nil)
			if err != nil {
				t.Fatal(err)
			}
			r := batch.Results[0]
			log, _ := os.ReadFile(r.Log)
			if r.Status != Published || !strings.Contains(string(log), "ass=overlay.ass:fontsdir=fonts") {
				t.Fatalf("encode: %+v\n%s", r, log)
			}
			// Verify metadata passthrough independently of Nabe's acceptance checks.
			probe := exec.CommandContext(t.Context(), filepath.Join(tools, "ffprobe"), "-v", "error",
				"-show_entries", "chapter_tags=title:stream_tags=language", "-of", "default=nw=1", r.Output)
			tags, err := probe.Output()
			if err != nil || !strings.Contains(string(tags), "language=jpn") || !strings.Contains(string(tags), "title=Test") {
				t.Fatalf("output tags: %s, %v", tags, err)
			}
		})
	}

	t.Run("unknown input duration", func(t *testing.T) {
		// Matroska live mode omits the segment duration.
		cmd := exec.CommandContext(t.Context(), filepath.Join(tools, "ffmpeg"), "-v", "error",
			"-i", name+".mkv", "-map", "0:v", "-c", "copy", "-live", "1", "live.mkv")
		cmd.Dir = m.Base
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture: %s %v", output, err)
		}
		plan := finalize(t, m, s, nil, "", "live.mkv")
		batch, err := RunConfirmed(t.Context(), m, plan, func(u Update) {
			if u.Fraction != nil || u.ETASeconds != nil {
				t.Errorf("unexpected estimate: %+v", u.Progress)
			}
		})
		if err != nil || batch.Results[0].Status != Published || batch.Results[0].InputMedia.Duration() != 0 {
			t.Fatalf("live: %+v %v", batch, err)
		}
	})

	t.Run("rotated 10-bit video with cover and no audio", func(t *testing.T) {
		for _, args := range [][]string{
			{"-f", "lavfi", "-i", "testsrc2=size=360x240:duration=1", "-f", "lavfi", "-i", "color=red:size=320x240", "-map", "0", "-map", "1", "-filter:0", "setsar=4/3,format=yuv422p10le", "-c:0", "libx264", "-c:1", "mjpeg", "-frames:1", "1", "-disposition:1", "attached_pic", "clip.mp4"},
			{"-display_rotation", "90", "-i", "clip.mp4", "-map", "0", "-c", "copy", "rotated.mp4"},
		} {
			cmd := exec.CommandContext(t.Context(), filepath.Join(tools, "ffmpeg"), args...)
			cmd.Dir = m.Base
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("fixture: %s %v", output, err)
			}
		}
		s := s
		s.Export.Container = "mp4"
		plan := finalize(t, m, s, export.Decisions{}, "", "rotated.mp4")
		batch, err := RunConfirmed(t.Context(), m, plan, nil)
		if err != nil || batch.Results[0].Status != Published {
			t.Fatalf("%+v, %v", batch, err)
		}
		out, err := media.ProbeForExport(t.Context(), filepath.Join(tools, "ffprobe"), batch.Results[0].Output)
		if err != nil || out.Video().Width != 240 || out.Video().Height != 360 || len(out.Streams) != 2 || out.Streams[1].Disposition.AttachedPic != 1 {
			t.Fatalf("rotated output: %+v %v", out, err)
		}
	})
}
