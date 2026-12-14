//go:build cgo && !nocgo && !android

package media

/*
#cgo pkg-config: opus vpx
#include <stdlib.h>
#include <string.h>
#include <opus.h>
#include <vpx/vpx_encoder.h>
#include <vpx/vpx_decoder.h>
#include <vpx/vp8cx.h>
#include <vpx/vp8dx.h>
#include "codec_yuv.h"

static int vpx_enc_init_tuned(
	vpx_codec_ctx_t *ctx,
	int w, int h,
	int bitrate_kbps, int fps, int threads, int is_screen
) {
	vpx_codec_enc_cfg_t cfg;
	if (vpx_codec_enc_config_default(vpx_codec_vp8_cx(), &cfg, 0) != VPX_CODEC_OK) {
		return -1;
	}
	cfg.g_w = (unsigned int)w;
	cfg.g_h = (unsigned int)h;
	cfg.g_timebase.num = 1;
	cfg.g_timebase.den = (fps > 0) ? fps : 30;
	cfg.g_threads = (unsigned int)(threads > 0 ? threads : 1);
	cfg.rc_target_bitrate = (unsigned int)bitrate_kbps;
	cfg.rc_min_quantizer = is_screen ? 2 : 4;
	cfg.rc_max_quantizer = is_screen ? 30 : 52;
	cfg.rc_undershoot_pct = 50;
	cfg.rc_overshoot_pct = 100;
	cfg.g_error_resilient = VPX_ERROR_RESILIENT_DEFAULT;
	cfg.g_lag_in_frames = 0;
	cfg.rc_end_usage = VPX_CBR;
	cfg.kf_mode = VPX_KF_AUTO;
	cfg.kf_max_dist = (unsigned int)((fps > 0 ? fps : 15) * 4);
	if (vpx_codec_enc_init(ctx, vpx_codec_vp8_cx(), &cfg, 0) != VPX_CODEC_OK) {
		return -2;
	}
	vpx_codec_control(ctx, VP8E_SET_TOKEN_PARTITIONS, 2);
	vpx_codec_control(ctx, VP8E_SET_CPUUSED, is_screen ? 6 : 8);
	if (is_screen) {
		vpx_codec_control(ctx, VP8E_SET_SCREEN_CONTENT_MODE, 1);
		vpx_codec_control(ctx, VP8E_SET_STATIC_THRESHOLD, 0);
		vpx_codec_control(ctx, VP8E_SET_SHARPNESS, 0);
	}
	return 0;
}

static int vpx_dec_init_vp8(vpx_codec_ctx_t *ctx) {
	if (vpx_codec_dec_init(ctx, vpx_codec_vp8_dx(), NULL, 0) != VPX_CODEC_OK) {
		return -1;
	}
	return 0;
}

static int vpx_encode_img(
	vpx_codec_ctx_t *ctx,
	vpx_image_t *img,
	int64_t pts, int force_kf,
	unsigned char **out_buf, size_t *out_len
) {
	vpx_enc_frame_flags_t flags = force_kf ? VPX_EFLAG_FORCE_KF : 0;
	if (vpx_codec_encode(ctx, img, (vpx_codec_pts_t)pts, 1, flags, VPX_DL_REALTIME) != VPX_CODEC_OK) {
		return -2;
	}
	vpx_codec_iter_t iter = NULL;
	const vpx_codec_cx_pkt_t *pkt = NULL;
	*out_buf = NULL;
	*out_len = 0;
	while ((pkt = vpx_codec_get_cx_data(ctx, &iter)) != NULL) {
		if (pkt->kind == VPX_CODEC_CX_FRAME_PKT && pkt->data.frame.sz > 0) {
			unsigned char *copy = (unsigned char *)malloc(pkt->data.frame.sz);
			if (!copy) {
				return -3;
			}
			memcpy(copy, pkt->data.frame.buf, pkt->data.frame.sz);
			*out_buf = copy;
			*out_len = pkt->data.frame.sz;
			return 0;
		}
	}
	return 0;
}

static int vpx_decode_frame(
	vpx_codec_ctx_t *ctx,
	const unsigned char *data, size_t data_len,
	int *out_w, int *out_h,
	vpx_image_t **out_img
) {
	if (vpx_codec_decode(ctx, data, (unsigned int)data_len, NULL, 0) != VPX_CODEC_OK) {
		return -1;
	}
	vpx_codec_iter_t iter = NULL;
	vpx_image_t *img = vpx_codec_get_frame(ctx, &iter);
	if (!img) {
		return -2;
	}
	*out_w = (int)img->d_w;
	*out_h = (int)img->d_h;
	*out_img = img;
	return 0;
}
*/
import "C"

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

