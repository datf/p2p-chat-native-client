#ifndef COTILLA_CODEC_YUV_H
#define COTILLA_CODEC_YUV_H

#include <stdint.h>
#include <stddef.h>
#include <string.h>
#include <vpx/vpx_image.h>

static inline uint8_t cotilla_clamp_u8(int v) {
	return (uint8_t)(v < 0 ? 0 : (v > 255 ? 255 : v));
}

// packed_scale_to_i420 downscales (or 1:1 converts) packed 32-bit BGRA/RGBA
// directly into a persistent I420 vpx_image_t using 16.16 fixed-point coordinates
// and BT.601 integer math.
static void packed_scale_to_i420(
	const uint8_t *src, int src_w, int src_h, int src_stride,
	int r_off, int g_off, int b_off,
	vpx_image_t *dst
) {
	const int dst_w = (int)dst->d_w;
	const int dst_h = (int)dst->d_h;
	const uint32_t step_x = ((uint32_t)src_w << 16) / (uint32_t)dst_w;
	const uint32_t step_y = ((uint32_t)src_h << 16) / (uint32_t)dst_h;
	uint8_t *y_plane = dst->planes[VPX_PLANE_Y];
	uint8_t *u_plane = dst->planes[VPX_PLANE_U];
	uint8_t *v_plane = dst->planes[VPX_PLANE_V];
	const int y_stride = dst->stride[VPX_PLANE_Y];
	const int u_stride = dst->stride[VPX_PLANE_U];
	const int v_stride = dst->stride[VPX_PLANE_V];

	for (int dy = 0; dy < dst_h; dy += 2) {
		int sy0 = (int)(((uint32_t)dy * step_y) >> 16);
		int sy1 = (int)(((uint32_t)(dy + 1) * step_y) >> 16);
		if (sy0 >= src_h) sy0 = src_h - 1;
		if (sy1 >= src_h) sy1 = src_h - 1;
		const uint8_t *row0 = src + (size_t)sy0 * (size_t)src_stride;
		const uint8_t *row1 = src + (size_t)sy1 * (size_t)src_stride;
		uint8_t *y0 = y_plane + (size_t)dy * (size_t)y_stride;
		uint8_t *y1 = y_plane + (size_t)(dy + 1) * (size_t)y_stride;
		uint8_t *u_row = u_plane + (size_t)(dy >> 1) * (size_t)u_stride;
		uint8_t *v_row = v_plane + (size_t)(dy >> 1) * (size_t)v_stride;

		uint32_t fx = 0;
		for (int dx = 0; dx < dst_w; dx += 2) {
			int sx0 = (int)(fx >> 16);
			if (sx0 >= src_w) sx0 = src_w - 1;
			fx += step_x;
			int sx1 = (int)(fx >> 16);
			if (sx1 >= src_w) sx1 = src_w - 1;
			fx += step_x;

			const uint8_t *p00 = row0 + (size_t)sx0 * 4;
			const uint8_t *p01 = row0 + (size_t)sx1 * 4;
			const uint8_t *p10 = row1 + (size_t)sx0 * 4;
			const uint8_t *p11 = row1 + (size_t)sx1 * 4;

			int r00 = p00[r_off], g00 = p00[g_off], b00 = p00[b_off];
			int r01 = p01[r_off], g01 = p01[g_off], b01 = p01[b_off];
			int r10 = p10[r_off], g10 = p10[g_off], b10 = p10[b_off];
			int r11 = p11[r_off], g11 = p11[g_off], b11 = p11[b_off];

			y0[dx]     = (uint8_t)(((66*r00 + 129*g00 + 25*b00 + 128) >> 8) + 16);
			y0[dx + 1] = (uint8_t)(((66*r01 + 129*g01 + 25*b01 + 128) >> 8) + 16);
			y1[dx]     = (uint8_t)(((66*r10 + 129*g10 + 25*b10 + 128) >> 8) + 16);
			y1[dx + 1] = (uint8_t)(((66*r11 + 129*g11 + 25*b11 + 128) >> 8) + 16);

			int r = (r00 + r01 + r10 + r11) >> 2;
			int g = (g00 + g01 + g10 + g11) >> 2;
			int b = (b00 + b01 + b10 + b11) >> 2;
			u_row[dx >> 1] = (uint8_t)(((-38*r - 74*g + 112*b + 128) >> 8) + 128);
			v_row[dx >> 1] = (uint8_t)(((112*r - 94*g - 18*b + 128) >> 8) + 128);
		}
	}
}

