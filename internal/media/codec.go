package media

import "slices"

type VideoCodec string

const (
	AV1  VideoCodec = "av1"
	HEVC VideoCodec = "hevc"
	H264 VideoCodec = "h264"
)

func VideoCodecs() [3]VideoCodec { return [3]VideoCodec{AV1, HEVC, H264} }

func (c VideoCodec) Valid() bool {
	codecs := VideoCodecs()
	return slices.Contains(codecs[:], c)
}