const (
	opusSampleRate  = 48000
	opusChannels    = 1
	opusFrameSize   = 960 // 20ms @ 48kHz
	opusFrameBytes  = opusFrameSize * opusChannels * 2
	opusMaxPacket   = 4000
	vp8KeyframeStep = 60
)

// OpusCodec encodes and decodes 48kHz mono S16LE PCM using libopus,
// maintaining independent per-peer decoder states for multi-speaker calls.
type OpusCodec struct {
	mu       sync.Mutex
	enc      *C.OpusEncoder
	dec      *C.OpusDecoder
	peerDecs map[string]*C.OpusDecoder
	closed   bool
}

// NewOpusCodec initializes a libopus VoIP encoder and default decoder.
func NewOpusCodec() (*OpusCodec, error) {
	var encErr, decErr C.int
	enc := C.opus_encoder_create(opusSampleRate, opusChannels, C.OPUS_APPLICATION_VOIP, &encErr)
	if encErr != C.OPUS_OK || enc == nil {
		return nil, fmt.Errorf("opus_encoder_create failed: %d", int(encErr))
	}
	dec := C.opus_decoder_create(opusSampleRate, opusChannels, &decErr)
	if decErr != C.OPUS_OK || dec == nil {
		C.opus_encoder_destroy(enc)
		return nil, fmt.Errorf("opus_decoder_create failed: %d", int(decErr))
	}
	c := &OpusCodec{
		enc:      enc,
		dec:      dec,
		peerDecs: make(map[string]*C.OpusDecoder),
	}
	runtime.SetFinalizer(c, (*OpusCodec).Close)
	return c, nil
}

// Close releases all libopus encoder and per-peer decoder resources.
func (c *OpusCodec) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.enc != nil {
		C.opus_encoder_destroy(c.enc)
		c.enc = nil
	}
	if c.dec != nil {
		C.opus_decoder_destroy(c.dec)
		c.dec = nil
	}
	for peerID, dec := range c.peerDecs {
		if dec != nil {
			C.opus_decoder_destroy(dec)
		}
		delete(c.peerDecs, peerID)
	}
}

// RemovePeerDecoder destroys the per-peer Opus decoder for peerID.
func (c *OpusCodec) RemovePeerDecoder(peerID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if dec, ok := c.peerDecs[peerID]; ok {
		if dec != nil {
			C.opus_decoder_destroy(dec)
		}
		delete(c.peerDecs, peerID)
	}
}

