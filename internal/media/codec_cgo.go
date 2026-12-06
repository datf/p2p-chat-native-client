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

static int vpx_enc_init(vpx_codec_ctx_t *ctx, int w, int h, int bitrate_kbps) {
	vpx_codec_enc_cfg_t cfg;
	if (vpx_codec_enc_config_default(vpx_codec_vp8_cx(), &cfg, 0) != VPX_CODEC_OK) {
		return -1;
	}
	cfg.g_w = (unsigned int)w;
	cfg.g_h = (unsigned int)h;
	cfg.g_timebase.num = 1;
	cfg.g_timebase.den = 30;
	cfg.rc_target_bitrate = (unsigned int)bitrate_kbps;
	cfg.g_error_resilient = VPX_ERROR_RESILIENT_DEFAULT;
	cfg.g_lag_in_frames = 0;
	cfg.rc_end_usage = VPX_CBR;
	cfg.kf_mode = VPX_KF_AUTO;
	cfg.kf_max_dist = 60;
	if (vpx_codec_enc_init(ctx, vpx_codec_vp8_cx(), &cfg, 0) != VPX_CODEC_OK) {
		return -2;
	}
	vpx_codec_control(ctx, VP8E_SET_CPUUSED, 6);
	return 0;
}

static int vpx_dec_init_vp8(vpx_codec_ctx_t *ctx) {
	if (vpx_codec_dec_init(ctx, vpx_codec_vp8_dx(), NULL, 0) != VPX_CODEC_OK) {
		return -1;
	}
	return 0;
}

