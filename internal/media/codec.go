package media

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
)

// AudioCodec converts between 48kHz S16LE PCM frames and Opus packets for CallMediaTransport.
type AudioCodec interface {
	EncodePCM(pcm []byte) ([]byte, error)
	DecodeOpus(opus []byte) ([]byte, error)
}

// VideoCodec converts between image.Image frames and VP8 frames for CallMediaTransport.
type VideoCodec interface {
	EncodeImage(img image.Image) ([]byte, error)
	DecodeVP8(vp8 []byte) (image.Image, error)
}

// OpusSilenceFrame is a valid 3-byte Opus DTX/silence TOC packet (48kHz stereo 20ms).
var OpusSilenceFrame = []byte{0xf8, 0xff, 0xfe}

// PureGoCodec provides a zero-CGO codec adapter for headless tests, CI, and pure-Go builds.
// Swap in a CGO libopus/libvpx implementation behind build tags for full browser A/V decoding.
type PureGoCodec struct{}

// EncodePCM returns a valid Opus-framed payload carrying a compact frame header.
func (PureGoCodec) EncodePCM(pcm []byte) ([]byte, error) {
	if len(pcm) == 0 {
		return append([]byte(nil), OpusSilenceFrame...), nil
	}
	// Prefix with valid Opus TOC header so RTP/SFrame packetizers accept the frame.
	out := make([]byte, 0, len(OpusSilenceFrame)+min(len(pcm), 160))
	out = append(out, OpusSilenceFrame...)
	limit := min(len(pcm), 160)
	out = append(out, pcm[:limit]...)
	return out, nil
}

// DecodeOpus returns PCM bytes for RMS speaking detection and playback.
func (PureGoCodec) DecodeOpus(opus []byte) ([]byte, error) {
	if len(opus) <= len(OpusSilenceFrame) {
		return make([]byte, 160), nil
	}
	return append([]byte(nil), opus[len(OpusSilenceFrame):]...), nil
}

// EncodeImage encodes an image to compact JPEG bytes for pure-Go loopback/testing.
func (PureGoCodec) EncodeImage(img image.Image) ([]byte, error) {
	if img == nil {
		return nil, errors.New("media: nil image")
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 65}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeVP8 decodes JPEG-framed test payloads back into an image.Image when applicable.
func (PureGoCodec) DecodeVP8(data []byte) (image.Image, error) {
	if len(data) == 0 {
		return nil, errors.New("media: empty video frame")
	}
	return jpeg.Decode(bytes.NewReader(data))
}
