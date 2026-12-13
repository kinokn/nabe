package media

import "testing"

func TestCheckOutput(t *testing.T) {
	video := Stream{Type: "video", Codec: "hevc", Width: 1920, Height: 1080, PixelFormat: "yuv420p10le", Transfer: "smpte2084"}
	audio := Stream{Index: 1, Type: "audio", Codec: "flac", Channels: 6, SampleRate: "48000"}
	mapped := []Mapping{{Stream: video, Action: "av1"}, {Stream: audio, Action: "aac"}}
	video.Codec, audio.Codec = "av1", "aac"
	var out Info
	out.Format.Name = "mov,mp4,m4a,3gp,3g2,mj2"
	out.Format.Duration = "20.04"
	out.Streams = []Stream{video, audio}
	if err := out.CheckOutput(mapped, "mp4", 20); err != nil {
		t.Fatal(err)
	}
	for problem, change := range map[string]func(*Info){
		"dimensions": func(m *Info) { m.Streams[0].Height = 540 },
		"HDR":        func(m *Info) { m.Streams[0].Transfer = "bt709" },
		"depth":      func(m *Info) { m.Streams[0].PixelFormat = "yuv420p" },
		"audio":      func(m *Info) { m.Streams = m.Streams[:1] },
		"channels":   func(m *Info) { m.Streams[1].Channels = 2 },
		"codec":      func(m *Info) { m.Streams[0].Codec = "hevc" },
		"container":  func(m *Info) { m.Format.Name = "matroska,webm" },
	} {
		bad := out
		bad.Streams = []Stream{video, audio}
		change(&bad)
		if err := bad.CheckOutput(mapped, "mp4", 20); err == nil {
			t.Errorf("missed change: %s", problem)
		}
	}
}
