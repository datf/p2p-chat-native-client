//go:build !cgo || nocgo

package media

import (
	"errors"
	"image"
)

var errNoHardware = errors.New("media: hardware capture unavailable in non-CGO build")

type audioPlayer interface {
	Write(pcm []byte) (int, error)
	WritePeer(peerID string, pcm []byte) error
	SetPeerGain(peerID string, gain float64)
	SetOutputMuted(muted bool)
	RemovePeer(peerID string)
	Close() error
}

func hwAudioInputs() []DeviceInfo {
	return []DeviceInfo{
		{ID: "default", Name: "System Default Microphone", Kind: "audio_input", IsDefault: true},
	}
}

func hwAudioOutputs() []DeviceInfo {
	return []DeviceInfo{
		{ID: "default", Name: "System Default Output", Kind: "audio_output", IsDefault: true},
	}
}

func hwVideoInputs() []DeviceInfo {
	return []DeviceInfo{
		{ID: "default", Name: "System Default Camera", Kind: "video_input", IsDefault: true},
	}
}

func hwStartMic(_ string, _ <-chan struct{}, _ func(pcm []byte, rms float64)) error {
	return errNoHardware
}

func hwStartCamera(_ string, _ VideoCaptureConfig, _ <-chan struct{}, _ func(image.Image)) error {
	return errNoHardware
}

func hwStartScreen(_ <-chan struct{}, _ func() VideoCaptureConfig, _ func() bool, _ func(bgra []byte, srcW, srcH int)) error {
	return errNoHardware
}

func newAudioPlayer(_ string) (audioPlayer, error) {
	return nil, errNoHardware
}