// EncodePCM encodes a 48kHz mono S16LE PCM frame (padded/truncated to 20ms) into an Opus packet.
func (c *OpusCodec) EncodePCM(pcm []byte) ([]byte, error) {
	if len(pcm) == 0 {
		return append([]byte(nil), OpusSilenceFrame...), nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enc == nil {
		return PureGoCodec{}.EncodePCM(pcm)
	}
	var samples [opusFrameSize]C.opus_int16
	n := min(len(pcm)/2, opusFrameSize)
	for i := 0; i < n; i++ {
		samples[i] = C.opus_int16(int16(pcm[2*i]) | int16(pcm[2*i+1])<<8)
	}
	out := make([]byte, opusMaxPacket)
	written := C.opus_encode(c.enc, &samples[0], opusFrameSize, (*C.uchar)(unsafe.Pointer(&out[0])), opusMaxPacket)
	if written < 0 {
		return nil, fmt.Errorf("opus_encode failed: %d", int(written))
	}
	return out[:int(written)], nil
}

// DecodeOpus decodes an Opus packet using the default decoder.
func (c *OpusCodec) DecodeOpus(opus []byte) ([]byte, error) {
	return c.DecodeOpusForPeer("", opus)
}

// DecodeOpusForPeer decodes an Opus packet using an isolated per-peer libopus decoder.
func (c *OpusCodec) DecodeOpusForPeer(peerID string, opus []byte) ([]byte, error) {
	if len(opus) <= len(OpusSilenceFrame) {
		return make([]byte, opusFrameBytes), nil
	}
	if bytes.HasPrefix(opus, OpusSilenceFrame) && len(opus) > len(OpusSilenceFrame) {
		return PureGoCodec{}.DecodeOpus(opus)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return PureGoCodec{}.DecodeOpus(opus)
	}
	dec := c.dec
	if peerID != "" {
		var ok bool
		dec, ok = c.peerDecs[peerID]
		if !ok || dec == nil {
			var decErr C.int
			created := C.opus_decoder_create(opusSampleRate, opusChannels, &decErr)
			if decErr != C.OPUS_OK || created == nil {
				return PureGoCodec{}.DecodeOpus(opus)
			}
			c.peerDecs[peerID] = created
			dec = created
		}
	}
	if dec == nil {
		return PureGoCodec{}.DecodeOpus(opus)
	}
	var samples [opusFrameSize * 6]C.opus_int16
	decoded := C.opus_decode(dec, (*C.uchar)(unsafe.Pointer(&opus[0])), C.opus_int32(len(opus)), &samples[0], opusFrameSize*6, 0)
	if decoded < 0 {
		return PureGoCodec{}.DecodeOpus(opus)
	}
	out := make([]byte, int(decoded)*2)
	for i := 0; i < int(decoded); i++ {
		v := uint16(samples[i])
		out[2*i] = byte(v)
		out[2*i+1] = byte(v >> 8)
	}
	return out, nil
}

type vp8Encoder struct {
	mu         sync.Mutex
	ctx        C.vpx_codec_ctx_t
	init       bool
	encImg     C.vpx_image_t
	encImgInit bool
	w, h, fps  int
	isScreen   bool
	pts        int64
	forceKF    atomic.Bool
}

func (e *vp8Encoder) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.encImgInit {
		C.vpx_img_free(&e.encImg)
		e.encImgInit = false
	}
	if e.init {
		C.vpx_codec_destroy(&e.ctx)
		e.init = false
	}
}

func vp8BitrateForSize(w, h int, isScreen bool) int {
	px := w * h
	if isScreen {
		switch {
		case px <= 1280*720:
			return 2000
		case px <= 1920*1080:
			return 4000
		case px <= 2560*1440:
			return 6000
		default:
			return 8000
		}
	}
	switch {
	case px <= 640*360:
		return 450
	case px <= 640*480:
		return 800
	case px <= 1280*720:
		return 1500
	case px <= 1920*1080:
		return 2500
	default:
		return 4000
	}
}

func vp8ThreadCount() int {
	return min(max(runtime.NumCPU()/2, 2), 4)
}

func (e *vp8Encoder) ensureLocked(w, h, fps int, isScreen bool) error {
	if fps <= 0 {
		if isScreen {
			fps = 15
		} else {
			fps = 24
		}
	}
	if e.init && e.encImgInit && e.w == w && e.h == h && e.fps == fps && e.isScreen == isScreen {
		return nil
	}
	if e.encImgInit {
		C.vpx_img_free(&e.encImg)
		e.encImgInit = false
	}
	if e.init {
		C.vpx_codec_destroy(&e.ctx)
		e.init = false
	}
	screenFlag := C.int(0)
	if isScreen {
		screenFlag = 1
	}
	bitrate := vp8BitrateForSize(w, h, isScreen)
	if rc := C.vpx_enc_init_tuned(&e.ctx, C.int(w), C.int(h), C.int(bitrate), C.int(fps), C.int(vp8ThreadCount()), screenFlag); rc != 0 {
		return fmt.Errorf("vpx_enc_init_tuned(%dx%d) failed: %d", w, h, int(rc))
	}
	if C.vpx_img_alloc(&e.encImg, C.VPX_IMG_FMT_I420, C.uint(w), C.uint(h), 16) == nil {
		C.vpx_codec_destroy(&e.ctx)
		return fmt.Errorf("vpx_img_alloc(%dx%d) failed", w, h)
	}
	e.init = true
	e.encImgInit = true
	e.w = w
	e.h = h
	e.fps = fps
	e.isScreen = isScreen
	e.pts = 0
	return nil
}

func (e *vp8Encoder) encodeCurrentImgLocked() ([]byte, error) {
	forceKF := C.int(0)
	kfStep := int64(max(e.fps*4, vp8KeyframeStep))
	if e.pts%kfStep == 0 || e.forceKF.Swap(false) {
		forceKF = 1
	}
	var outBuf *C.uchar
	var outLen C.size_t
	rc := C.vpx_encode_img(&e.ctx, &e.encImg, C.int64_t(e.pts), forceKF, &outBuf, &outLen)
	e.pts++
	if rc != 0 {
		return nil, fmt.Errorf("vpx_encode_img failed: %d", int(rc))
	}
	if outBuf == nil || outLen == 0 {
		return nil, nil
	}
	defer C.free(unsafe.Pointer(outBuf))
	return C.GoBytes(unsafe.Pointer(outBuf), C.int(outLen)), nil
}

