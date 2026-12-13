package media

import (
	"slices"
	"testing"
)

func TestCheckOutputProtectsPictureAndStreams(t *testing.T) {
	video := Stream{Type: "video", Codec: "hevc", Width: 1920, Height: 1080, FPS: "30000/1001", Aspect: "1:1", PixelFormat: "yuv420p10le", Range: "tv", Space: "bt2020nc", Transfer: "smpte2084", Primaries: "bt2020", SideData: []SideData{{Type: "Display Matrix", Matrix: "00000000: 0 -65536 0\n00000001: 65536 0 0\n00000002: 0 0 1073741824", Rotation: 90}}}
	audio := Stream{Index: 1, Type: "audio", Codec: "flac", Channels: 6, SampleRate: "48000"}
	src := Info{Streams: []Stream{video, audio}}
	src.Format.Duration = "20"
	mapped := []Mapping{{Index: 0, Codec: "av1"}, {Index: 1, Codec: "aac"}}
	good := Info{Streams: []Stream{video, audio}}
	good.Format.Name = "mov,mp4,m4a,3gp,3g2,mj2"
	good.Format.Duration = "20.04"
	good.Streams[0].Codec = "av1"
	good.Streams[0].Width, good.Streams[0].Height = video.Height, video.Width
	good.Streams[0].SideData = nil
	good.Streams[1].Codec = "aac"
	if err := good.CheckOutput(src, mapped, "mp4", 0); err != nil {
		t.Fatal(err)
	}
	if err := video.CheckVideo(true); err == nil {
		t.Fatal("accepted unsafe overlay")
	}
	for problem, change := range map[string]func(*Info){
		"rotation":   func(m *Info) { m.Streams[0].SideData = video.SideData },
		"dimensions": func(m *Info) { m.Streams[0].Height = 540 },
		"aspect":     func(m *Info) { m.Streams[0].Aspect = "2:1" },
		"color":      func(m *Info) { m.Streams[0].Transfer = "bt709" },
		"depth":      func(m *Info) { m.Streams[0].PixelFormat = "yuv420p" },
		"rate":       func(m *Info) { m.Streams[0].FPS = "25/1" },
		"audio":      func(m *Info) { m.Streams = m.Streams[:1] },
		"channels":   func(m *Info) { m.Streams[1].Channels = 2 },
		"codec":      func(m *Info) { m.Streams[1].Codec = "flac" },
		"container":  func(m *Info) { m.Format.Name = "matroska,webm" },
		"duration":   func(m *Info) { m.Format.Duration = "N/A" },
		"extra":      func(m *Info) { m.Streams = append(m.Streams, video) },
	} {
		out := good
		out.Streams = slices.Clone(good.Streams)
		change(&out)
		if err := out.CheckOutput(src, mapped, "mp4", 0); err == nil {
			t.Errorf("missed change: %s", problem)
		}
	}
}
