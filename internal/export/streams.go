package export

import (
	"fmt"

	"nabe/internal/media"
)

// One mapping per source stream, including reviewed omissions. Stream indices
// belong to the input. The muxer may reorder attachments and cover art.
func (s Settings) mappings(info media.Info, overlay bool) ([]media.Mapping, error) {
	var mappings []media.Mapping
	videos := 0
	previous := -1
	for _, stream := range info.Streams {
		if stream.Index <= previous || stream.Type == "" {
			return nil, fmt.Errorf("invalid stream index or type at #%d", stream.Index)
		}
		previous = stream.Index
		m := media.Mapping{Index: stream.Index, Codec: stream.Codec}
		switch {
		case stream.IsVideo():
			videos++
			if videos > 1 {
				return nil, fmt.Errorf("multiple video streams are not supported")
			}
			if err := stream.CheckVideo(overlay); err != nil {
				return nil, err
			}
			m.Codec = string(s.Encoding.Codec)
		case stream.Type == "audio":
			if stream.Channels <= 0 {
				return nil, fmt.Errorf("unknown channel count for audio #%d", stream.Index)
			}
			if s.Encoding.Audio == "aac" {
				m.Codec = "aac"
			}
		case stream.Type == "attachment" && s.Export.Container == "mp4":
			m.DropReason = "MP4 does not support attachments"
		case stream.Type == "subtitle":
			switch s.Export.Container {
			case "mp4":
				switch stream.Codec {
				case "ass", "ssa", "subrip", "hdmv_pgs_subtitle", "dvd_subtitle", "dvb_subtitle":
					m.DropReason = "cannot copy " + stream.Codec + " subtitles to MP4"
				}
			case "mkv":
				if stream.Codec == "mov_text" {
					m.DropReason = "cannot copy mov_text subtitles to Matroska"
				}
			}
		case stream.Type == "data" && s.Export.Container == "mkv":
			m.DropReason = "Matroska does not support data tracks"
		}
		if m.DropReason != "" {
			if !s.Encoding.AllowDropUnsupportedStreams {
				return nil, fmt.Errorf("stream #%d (%s): %s", stream.Index, stream.Codec, m.DropReason)
			}
			m.Codec = ""
		} else if stream.Codec == "" {
			return nil, fmt.Errorf("unknown codec for stream #%d", stream.Index)
		}
		mappings = append(mappings, m)
	}
	return mappings, nil
}
