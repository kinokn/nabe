package deps

type VideoCodec string

const (
	AV1  VideoCodec = "av1"
	HEVC VideoCodec = "hevc"
	H264 VideoCodec = "h264"
)

func VideoCodecs() [3]VideoCodec { return [3]VideoCodec{AV1, HEVC, H264} }

func (c VideoCodec) Encoder() string {
	switch c {
	case AV1, HEVC, H264:
		return string(c) + "_nvenc"
	default:
		return ""
	}
}