type vp8PeerDecoder struct {
	mu     sync.Mutex
	ctx    C.vpx_codec_ctx_t
	init   bool
	bufs   [3]*image.RGBA
	bufIdx int
}

func (d *vp8PeerDecoder) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.init {
		C.vpx_codec_destroy(&d.ctx)
		d.init = false
	}
}

func (d *vp8PeerDecoder) decode(data []byte) (image.Image, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.init {
		if rc := C.vpx_dec_init_vp8(&d.ctx); rc != 0 {
			return nil, fmt.Errorf("vpx_dec_init failed: %d", int(rc))
		}
		d.init = true
	}
	var w, h C.int
	var vpxImg *C.vpx_image_t
	rc := C.vpx_decode_frame(
		&d.ctx,
		(*C.uchar)(unsafe.Pointer(&data[0])), C.size_t(len(data)),
		&w, &h, &vpxImg,
	)
	if rc != 0 || vpxImg == nil {
		return nil, fmt.Errorf("vpx_decode_frame failed: %d", int(rc))
	}
	iw, ih := int(w), int(h)
	buf := d.bufs[d.bufIdx]
	if buf == nil || buf.Bounds().Dx() != iw || buf.Bounds().Dy() != ih {
		buf = image.NewRGBA(image.Rect(0, 0, iw, ih))
		d.bufs[d.bufIdx] = buf
	}
	C.i420_to_rgba_into(vpxImg, (*C.uint8_t)(unsafe.Pointer(&buf.Pix[0])))
	d.bufIdx = (d.bufIdx + 1) % len(d.bufs)
	return buf, nil
}

// VP8Codec encodes and decodes VP8 frames using libvpx with independent camera/screen
// encoders and per-peer decoders writing directly into ping-pong *image.RGBA buffers.
type VP8Codec struct {
	camEnc    vp8Encoder
	screenEnc vp8Encoder

	decMu    sync.Mutex
	peerDecs map[string]*vp8PeerDecoder
	closed   bool
}

// NewVP8Codec initializes a libvpx VP8 codec manager.
func NewVP8Codec() (*VP8Codec, error) {
	c := &VP8Codec{
		peerDecs: make(map[string]*vp8PeerDecoder),
	}
	// Verify libvpx decoder initializes cleanly on this host.
	var probe C.vpx_codec_ctx_t
	if rc := C.vpx_dec_init_vp8(&probe); rc != 0 {
		return nil, fmt.Errorf("vpx_dec_init failed: %d", int(rc))
	}
	C.vpx_codec_destroy(&probe)
	runtime.SetFinalizer(c, (*VP8Codec).Close)
	return c, nil
}

// RequestKeyFrame requests that the next camera and screen encode emit a VP8 keyframe.
func (c *VP8Codec) RequestKeyFrame() {
	c.camEnc.forceKF.Store(true)
	c.screenEnc.forceKF.Store(true)
}

// RequestKeyFrameForKind requests a VP8 keyframe only on the specified media encoder ("screen" vs camera).
func (c *VP8Codec) RequestKeyFrameForKind(mediaKind string) {
	if mediaKind == "screen" {
		c.screenEnc.forceKF.Store(true)
		return
	}
	c.camEnc.forceKF.Store(true)
}

// HasPendingScreenKeyFrame reports whether a screen keyframe has been requested (e.g. via RTCP PLI).
func (c *VP8Codec) HasPendingScreenKeyFrame() bool {
	return c.screenEnc.forceKF.Load()
}

// Close releases all libvpx encoder and decoder contexts.
func (c *VP8Codec) Close() {
	c.camEnc.close()
	c.screenEnc.close()
	c.decMu.Lock()
	c.closed = true
	decs := make([]*vp8PeerDecoder, 0, len(c.peerDecs))
	for peerID, d := range c.peerDecs {
		decs = append(decs, d)
		delete(c.peerDecs, peerID)
	}
	c.decMu.Unlock()
	for _, d := range decs {
		d.close()
	}
}

