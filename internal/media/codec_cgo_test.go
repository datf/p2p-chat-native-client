//go:build cgo && !nocgo && !android

package media

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
)

func TestNativeOpusAndVP8Codecs(t *testing.T) {
	oc, err := NewOpusCodec()
	if err != nil {
		t.Fatalf("NewOpusCodec: %v", err)
	}
	defer oc.Close()

	// Generate 20ms of 48kHz mono 440Hz sine wave.
	pcm := make([]byte, opusFrameBytes)
	for i := 0; i < opusFrameSize; i++ {
		v := int16(12000 * math.Sin(2*math.Pi*440*float64(i)/opusSampleRate))
		pcm[2*i] = byte(v)
		pcm[2*i+1] = byte(v >> 8)
	}
	pkt, err := oc.EncodePCM(pcm)
	if err != nil || len(pkt) == 0 {
		t.Fatalf("Opus EncodePCM failed: %v (len=%d)", err, len(pkt))
	}
	decPCM, err := oc.DecodeOpus(pkt)
	if err != nil || len(decPCM) != opusFrameBytes {
		t.Fatalf("Opus DecodeOpus failed: %v (len=%d, want %d)", err, len(decPCM), opusFrameBytes)
	}
	if !ComputePCMSpeaking(decPCM) {
		t.Fatal("expected decoded 440Hz tone to trigger speaking detection")
	}

	vc, err := NewVP8Codec()
	if err != nil {
		t.Fatalf("NewVP8Codec: %v", err)
	}
	defer vc.Close()

	src := image.NewRGBA(image.Rect(0, 0, 160, 120))
	draw.Draw(src, src.Bounds(), &image.Uniform{C: color.RGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}}, image.Point{}, draw.Src)
	vp8, err := vc.EncodeImage(src)
	if err != nil || len(vp8) == 0 {
		t.Fatalf("VP8 EncodeImage failed: %v (len=%d)", err, len(vp8))
	}
	decImg, err := vc.DecodeVP8(vp8)
	if err != nil || decImg == nil {
		t.Fatalf("VP8 DecodeVP8 failed: %v", err)
	}
	if decImg.Bounds().Dx() != 160 || decImg.Bounds().Dy() != 120 {
		t.Fatalf("VP8 decoded bounds = %v, want 160x120", decImg.Bounds())
	}
}