// i420_scale_into copies (when 1:1) or nearest-downscales planar I420 directly into dst.
static void i420_scale_into(
	const uint8_t *sy, int sy_stride,
	const uint8_t *su, const uint8_t *sv, int sc_stride,
	int src_w, int src_h,
	vpx_image_t *dst
) {
	const int dst_w = (int)dst->d_w;
	const int dst_h = (int)dst->d_h;
	uint8_t *dy_plane = dst->planes[VPX_PLANE_Y];
	uint8_t *du_plane = dst->planes[VPX_PLANE_U];
	uint8_t *dv_plane = dst->planes[VPX_PLANE_V];
	const int dy_stride = dst->stride[VPX_PLANE_Y];
	const int du_stride = dst->stride[VPX_PLANE_U];
	const int dv_stride = dst->stride[VPX_PLANE_V];

	if (src_w == dst_w && src_h == dst_h) {
		for (int row = 0; row < dst_h; row++) {
			memcpy(dy_plane + (size_t)row * (size_t)dy_stride, sy + (size_t)row * (size_t)sy_stride, (size_t)dst_w);
		}
		int ch = dst_h >> 1;
		int cw = dst_w >> 1;
		for (int row = 0; row < ch; row++) {
			memcpy(du_plane + (size_t)row * (size_t)du_stride, su + (size_t)row * (size_t)sc_stride, (size_t)cw);
			memcpy(dv_plane + (size_t)row * (size_t)dv_stride, sv + (size_t)row * (size_t)sc_stride, (size_t)cw);
		}
		return;
	}

	const uint32_t step_x = ((uint32_t)src_w << 16) / (uint32_t)dst_w;
	const uint32_t step_y = ((uint32_t)src_h << 16) / (uint32_t)dst_h;
	for (int dy = 0; dy < dst_h; dy++) {
		int src_y = (int)(((uint32_t)dy * step_y) >> 16);
		if (src_y >= src_h) src_y = src_h - 1;
		const uint8_t *srow = sy + (size_t)src_y * (size_t)sy_stride;
		uint8_t *drow = dy_plane + (size_t)dy * (size_t)dy_stride;
		uint32_t fx = 0;
		for (int dx = 0; dx < dst_w; dx++) {
			int sx = (int)(fx >> 16);
			if (sx >= src_w) sx = src_w - 1;
			drow[dx] = srow[sx];
			fx += step_x;
		}
	}

	const int dst_cw = dst_w >> 1;
	const int dst_ch = dst_h >> 1;
	const int src_cw = src_w >> 1;
	const int src_ch = src_h >> 1;
	const uint32_t cstep_x = ((uint32_t)src_cw << 16) / (uint32_t)dst_cw;
	const uint32_t cstep_y = ((uint32_t)src_ch << 16) / (uint32_t)dst_ch;
	for (int dy = 0; dy < dst_ch; dy++) {
		int src_y = (int)(((uint32_t)dy * cstep_y) >> 16);
		if (src_y >= src_ch) src_y = src_ch - 1;
		const uint8_t *su_row = su + (size_t)src_y * (size_t)sc_stride;
		const uint8_t *sv_row = sv + (size_t)src_y * (size_t)sc_stride;
		uint8_t *du_row = du_plane + (size_t)dy * (size_t)du_stride;
		uint8_t *dv_row = dv_plane + (size_t)dy * (size_t)dv_stride;
		uint32_t fx = 0;
		for (int dx = 0; dx < dst_cw; dx++) {
			int sx = (int)(fx >> 16);
			if (sx >= src_cw) sx = src_cw - 1;
			du_row[dx] = su_row[sx];
			dv_row[dx] = sv_row[sx];
			fx += cstep_x;
		}
	}
}