// RemovePeerDecoder destroys the per-peer VP8 decoder for peerID.
func (c *VP8Codec) RemovePeerDecoder(peerID string) {
	c.decMu.Lock()
	d := c.peerDecs[peerID]
	delete(c.peerDecs, peerID)
	c.decMu.Unlock()
	if d != nil {
		d.close()
	}
}

// EncodeImage converts img to I420 and encodes a VP8 frame using the camera encoder.
func (c *VP8Codec) EncodeImage(img image.Image) ([]byte, error) {
	return c.EncodeImageWithCap(img, 0, 0, 24, false)
}

// EncodeImageWithCap downscales (aspect-preserving, never upscaling) and encodes img to VP8.
func (c *VP8Codec) EncodeImageWithCap(img image.Image, maxW, maxH, fps int, isScreen bool) ([]byte, error) {
	if img == nil {
		return nil, errors.New("media: nil image")
	}
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW < 2 || srcH < 2 {
		return nil, errors.New("media: image too small for VP8")
	}
	dstW, dstH := FitDimensions(srcW, srcH, maxW, maxH)

	enc := &c.camEnc
	if isScreen {
		enc = &c.screenEnc
	}
	enc.mu.Lock()
	defer enc.mu.Unlock()
	if err := enc.ensureLocked(dstW, dstH, fps, isScreen); err != nil {
		return nil, err
	}

	switch src := img.(type) {
	case *image.RGBA:
		off := src.PixOffset(b.Min.X, b.Min.Y)
		C.packed_scale_to_i420(
			(*C.uint8_t)(unsafe.Pointer(&src.Pix[off])),
			C.int(srcW), C.int(srcH), C.int(src.Stride),
			0, 1, 2,
			&enc.encImg,
		)
	case *image.NRGBA:
		off := src.PixOffset(b.Min.X, b.Min.Y)
		C.packed_scale_to_i420(
			(*C.uint8_t)(unsafe.Pointer(&src.Pix[off])),
			C.int(srcW), C.int(srcH), C.int(src.Stride),
			0, 1, 2,
			&enc.encImg,
		)
	case *image.YCbCr:
		if src.SubsampleRatio == image.YCbCrSubsampleRatio420 {
			yOff := src.YOffset(b.Min.X, b.Min.Y)
			cOff := src.COffset(b.Min.X, b.Min.Y)
			C.i420_scale_into(
				(*C.uint8_t)(unsafe.Pointer(&src.Y[yOff])), C.int(src.YStride),
				(*C.uint8_t)(unsafe.Pointer(&src.Cb[cOff])),
				(*C.uint8_t)(unsafe.Pointer(&src.Cr[cOff])), C.int(src.CStride),
				C.int(srcW&^1), C.int(srcH&^1),
				&enc.encImg,
			)
		} else {
			fillGenericImageToVPX(img, dstW, dstH, &enc.encImg)
		}
	default:
		fillGenericImageToVPX(img, dstW, dstH, &enc.encImg)
	}
	return enc.encodeCurrentImgLocked()
}

// EncodeBGRA performs fused C downscale + BGRA->I420 directly into persistent vpx_image_t and encodes VP8.
func (c *VP8Codec) EncodeBGRA(bgra []byte, srcW, srcH, maxW, maxH, fps int) ([]byte, error) {
	if srcW < 2 || srcH < 2 || len(bgra) < srcW*srcH*4 {
		return nil, errors.New("media: invalid BGRA frame")
	}
	dstW, dstH := FitDimensions(srcW, srcH, maxW, maxH)

	enc := &c.screenEnc
	enc.mu.Lock()
	defer enc.mu.Unlock()
	if err := enc.ensureLocked(dstW, dstH, fps, true); err != nil {
		return nil, err
	}
	C.packed_scale_to_i420(
		(*C.uint8_t)(unsafe.Pointer(&bgra[0])),
		C.int(srcW), C.int(srcH), C.int(srcW*4),
		2, 1, 0,
		&enc.encImg,
	)
	return enc.encodeCurrentImgLocked()
}

// DecodeVP8 decodes a VP8 frame using the default peer decoder slot.
func (c *VP8Codec) DecodeVP8(data []byte) (image.Image, error) {
	return c.DecodeVP8ForPeer("__default__", data)
}

