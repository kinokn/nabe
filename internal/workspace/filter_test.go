package workspace

import (
	"testing"
	"time"

	"nabe/internal/media"
)

func TestRules(t *testing.T) {
	filter, err := (Rules{
		Include: []string{"*.flv", "[ÉE]p*.mkv", "*.mp4", "ΠΟΣ*.webm"},
		Exclude: []string{"*.small.mp4", "hide.*"},
		Codec:   []string{"H264", "AV1"},
	}).Compile()
	if err != nil {
		t.Fatal(err)
	}
	info := func(codec string) *media.Info {
		return &media.Info{Streams: []media.Stream{{Type: "audio", Codec: "aac"}, {Type: "video", Codec: codec}, {Type: "video", Codec: "av1"}}}
	}
	for _, test := range []struct {
		name       string
		probeError string
		media      *media.Info
		match      MatchStatus
	}{
		{"record.flv", "", nil, Waiting},
		{"éP01.MKV", "", info("H264"), Matched},
		{"πος.webm", "", info("av1"), Matched},
		{"EP01.mp4", "", info("av1"), Matched},
		{"EP01.mp4", "", info("hevc"), Excluded},
		{"hidden.mkv", "", nil, Excluded},
		{"movie.SMALL.MP4", "", nil, Excluded},
		{"hide.flv", "", info("h264"), Excluded},
		{"broken.mp4", "probe failed", nil, Undetermined},
		{"missing.mp4", "", info(""), Undetermined},
		{"record.xml", "", nil, Excluded},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := media.File{Path: "/other/hide.flv/" + test.name, ProbeError: test.probeError, Media: test.media}
			result := filter.Match(file, Links{})
			if result.Status != test.match || test.match == Undetermined && result.Detail == "" {
				t.Fatalf("match: %+v, want %s", result, test.match)
			}
		})
	}
	pending := media.File{Path: "pending.mp4"}
	if match := (Filter{}).Match(pending, Links{}); match.Status != Matched {
		t.Fatalf("empty filter should match a video without probing: %+v", match)
	}
	for _, rules := range []Rules{
		{Include: []string{"[A-Z"}}, {Exclude: []string{"x[]"}}, {Include: []string{""}}, {Include: []string{"folder/*.mkv"}}, {Exclude: []string{`x\*.flv`}}, {Codec: []string{"h.265"}},
	} {
		if _, err := rules.Compile(); err == nil {
			t.Errorf("accepted invalid rules %+v", rules)
		}
	}
}

func TestGlobalFilterOnMixedFiles(t *testing.T) {
	now := time.Now()
	f := media.File{Path: "episode.mkv", Media: &media.Info{Streams: []media.Stream{{Type: "video", Codec: "av1", Width: 1920, Height: 1080}}}}
	f.Stamp.Size = 1 << 20
	f.Stamp.MTime = now.UnixNano()
	f.Media.Format.Duration = "60.5"
	xml := media.File{Path: "episode.xml", Stamp: f.Stamp}
	links := Links{XML: map[string][]string{f.Path: {xml.Path}}, Outputs: map[string][]string{f.Path: {"archive/episode.av1.mp4"}}}
	today := now.Format(time.DateOnly)
	rules := Rules{Extensions: []string{".XML", ".mkv"}, Include: []string{"ep*"}, Codec: []string{"AV1", "h264"}, Size: "1..1", Width: "1920..", Height: "..1080", Duration: "..60.5", Modified: today + ".." + today, Output: "yes", Danmaku: "yes"}
	filter, err := rules.Compile()
	if err != nil {
		t.Fatal(err)
	}
	if filter.Match(f, links).Status != Matched || filter.Match(xml, links).Status != Matched {
		t.Fatal("inclusive endpoints or XML exemption failed")
	}
	if filter.Match(f, Links{}).Status != Excluded {
		t.Fatal("missing associations matched")
	}
	for _, r := range []Rules{
		{Size: "..0"}, {Size: "1.5.."}, {Extensions: []string{".mp4"}}, {Modified: ".." + now.AddDate(0, 0, -1).Format(time.DateOnly)}, {Exclude: []string{"EP*"}},
	} {
		filter, err := r.Compile()
		if err != nil || filter.Match(f, links).Status != Excluded || filter.Match(xml, links).Status != Excluded {
			t.Errorf("generic filter %+v: %v", r, err)
		}
	}
	for _, r := range []Rules{{Width: "1921.."}, {Height: "..720"}, {Duration: "61.."}, {Danmaku: "no"}, {Output: "no"}, {Codec: []string{"vp9"}}} {
		filter, err := r.Compile()
		if err != nil || filter.Match(f, links).Status != Excluded || filter.Match(xml, links).Status != Matched {
			t.Errorf("video filter %+v: %v", r, err)
		}
	}
	f.Media.Format.Duration = "N/A"
	if filter.Match(f, links).Status != Undetermined {
		t.Error("unknown duration treated as zero")
	}
	filter, err = (Rules{Modified: "1d"}).Compile()
	if err != nil || filter.Match(xml, links).Status != Matched {
		t.Fatal("today must be included")
	}
	xml.Stamp.MTime = now.AddDate(0, 0, -1).UnixNano()
	if filter.Match(xml, links).Status != Excluded {
		t.Fatal("yesterday matched today")
	}
	for _, r := range []Rules{{Extensions: []string{"mkv"}}, {Size: "-1.."}, {Duration: "..NaN"}, {Width: "1.1.."}, {Height: "2..1"}, {Modified: "0d"}, {Modified: "2026-02-30.."}, {Modified: "2026-01-01..2025-12-30"}, {Output: "true"}} {
		if _, err := r.Compile(); err == nil {
			t.Errorf("invalid filter accepted: %+v", r)
		}
	}
}