static int vpx_encode_i420(
	vpx_codec_ctx_t *ctx,
	int w, int h,
	const unsigned char *y_plane, int y_stride,
	const unsigned char *u_plane, int u_stride,
	const unsigned char *v_plane, int v_stride,
	int64_t pts, int force_kf,
	unsigned char **out_buf, size_t *out_len
) {
	vpx_image_t img;
	if (!vpx_img_alloc(&img, VPX_IMG_FMT_I420, (unsigned int)w, (unsigned int)h, 1)) {
		return -1;
	}
	for (int row = 0; row < h; row++) {
		memcpy(img.planes[VPX_PLANE_Y] + row * img.stride[VPX_PLANE_Y], y_plane + row * y_stride, (size_t)w);
	}
	int ch = (h + 1) / 2;
	int cw = (w + 1) / 2;
	for (int row = 0; row < ch; row++) {
		memcpy(img.planes[VPX_PLANE_U] + row * img.stride[VPX_PLANE_U], u_plane + row * u_stride, (size_t)cw);
		memcpy(img.planes[VPX_PLANE_V] + row * img.stride[VPX_PLANE_V], v_plane + row * v_stride, (size_t)cw);
	}
	vpx_enc_frame_flags_t flags = force_kf ? VPX_EFLAG_FORCE_KF : 0;
	vpx_codec_err_t res = vpx_codec_encode(ctx, &img, (vpx_codec_pts_t)pts, 1, flags, VPX_DL_REALTIME);
	vpx_img_free(&img);
	if (res != VPX_CODEC_OK) {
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

static int vpx_decode_to_i420(
	vpx_codec_ctx_t *ctx,
	const unsigned char *data, size_t data_len,
	int *out_w, int *out_h,
	unsigned char **out_y, int *out_y_stride,
	unsigned char **out_u, int *out_u_stride,
	unsigned char **out_v, int *out_v_stride
) {
	if (vpx_codec_decode(ctx, data, (unsigned int)data_len, NULL, 0) != VPX_CODEC_OK) {
		return -1;
	}
	vpx_codec_iter_t iter = NULL;
	vpx_image_t *img = vpx_codec_get_frame(ctx, &iter);
	if (!img) {
		return -2;
	}
	int w = (int)img->d_w;
	int h = (int)img->d_h;
	int ch = (h + 1) / 2;
	int cw = (w + 1) / 2;
	unsigned char *y = (unsigned char *)malloc((size_t)(w * h));
	unsigned char *u = (unsigned char *)malloc((size_t)(cw * ch));
	unsigned char *v = (unsigned char *)malloc((size_t)(cw * ch));
	if (!y || !u || !v) {
		free(y); free(u); free(v);
		return -3;
	}
	for (int row = 0; row < h; row++) {
		memcpy(y + row * w, img->planes[VPX_PLANE_Y] + row * img->stride[VPX_PLANE_Y], (size_t)w);
	}
	for (int row = 0; row < ch; row++) {
		memcpy(u + row * cw, img->planes[VPX_PLANE_U] + row * img->stride[VPX_PLANE_U], (size_t)cw);
		memcpy(v + row * cw, img->planes[VPX_PLANE_V] + row * img->stride[VPX_PLANE_V], (size_t)cw);
	}
	*out_w = w;
	*out_h = h;
	*out_y = y; *out_y_stride = w;
	*out_u = u; *out_u_stride = cw;
	*out_v = v; *out_v_stride = cw;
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

// OpusCodec encodes and decodes 48kHz mono S16LE PCM using libopus.
type OpusCodec struct {
	mu  sync.Mutex
	enc *C.OpusEncoder
	dec *C.OpusDecoder
}

// NewOpusCodec initializes a libopus VoIP encoder and decoder.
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
	c := &OpusCodec{enc: enc, dec: dec}
	runtime.SetFinalizer(c, (*OpusCodec).Close)
	return c, nil
}

// Close releases libopus resources.
func (c *OpusCodec) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enc != nil {
		C.opus_encoder_destroy(c.enc)
		c.enc = nil
	}
	if c.dec != nil {
		C.opus_decoder_destroy(c.dec)
		c.dec = nil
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

// DecodeOpus decodes an Opus packet into 48kHz mono S16LE PCM.
// Falls back to PureGoCodec if the packet is a synthetic PureGoCodec frame.
func (c *OpusCodec) DecodeOpus(opus []byte) ([]byte, error) {
	if len(opus) <= len(OpusSilenceFrame) {
		return make([]byte, opusFrameBytes), nil
	}
	if bytes.HasPrefix(opus, OpusSilenceFrame) && len(opus) > len(OpusSilenceFrame) {
		return PureGoCodec{}.DecodeOpus(opus)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dec == nil {
		return PureGoCodec{}.DecodeOpus(opus)
	}
	var samples [opusFrameSize * 6]C.opus_int16
	decoded := C.opus_decode(c.dec, (*C.uchar)(unsafe.Pointer(&opus[0])), C.opus_int32(len(opus)), &samples[0], opusFrameSize*6, 0)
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

// VP8Codec encodes and decodes VP8 frames using libvpx.
type VP8Codec struct {
	mu      sync.Mutex
	enc     C.vpx_codec_ctx_t
	dec     C.vpx_codec_ctx_t
	encInit bool
	decInit bool
	encW    int
	encH    int
	pts     int64
	forceKF atomic.Bool
}

// RequestKeyFrame requests that the next EncodeImage call emit a VP8 keyframe.
func (c *VP8Codec) RequestKeyFrame() {
	c.forceKF.Store(true)
}

// NewVP8Codec initializes a libvpx VP8 decoder (encoder initializes lazily on first frame dimensions).
func NewVP8Codec() (*VP8Codec, error) {
	c := &VP8Codec{}
	if rc := C.vpx_dec_init_vp8(&c.dec); rc != 0 {
		return nil, fmt.Errorf("vpx_dec_init failed: %d", int(rc))
	}
	c.decInit = true
	runtime.SetFinalizer(c, (*VP8Codec).Close)
	return c, nil
}

// Close releases libvpx contexts.
func (c *VP8Codec) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.encInit {
		C.vpx_codec_destroy(&c.enc)
		c.encInit = false
	}
	if c.decInit {
		C.vpx_codec_destroy(&c.dec)
		c.decInit = false
	}
}

// EncodeImage converts img to I420 and encodes a VP8 frame.
func (c *VP8Codec) EncodeImage(img image.Image) ([]byte, error) {
	if img == nil {
		return nil, errors.New("media: nil image")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	// VP8 requires even dimensions >= 2.
	w = (w / 2) * 2
	h = (h / 2) * 2
	if w < 2 || h < 2 {
		return nil, errors.New("media: image too small for VP8")
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.encInit || c.encW != w || c.encH != h {
		if c.encInit {
			C.vpx_codec_destroy(&c.enc)
			c.encInit = false
		}
		bitrate := 450
		if w >= 640 {
			bitrate = 800
		}
		if rc := C.vpx_enc_init(&c.enc, C.int(w), C.int(h), C.int(bitrate)); rc != 0 {
			return nil, fmt.Errorf("vpx_enc_init(%dx%d) failed: %d", w, h, int(rc))
		}
		c.encInit = true
		c.encW = w
		c.encH = h
		c.pts = 0
	}

	yPlane, uPlane, vPlane := imageToI420(img, w, h)
	forceKF := C.int(0)
	if c.pts%vp8KeyframeStep == 0 || c.forceKF.Swap(false) {
		forceKF = 1
	}
	var outBuf *C.uchar
	var outLen C.size_t
	rc := C.vpx_encode_i420(
		&c.enc,
		C.int(w), C.int(h),
		(*C.uchar)(unsafe.Pointer(&yPlane[0])), C.int(w),
		(*C.uchar)(unsafe.Pointer(&uPlane[0])), C.int(w/2),
		(*C.uchar)(unsafe.Pointer(&vPlane[0])), C.int(w/2),
		C.int64_t(c.pts), forceKF,
		&outBuf, &outLen,
	)
	c.pts++
	if rc != 0 {
		return nil, fmt.Errorf("vpx_encode_i420 failed: %d", int(rc))
	}
	if outBuf == nil || outLen == 0 {
		return nil, nil
	}
	defer C.free(unsafe.Pointer(outBuf))
	return C.GoBytes(unsafe.Pointer(outBuf), C.int(outLen)), nil
}

// DecodeVP8 decodes a VP8 frame (or falls back to JPEG for PureGoCodec interoperability).
func (c *VP8Codec) DecodeVP8(data []byte) (image.Image, error) {
	if len(data) == 0 {
		return nil, errors.New("media: empty video frame")
	}
	// Interoperability fallback for PureGoCodec JPEG frames.
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xd8 {
		return jpeg.Decode(bytes.NewReader(data))
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.decInit {
		return nil, errors.New("media: VP8 decoder closed")
	}
	var w, h, ys, us, vs C.int
	var yp, up, vp *C.uchar
	rc := C.vpx_decode_to_i420(
		&c.dec,
		(*C.uchar)(unsafe.Pointer(&data[0])), C.size_t(len(data)),
		&w, &h, &yp, &ys, &up, &us, &vp, &vs,
	)
	if rc != 0 {
		return nil, fmt.Errorf("vpx_decode_to_i420 failed: %d", int(rc))
	}
	defer C.free(unsafe.Pointer(yp))
	defer C.free(unsafe.Pointer(up))
	defer C.free(unsafe.Pointer(vp))

	iw, ih := int(w), int(h)
	cw, ch := (iw+1)/2, (ih+1)/2
	ycbcr := &image.YCbCr{
		Y:              C.GoBytes(unsafe.Pointer(yp), C.int(iw*ih)),
		Cb:             C.GoBytes(unsafe.Pointer(up), C.int(cw*ch)),
		Cr:             C.GoBytes(unsafe.Pointer(vp), C.int(cw*ch)),
		YStride:        iw,
		CStride:        cw,
		SubsampleRatio: image.YCbCrSubsampleRatio420,
		Rect:           image.Rect(0, 0, iw, ih),
	}
	return ycbcr, nil
}

func imageToI420(img image.Image, w, h int) (yPlane, uPlane, vPlane []byte) {
	yPlane = make([]byte, w*h)
	cw, ch := w/2, h/2
	uPlane = make([]byte, cw*ch)
	vPlane = make([]byte, cw*ch)
	b := img.Bounds()
	if ycbcr, ok := img.(*image.YCbCr); ok && ycbcr.SubsampleRatio == image.YCbCrSubsampleRatio420 {
		for row := 0; row < h; row++ {
			off := ycbcr.YOffset(b.Min.X, b.Min.Y+row)
			copy(yPlane[row*w:(row+1)*w], ycbcr.Y[off:off+w])
		}
		for row := 0; row < ch; row++ {
			off := ycbcr.COffset(b.Min.X, b.Min.Y+row*2)
			copy(uPlane[row*cw:(row+1)*cw], ycbcr.Cb[off:off+cw])
			copy(vPlane[row*cw:(row+1)*cw], ycbcr.Cr[off:off+cw])
		}
		return yPlane, uPlane, vPlane
	}
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			r, g, bl, _ := img.At(b.Min.X+col, b.Min.Y+row).RGBA()
			yy, cb, cr := color.RGBToYCbCr(uint8(r>>8), uint8(g>>8), uint8(bl>>8))
			yPlane[row*w+col] = yy
			if row%2 == 0 && col%2 == 0 {
				idx := (row/2)*cw + (col / 2)
				uPlane[idx] = cb
				vPlane[idx] = cr
			}
		}
	}
	return yPlane, uPlane, vPlane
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
