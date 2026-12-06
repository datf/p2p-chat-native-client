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

func make1pxGridBGRA(w, h, step int) []byte {
	bgra := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := (y*w + x) * 4
			if y%step == 0 || x%step == 0 {
				bgra[off+0] = 255
				bgra[off+1] = 255
				bgra[off+2] = 255
			}
			bgra[off+3] = 255
		}
	}
	return bgra
}

func assertProjectedGridPreserved(t *testing.T, label string, img *image.RGBA, srcW, srcH, step int) {
	t.Helper()
	dstW, dstH := img.Bounds().Dx(), img.Bounds().Dy()
	// Check every projected horizontal 1px line.
	for sy := 0; sy < srcH; sy += step {
		dy := (sy * dstH) / srcH
		if dy >= dstH {
			dy = dstH - 1
		}
		var maxLum uint8
		for dx := 0; dx < dstW; dx++ {
			i := dy*img.Stride + dx*4
			if img.Pix[i] > maxLum {
				maxLum = img.Pix[i]
			}
		}
		if maxLum == 0 {
			t.Fatalf("%s: projected horizontal 1px line sy=%d -> dy=%d vanished (luminance=0)", label, sy, dy)
		}
	}
	// Check every projected vertical 1px line.
	for sx := 0; sx < srcW; sx += step {
		dx := (sx * dstW) / srcW
		if dx >= dstW {
			dx = dstW - 1
		}
		var maxLum uint8
		for dy := 0; dy < dstH; dy++ {
			i := dy*img.Stride + dx*4
			if img.Pix[i] > maxLum {
				maxLum = img.Pix[i]
			}
		}
		if maxLum == 0 {
			t.Fatalf("%s: projected vertical 1px line sx=%d -> dx=%d vanished (luminance=0)", label, sx, dx)
		}
	}
}

func computePSNR(a, b *image.RGBA) float64 {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	var sumSq float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ia := y*a.Stride + x*4
			ib := y*b.Stride + x*4
			for c := 0; c < 3; c++ {
				d := float64(a.Pix[ia+c]) - float64(b.Pix[ib+c])
				sumSq += d * d
			}
		}
	}
	mse := sumSq / float64(w*h*3)
	if mse <= 1e-9 {
		return 99.0
	}
	return 10 * math.Log10((255.0*255.0)/mse)
}

