package media

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestProbeHonorsDeadline(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "ffprobe")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nexec sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := Probe(ctx, tool, "sample.mp4"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
}

func TestProbeParsesVideoAndAudio(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "ffprobe")
	const script = `#!/bin/sh
case "$*" in
	*audio-only.mp4) printf '%s' '{"streams":[{"codec_type":"audio"}],"format":{"format_name":"mp4"}}';;
	*) printf '%s' '{"streams":[
		{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"avg_frame_rate":"30000/1001"},
		{"index":1,"codec_type":"audio","codec_name":"aac","sample_rate":"48000","channels":2,"channel_layout":"stereo","bit_rate":"128000"}],
		"format":{"format_name":"matroska,webm","duration":"3.5","bit_rate":"512000"}}';;
esac
`
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	info, err := Probe(t.Context(), tool, "sample.mkv")
	if err != nil {
		t.Fatal(err)
	}
	if info.Format.Name != "matroska,webm" || info.Format.Bitrate != "512000" || info.Duration() != 3.5 {
		t.Fatalf("container metadata: %+v", info.Format)
	}
	if video := info.Video(); video.Codec != "h264" || video.Width != 1920 || video.Height != 1080 || video.FPS != "30000/1001" {
		t.Fatalf("video metadata: %+v", video)
	}
	wantAudio := Stream{Index: 1, Type: "audio", Codec: "aac", SampleRate: "48000", Channels: 2, ChannelLayout: "stereo", Bitrate: "128000"}
	if len(info.Streams) != 2 || !reflect.DeepEqual(info.Streams[1], wantAudio) {
		t.Fatalf("audio metadata: %+v", info.Streams)
	}
	if _, err := Probe(t.Context(), tool, "audio-only.mp4"); err == nil {
		t.Fatal("accepted media without a video stream")
	}
}