// DecodeVP8ForPeer decodes a VP8 frame using an isolated per-peer libvpx decoder
// and returns a ping-pong *image.RGBA ready for zero-copy Fyne OpenGL upload.
func (c *VP8Codec) DecodeVP8ForPeer(peerID string, data []byte) (image.Image, error) {
	if len(data) == 0 {
		return nil, errors.New("media: empty video frame")
	}
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xd8 {
		return jpeg.Decode(bytes.NewReader(data))
	}
	if peerID == "" {
		peerID = "__default__"
	}
	c.decMu.Lock()
	if c.closed {
		c.decMu.Unlock()
		return nil, errors.New("media: VP8 decoder closed")
	}
	pd := c.peerDecs[peerID]
	if pd == nil {
		pd = &vp8PeerDecoder{}
		c.peerDecs[peerID] = pd
	}
	c.decMu.Unlock()

	return pd.decode(data)
}

// ScaleBGRAToRGBA downscales (or copies 1:1) packed BGRA directly into dst (*image.RGBA)
// using integer area-box averaging to preserve 1px text strokes.
func ScaleBGRAToRGBA(bgra []byte, srcW, srcH int, dst *image.RGBA) {
	if dst == nil || srcW <= 0 || srcH <= 0 || len(bgra) < srcW*srcH*4 {
		return
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	if dw <= 0 || dh <= 0 || len(dst.Pix) < dw*dh*4 {
		return
	}
	C.bgra_scale_to_rgba(
		(*C.uint8_t)(unsafe.Pointer(&bgra[0])),
		C.int(srcW), C.int(srcH), C.int(srcW*4),
		(*C.uint8_t)(unsafe.Pointer(&dst.Pix[0])),
		C.int(dw), C.int(dh),
	)
}

// ScaleRGBAToRGBA downscales (or copies 1:1) src into dst using C integer area-box filtering.
func ScaleRGBAToRGBA(src, dst *image.RGBA) {
	if src == nil || dst == nil {
		return
	}
	sb, db := src.Bounds(), dst.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw, dh := db.Dx(), db.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	sOff := src.PixOffset(sb.Min.X, sb.Min.Y)
	dOff := dst.PixOffset(db.Min.X, db.Min.Y)
	C.rgba_area_scale_to_rgba(
		(*C.uint8_t)(unsafe.Pointer(&src.Pix[sOff])), C.int(sw), C.int(sh), C.int(src.Stride),
		(*C.uint8_t)(unsafe.Pointer(&dst.Pix[dOff])), C.int(dw), C.int(dh), C.int(dst.Stride),
	)
}

func fillGenericImageToVPX(img image.Image, dstW, dstH int, dst *C.vpx_image_t) {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	yPlane := unsafe.Slice((*byte)(unsafe.Pointer(dst.planes[C.VPX_PLANE_Y])), int(dst.stride[C.VPX_PLANE_Y])*dstH)
	uPlane := unsafe.Slice((*byte)(unsafe.Pointer(dst.planes[C.VPX_PLANE_U])), int(dst.stride[C.VPX_PLANE_U])*(dstH/2))
	vPlane := unsafe.Slice((*byte)(unsafe.Pointer(dst.planes[C.VPX_PLANE_V])), int(dst.stride[C.VPX_PLANE_V])*(dstH/2))
	ys := int(dst.stride[C.VPX_PLANE_Y])
	us := int(dst.stride[C.VPX_PLANE_U])
	vs := int(dst.stride[C.VPX_PLANE_V])

	for row := 0; row < dstH; row++ {
		sy := b.Min.Y + (row*srcH)/dstH
		for col := 0; col < dstW; col++ {
			sx := b.Min.X + (col*srcW)/dstW
			r, g, bl, _ := img.At(sx, sy).RGBA()
			yy, cb, cr := color.RGBToYCbCr(uint8(r>>8), uint8(g>>8), uint8(bl>>8))
			yPlane[row*ys+col] = yy
			if row%2 == 0 && col%2 == 0 {
				uPlane[(row/2)*us+(col/2)] = cb
				vPlane[(row/2)*vs+(col/2)] = cr
			}
		}
	}
}

func newNativeCodecs() (AudioCodec, VideoCodec) {
	var ac AudioCodec = PureGoCodec{}
	var vc VideoCodec = PureGoCodec{}
	if oc, err := NewOpusCodec(); err == nil {
		ac = oc
	}
	if vp, err := NewVP8Codec(); err == nil {
		vc = vp
	}
	return ac, vc
}