// i420_to_rgba_into converts a decoded libvpx I420 image directly into a packed RGBA buffer.
static void i420_to_rgba_into(const vpx_image_t *img, uint8_t *dst) {
	const int w = (int)img->d_w;
	const int h = (int)img->d_h;
	const uint8_t *yp = img->planes[VPX_PLANE_Y];
	const uint8_t *up = img->planes[VPX_PLANE_U];
	const uint8_t *vp = img->planes[VPX_PLANE_V];
	const int ys = img->stride[VPX_PLANE_Y];
	const int us = img->stride[VPX_PLANE_U];
	const int vs = img->stride[VPX_PLANE_V];

	for (int y = 0; y < h; y++) {
		const uint8_t *y_row = yp + (size_t)y * (size_t)ys;
		const uint8_t *u_row = up + (size_t)(y >> 1) * (size_t)us;
		const uint8_t *v_row = vp + (size_t)(y >> 1) * (size_t)vs;
		uint8_t *out = dst + (size_t)y * (size_t)w * 4;
		for (int x = 0; x < w; x++) {
			int c = (int)y_row[x] - 16;
			int d = (int)u_row[x >> 1] - 128;
			int e = (int)v_row[x >> 1] - 128;
			int y298 = 298 * c;
			out[0] = cotilla_clamp_u8((y298 + 409 * e + 128) >> 8);
			out[1] = cotilla_clamp_u8((y298 - 100 * d - 208 * e + 128) >> 8);
			out[2] = cotilla_clamp_u8((y298 + 516 * d + 128) >> 8);
			out[3] = 255;
			out += 4;
		}
	}
}

// bgra_scale_to_rgba downscales BGRA into a compact RGBA preview image.
static void bgra_scale_to_rgba(
	const uint8_t *src, int src_w, int src_h, int src_stride,
	uint8_t *dst, int dst_w, int dst_h
) {
	const uint32_t step_x = ((uint32_t)src_w << 16) / (uint32_t)dst_w;
	const uint32_t step_y = ((uint32_t)src_h << 16) / (uint32_t)dst_h;
	for (int dy = 0; dy < dst_h; dy++) {
		int sy = (int)(((uint32_t)dy * step_y) >> 16);
		if (sy >= src_h) sy = src_h - 1;
		const uint8_t *srow = src + (size_t)sy * (size_t)src_stride;
		uint8_t *drow = dst + (size_t)dy * (size_t)dst_w * 4;
		uint32_t fx = 0;
		for (int dx = 0; dx < dst_w; dx++) {
			int sx = (int)(fx >> 16);
			if (sx >= src_w) sx = src_w - 1;
			const uint8_t *p = srow + (size_t)sx * 4;
			drow[0] = p[2];
			drow[1] = p[1];
			drow[2] = p[0];
			drow[3] = 255;
			drow += 4;
			fx += step_x;
		}
	}
}

// bgra_fingerprint computes a fast strided 64-bit FNV-1a hash over BGRA pixels
// (sampling every 8th pixel on every 2nd row) to detect static screen frames cheaply.
static uint64_t bgra_fingerprint(const uint8_t *src, int w, int h, int stride) {
	uint64_t hash = 14695981039346656037ULL;
	for (int y = 0; y < h; y += 2) {
		const uint8_t *row = src + (size_t)y * (size_t)stride;
		for (int x = 0; x < w; x += 8) {
			const uint8_t *p = row + (size_t)x * 4;
			uint32_t px = (uint32_t)p[0] | ((uint32_t)p[1] << 8) | ((uint32_t)p[2] << 16);
			hash ^= (uint64_t)px;
			hash *= 1099511628211ULL;
		}
	}
	return hash;
}

#endif // COTILLA_CODEC_YUV_H
