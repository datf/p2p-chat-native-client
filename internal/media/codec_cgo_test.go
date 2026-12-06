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
	if _, ok := decImg.(*image.RGBA); !ok {
		t.Fatalf("expected *image.RGBA for zero-copy Fyne GL upload, got %T", decImg)
	}
	if decImg.Bounds().Dx() != 160 || decImg.Bounds().Dy() != 120 {
		t.Fatalf("VP8 decoded bounds = %v, want 160x120", decImg.Bounds())
	}
}

func TestFitDimensionsAspectPreserving(t *testing.T) {
	cases := []struct {
		srcW, srcH, maxW, maxH int
		wantW, wantH           int
	}{
		{1920, 1080, 1280, 720, 1280, 720},
		{2560, 1440, 1280, 720, 1280, 720},
		{3440, 1440, 1280, 720, 1280, 534}, // 1440 * (1280/3440) = 535.8 -> even 534
		{640, 480, 1280, 720, 640, 480},    // never upscales
		{1920, 1080, 0, 0, 1920, 1080},     // native uncapped
	}
	for _, tc := range cases {
		w, h := FitDimensions(tc.srcW, tc.srcH, tc.maxW, tc.maxH)
		if w != tc.wantW || h != tc.wantH {
			t.Errorf("FitDimensions(%d,%d,%d,%d) = (%d,%d), want (%d,%d)",
				tc.srcW, tc.srcH, tc.maxW, tc.maxH, w, h, tc.wantW, tc.wantH)
		}
		if w%2 != 0 || h%2 != 0 {
			t.Errorf("FitDimensions returned odd dimensions (%d,%d)", w, h)
		}
	}
}

func TestMultiPeerVP8AndOpusDecoders(t *testing.T) {
	oc, err := NewOpusCodec()
	if err != nil {
		t.Fatalf("NewOpusCodec: %v", err)
	}
	defer oc.Close()

	vc, err := NewVP8Codec()
	if err != nil {
		t.Fatalf("NewVP8Codec: %v", err)
	}
	defer vc.Close()

	peers := []struct {
		id    string
		freq  float64
		w, h  int
		color color.RGBA
	}{
		{"peer-1", 330, 160, 120, color.RGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}},
		{"peer-2", 440, 320, 180, color.RGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 0xff}},
		{"peer-3", 550, 240, 160, color.RGBA{R: 0x3b, G: 0x82, B: 0xf6, A: 0xff}},
	}

	for _, p := range peers {
		// Encode distinct audio tone per peer and decode via isolated per-peer Opus decoder.
		pcm := make([]byte, opusFrameBytes)
		for i := 0; i < opusFrameSize; i++ {
			v := int16(10000 * math.Sin(2*math.Pi*p.freq*float64(i)/opusSampleRate))
			pcm[2*i] = byte(v)
			pcm[2*i+1] = byte(v >> 8)
		}
		pkt, err := oc.EncodePCM(pcm)
		if err != nil {
			t.Fatalf("%s EncodePCM: %v", p.id, err)
		}
		decPCM, err := oc.DecodeOpusForPeer(p.id, pkt)
		if err != nil || len(decPCM) != opusFrameBytes {
			t.Fatalf("%s DecodeOpusForPeer failed: err=%v len=%d", p.id, err, len(decPCM))
		}

		// Encode distinct video resolution & color per peer and decode via isolated per-peer VP8 decoder.
		src := image.NewRGBA(image.Rect(0, 0, p.w, p.h))
		draw.Draw(src, src.Bounds(), &image.Uniform{C: p.color}, image.Point{}, draw.Src)
		vp8, err := vc.EncodeImage(src)
		if err != nil || len(vp8) == 0 {
			t.Fatalf("%s EncodeImage: %v", p.id, err)
		}
		img, err := vc.DecodeVP8ForPeer(p.id, vp8)
		if err != nil {
			t.Fatalf("%s DecodeVP8ForPeer: %v", p.id, err)
		}
		rgba, ok := img.(*image.RGBA)
		if !ok {
			t.Fatalf("%s decoded type %T, want *image.RGBA", p.id, img)
		}
		if rgba.Bounds().Dx() != p.w || rgba.Bounds().Dy() != p.h {
			t.Fatalf("%s decoded size = %v, want %dx%d", p.id, rgba.Bounds(), p.w, p.h)
		}
	}

	for _, p := range peers {
		oc.RemovePeerDecoder(p.id)
		vc.RemovePeerDecoder(p.id)
	}
}

func BenchmarkEncodeBGRA1080pTo720p(b *testing.B) {
	vc, err := NewVP8Codec()
	if err != nil {
		b.Fatalf("NewVP8Codec: %v", err)
	}
	defer vc.Close()

	w, h := 1920, 1080
	bgra := make([]byte, w*h*4)
	for i := 0; i < len(bgra); i += 4 {
		bgra[i] = byte((i / 4) & 0xff)
		bgra[i+1] = byte((i / 16) & 0xff)
		bgra[i+2] = 0x80
		bgra[i+3] = 0xff
	}
	// Warm up encoder context.
	if _, err := vc.EncodeBGRA(bgra, w, h, 1280, 720, 15); err != nil {
		b.Fatalf("warmup EncodeBGRA: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bgra[(i*997)%len(bgra)] ^= 0x55
		if _, err := vc.EncodeBGRA(bgra, w, h, 1280, 720, 15); err != nil {
			b.Fatalf("EncodeBGRA: %v", err)
		}
	}
}

func BenchmarkDecodeVP8ToRGBA(b *testing.B) {
	vc, err := NewVP8Codec()
	if err != nil {
		b.Fatalf("NewVP8Codec: %v", err)
	}
	defer vc.Close()

	w, h := 1280, 720
	bgra := make([]byte, w*h*4)
	for i := 0; i < len(bgra); i += 4 {
		bgra[i] = 0x33
		bgra[i+1] = 0x77
		bgra[i+2] = 0xbb
		bgra[i+3] = 0xff
	}
	frame, err := vc.EncodeBGRA(bgra, w, h, 1280, 720, 15)
	if err != nil || len(frame) == 0 {
		b.Fatalf("EncodeBGRA: %v", err)
	}
	// Warm up decoder & ping-pong buffers.
	if _, err := vc.DecodeVP8ForPeer("bench-peer", frame); err != nil {
		b.Fatalf("warmup DecodeVP8ForPeer: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := vc.DecodeVP8ForPeer("bench-peer", frame); err != nil {
			b.Fatalf("DecodeVP8ForPeer: %v", err)
		}
	}
}
