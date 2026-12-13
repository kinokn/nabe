package export

import (
	"fmt"
	"slices"

	"nabe/internal/media"
)

func (s Settings) mappings(info media.Info, overlay bool, omit []int) ([]media.Mapping, error) {
	var mappings []media.Mapping
	video := false
	previous, omitted := -1, 0
	for _, stream := range info.Streams {
		if stream.Index <= previous || stream.Type == "" {
			return nil, fmt.Errorf("invalid stream index or type at #%d", stream.Index)
		}
		previous = stream.Index
		action := "copy"
		switch {
		case stream.IsVideo():
			if video {
				return nil, fmt.Errorf("multiple video streams are not supported")
			}
			video = true
			if err := stream.CheckVideo(overlay); err != nil {
				return nil, err
			}
			action = string(s.Encoding.Codec)
		case stream.Type == "audio":
			if stream.Channels <= 0 {
				return nil, fmt.Errorf("unknown channel count for audio #%d", stream.Index)
			}
			action = s.Encoding.Audio
		case slices.Contains(omit, stream.Index):
			omitted++
			action = "omit"
		}
		mappings = append(mappings, media.Mapping{Stream: stream, Action: action})
	}
	if omitted != len(omit) {
		return nil, fmt.Errorf("only distinct extra streams can be omitted")
	}
	return mappings, nil
}