func TestThinStrokePreservationAndNativeVP8PSNR(t *testing.T) {
	const srcW, srcH, step = 1920, 1080, 12
	bgra := make1pxGridBGRA(srcW, srcH, step)

	// 1. ScaleBGRAToRGBA 1080p -> 640x360 (3x) and 1080p -> 1280x720 (1.5x).
	dst360 := image.NewRGBA(image.Rect(0, 0, 640, 360))
	ScaleBGRAToRGBA(bgra, srcW, srcH, dst360)
	assertProjectedGridPreserved(t, "ScaleBGRAToRGBA 1080p->360p", dst360, srcW, srcH, step)

	dst720 := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	ScaleBGRAToRGBA(bgra, srcW, srcH, dst720)
	assertProjectedGridPreserved(t, "ScaleBGRAToRGBA 1080p->720p", dst720, srcW, srcH, step)

	// 2. ScaleRGBAToRGBA 1080p -> 640x360 (tile display minification).
	srcRGBA := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	ScaleBGRAToRGBA(bgra, srcW, srcH, srcRGBA)
	tile360 := image.NewRGBA(image.Rect(0, 0, 640, 360))
	ScaleRGBAToRGBA(srcRGBA, tile360)
	assertProjectedGridPreserved(t, "ScaleRGBAToRGBA 1080p->360p", tile360, srcW, srcH, step)

	// 3. EncodeBGRA -> DecodeVP8ForPeer (720p downscaled and 1080p Native).
	vc, err := NewVP8Codec()
	if err != nil {
		t.Fatalf("NewVP8Codec: %v", err)
	}
	defer vc.Close()

	enc720, err := vc.EncodeBGRA(bgra, srcW, srcH, 1280, 720, 15)
	if err != nil || len(enc720) == 0 {
		t.Fatalf("EncodeBGRA 720p: err=%v len=%d", err, len(enc720))
	}
	dec720, err := vc.DecodeVP8ForPeer("grid-720", enc720)
	if err != nil {
		t.Fatalf("DecodeVP8ForPeer 720p: %v", err)
	}
	assertProjectedGridPreserved(t, "VP8 1080p->720p", dec720.(*image.RGBA), srcW, srcH, step)

	encNative, err := vc.EncodeBGRA(bgra, srcW, srcH, 0, 0, 15)
	if err != nil || len(encNative) == 0 {
		t.Fatalf("EncodeBGRA Native: err=%v len=%d", err, len(encNative))
	}
	decNative, err := vc.DecodeVP8ForPeer("grid-native", encNative)
	if err != nil {
		t.Fatalf("DecodeVP8ForPeer Native: %v", err)
	}
	decNativeRGBA := decNative.(*image.RGBA)
	assertProjectedGridPreserved(t, "VP8 1080p Native", decNativeRGBA, srcW, srcH, step)

	// 4. Verify Native 1080p VP8 PSNR >= 32 dB on high-contrast text-like pattern.
	textBGRA := make([]byte, srcW*srcH*4)
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			off := (y*srcW + x) * 4
			// Simulated dark terminal with crisp 2px glyph bars in 8x16 cells.
			cellX, cellY := x%8, y%16
			if ((cellY >= 4 && cellY <= 5) || (cellY >= 10 && cellY <= 11)) && cellX >= 1 && cellX <= 6 {
				textBGRA[off+0] = 220
				textBGRA[off+1] = 235
				textBGRA[off+2] = 220
			} else {
				textBGRA[off+0] = 24
				textBGRA[off+1] = 20
				textBGRA[off+2] = 18
			}
			textBGRA[off+3] = 255
		}
	}
	textRef := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	ScaleBGRAToRGBA(textBGRA, srcW, srcH, textRef)
	vc.RequestKeyFrame()
	encText, err := vc.EncodeBGRA(textBGRA, srcW, srcH, 0, 0, 15)
	if err != nil || len(encText) == 0 {
		t.Fatalf("EncodeBGRA text pattern: err=%v len=%d", err, len(encText))
	}
	decText, err := vc.DecodeVP8ForPeer("text-native", encText)
	if err != nil {
		t.Fatalf("DecodeVP8ForPeer text pattern: %v", err)
	}
	psnr := computePSNR(textRef, decText.(*image.RGBA))
	if psnr < 32.0 {
		t.Fatalf("Native 1080p VP8 PSNR = %.2f dB, want >= 32.0 dB", psnr)
	}
}

func BenchmarkScaleBGRAToRGBA1080pNative(b *testing.B) {
	bgra := make1pxGridBGRA(1920, 1080, 12)
	dst := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ScaleBGRAToRGBA(bgra, 1920, 1080, dst)
	}
}

func BenchmarkScaleBGRAToRGBA1080pTo720p(b *testing.B) {
	bgra := make1pxGridBGRA(1920, 1080, 12)
	dst := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ScaleBGRAToRGBA(bgra, 1920, 1080, dst)
	}
}

func BenchmarkScaleRGBAToRGBA1080pTo640x360(b *testing.B) {
	bgra := make1pxGridBGRA(1920, 1080, 12)
	src := image.NewRGBA(image.Rect(0, 0, 1920, 1080))
	ScaleBGRAToRGBA(bgra, 1920, 1080, src)
	dst := image.NewRGBA(image.Rect(0, 0, 640, 360))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ScaleRGBAToRGBA(src, dst)
	}
}

func BenchmarkEncodeBGRA1080pNative(b *testing.B) {
	vc, err := NewVP8Codec()
	if err != nil {
		b.Fatalf("NewVP8Codec: %v", err)
	}
	defer vc.Close()

	bgra := make1pxGridBGRA(1920, 1080, 12)
	if _, err := vc.EncodeBGRA(bgra, 1920, 1080, 0, 0, 15); err != nil {
		b.Fatalf("warmup EncodeBGRA Native: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bgra[(i*997)%len(bgra)] ^= 0x55
		if _, err := vc.EncodeBGRA(bgra, 1920, 1080, 0, 0, 15); err != nil {
			b.Fatalf("EncodeBGRA Native: %v", err)
		}
	}
}
