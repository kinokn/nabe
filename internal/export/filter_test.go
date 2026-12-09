package export

import (
	"testing"

	"nabe/internal/fileindex"
	"nabe/internal/media"
)

func TestInputFilter(t *testing.T) {
	filter, err := (InputFilter{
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
		name   string
		status fileindex.ProbeStatus
		media  *media.Info
		match  MatchStatus
	}{
		{"record.flv", fileindex.Pending, nil, Waiting},
		{"éP01.MKV", fileindex.Ready, info("H264"), Matched},
		{"πος.webm", fileindex.Ready, info("av1"), Matched},
		{"EP01.mp4", fileindex.Ready, info("av1"), Matched},
		{"EP01.mp4", fileindex.Ready, info("hevc"), Excluded},
		{"hidden.mkv", fileindex.Pending, nil, Excluded},
		{"movie.SMALL.MP4", fileindex.Pending, nil, Excluded},
		{"hide.flv", fileindex.Ready, info("h264"), Excluded},
		{"broken.mp4", fileindex.Failed, nil, Undetermined},
		{"missing.mp4", fileindex.Ready, info(""), Undetermined},
		{"empty.mp4", fileindex.Ready, nil, Undetermined},
		{"record.xml", "", nil, Excluded},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := fileindex.File{Path: "/other/hide.flv/" + test.name, Kind: fileindex.KindOf(test.name), ProbeStatus: test.status, Media: test.media}
			result := filter.Match(file)
			if result.Status != test.match || test.match == Undetermined && result.Detail == "" {
				t.Fatalf("match: %+v, want %s", result, test.match)
			}
		})
	}
	pending := fileindex.File{Path: "pending.mp4", Kind: fileindex.Video, ProbeStatus: fileindex.Pending}
	if match := (Filter{}).Match(pending); match.Status != Matched {
		t.Fatalf("empty filter should match a video without probing: %+v", match)
	}
	for _, rules := range []InputFilter{
		{Include: []string{"[A-Z"}}, {Exclude: []string{"x[]"}}, {Include: []string{""}}, {Include: []string{"folder/*.mkv"}}, {Exclude: []string{`x\*.flv`}}, {Codec: []string{"h.265"}},
	} {
		if _, err := rules.Compile(); err == nil {
			t.Errorf("accepted invalid rules %+v", rules)
		}
	}
}
