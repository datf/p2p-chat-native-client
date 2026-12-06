#ifndef COTILLA_CODEC_YUV_H
#define COTILLA_CODEC_YUV_H

#include <stdint.h>
#include <stddef.h>
#include <string.h>
#include <vpx/vpx_image.h>

static inline uint8_t cotilla_clamp_u8(int v) {
	return (uint8_t)(v < 0 ? 0 : (v > 255 ? 255 : v));
}

// Area-average RGB over source box [sx0, sx1) x [sy0, sy1) for packed 4-byte pixels.
static inline void cotilla_box_avg_rgb(
	const uint8_t *src, int src_stride,
	int sx0, int sx1, int sy0, int sy1,
	int r_off, int g_off, int b_off,
	int *out_r, int *out_g, int *out_b
) {
	uint32_t sum_r = 0, sum_g = 0, sum_b = 0;
	const uint32_t count = (uint32_t)((sx1 - sx0) * (sy1 - sy0));
	for (int sy = sy0; sy < sy1; sy++) {
		const uint8_t *row = src + (size_t)sy * (size_t)src_stride + (size_t)sx0 * 4;
		for (int sx = sx0; sx < sx1; sx++) {
			sum_r += row[r_off];
			sum_g += row[g_off];
			sum_b += row[b_off];
			row += 4;
		}
	}
	const uint32_t half = count >> 1;
	*out_r = (int)((sum_r + half) / count);
	*out_g = (int)((sum_g + half) / count);
	*out_b = (int)((sum_b + half) / count);
}

// Area-average a single 8-bit plane over [sx0, sx1) x [sy0, sy1).
static inline uint8_t cotilla_box_avg_plane(
	const uint8_t *src, int src_stride,
	int sx0, int sx1, int sy0, int sy1
) {
	uint32_t sum = 0;
	const uint32_t count = (uint32_t)((sx1 - sx0) * (sy1 - sy0));
	for (int sy = sy0; sy < sy1; sy++) {
		const uint8_t *row = src + (size_t)sy * (size_t)src_stride + (size_t)sx0;
		for (int sx = sx0; sx < sx1; sx++) {
			sum += *row++;
		}
	}
	return (uint8_t)((sum + (count >> 1)) / count);
}

// Compute exact non-empty integer source interval [s0, s1) partitioning [0, src_n) across [0, dst_n).
// Guarantees every source pixel contributes to at least one destination pixel (zero dropped 1px lines).
static inline void cotilla_box_bounds(int d, int dst_n, int src_n, int *s0, int *s1) {
	int a = (int)(((int64_t)d * (int64_t)src_n) / (int64_t)dst_n);
	int b = (int)(((int64_t)(d + 1) * (int64_t)src_n) / (int64_t)dst_n);
	if (b <= a) b = a + 1;
	if (a >= src_n) a = src_n - 1;
	if (b > src_n) b = src_n;
	*s0 = a;
	*s1 = b;
}

// packed_scale_to_i420 converts (1:1 fast path) or area-box downscales packed 32-bit
// BGRA/RGBA directly into a persistent I420 vpx_image_t using BT.601 integer math.
static void packed_scale_to_i420(
	const uint8_t *src, int src_w, int src_h, int src_stride,
	int r_off, int g_off, int b_off,
	vpx_image_t *dst
) {
	const int dst_w = (int)dst->d_w;
	const int dst_h = (int)dst->d_h;
	uint8_t *y_plane = dst->planes[VPX_PLANE_Y];
	uint8_t *u_plane = dst->planes[VPX_PLANE_U];
	uint8_t *v_plane = dst->planes[VPX_PLANE_V];
	const int y_stride = dst->stride[VPX_PLANE_Y];
	const int u_stride = dst->stride[VPX_PLANE_U];
	const int v_stride = dst->stride[VPX_PLANE_V];

	// 1:1 Native fast path (zero scaling math).
	if (src_w == dst_w && src_h == dst_h) {
		for (int dy = 0; dy < dst_h; dy += 2) {
			const uint8_t *row0 = src + (size_t)dy * (size_t)src_stride;
			const uint8_t *row1 = src + (size_t)(dy + 1) * (size_t)src_stride;
			uint8_t *y0 = y_plane + (size_t)dy * (size_t)y_stride;
			uint8_t *y1 = y_plane + (size_t)(dy + 1) * (size_t)y_stride;
			uint8_t *u_row = u_plane + (size_t)(dy >> 1) * (size_t)u_stride;
			uint8_t *v_row = v_plane + (size_t)(dy >> 1) * (size_t)v_stride;
			for (int dx = 0; dx < dst_w; dx += 2) {
				const uint8_t *p00 = row0 + (size_t)dx * 4;
				const uint8_t *p01 = p00 + 4;
				const uint8_t *p10 = row1 + (size_t)dx * 4;
				const uint8_t *p11 = p10 + 4;

				int r00 = p00[r_off], g00 = p00[g_off], b00 = p00[b_off];
				int r01 = p01[r_off], g01 = p01[g_off], b01 = p01[b_off];
				int r10 = p10[r_off], g10 = p10[g_off], b10 = p10[b_off];
				int r11 = p11[r_off], g11 = p11[g_off], b11 = p11[b_off];

				y0[dx]     = (uint8_t)(((66*r00 + 129*g00 + 25*b00 + 128) >> 8) + 16);
				y0[dx + 1] = (uint8_t)(((66*r01 + 129*g01 + 25*b01 + 128) >> 8) + 16);
				y1[dx]     = (uint8_t)(((66*r10 + 129*g10 + 25*b10 + 128) >> 8) + 16);
				y1[dx + 1] = (uint8_t)(((66*r11 + 129*g11 + 25*b11 + 128) >> 8) + 16);

				int r = (r00 + r01 + r10 + r11 + 2) >> 2;
				int g = (g00 + g01 + g10 + g11 + 2) >> 2;
				int b = (b00 + b01 + b10 + b11 + 2) >> 2;
				u_row[dx >> 1] = (uint8_t)(((-38*r - 74*g + 112*b + 128) >> 8) + 128);
				v_row[dx >> 1] = (uint8_t)(((112*r - 94*g - 18*b + 128) >> 8) + 128);
			}
		}
		return;
	}

	// Area-box downscale path: preserves 100% of thin 1px text strokes.
	for (int dy = 0; dy < dst_h; dy += 2) {
		int sy0a, sy0b, sy1a, sy1b;
		cotilla_box_bounds(dy, dst_h, src_h, &sy0a, &sy0b);
		cotilla_box_bounds(dy + 1, dst_h, src_h, &sy1a, &sy1b);
		uint8_t *y0 = y_plane + (size_t)dy * (size_t)y_stride;
		uint8_t *y1 = y_plane + (size_t)(dy + 1) * (size_t)y_stride;
		uint8_t *u_row = u_plane + (size_t)(dy >> 1) * (size_t)u_stride;
		uint8_t *v_row = v_plane + (size_t)(dy >> 1) * (size_t)v_stride;

		for (int dx = 0; dx < dst_w; dx += 2) {
			int sx0a, sx0b, sx1a, sx1b;
			cotilla_box_bounds(dx, dst_w, src_w, &sx0a, &sx0b);
			cotilla_box_bounds(dx + 1, dst_w, src_w, &sx1a, &sx1b);

			int r00, g00, b00, r01, g01, b01, r10, g10, b10, r11, g11, b11;
			cotilla_box_avg_rgb(src, src_stride, sx0a, sx0b, sy0a, sy0b, r_off, g_off, b_off, &r00, &g00, &b00);
			cotilla_box_avg_rgb(src, src_stride, sx1a, sx1b, sy0a, sy0b, r_off, g_off, b_off, &r01, &g01, &b01);
			cotilla_box_avg_rgb(src, src_stride, sx0a, sx0b, sy1a, sy1b, r_off, g_off, b_off, &r10, &g10, &b10);
			cotilla_box_avg_rgb(src, src_stride, sx1a, sx1b, sy1a, sy1b, r_off, g_off, b_off, &r11, &g11, &b11);

			y0[dx]     = (uint8_t)(((66*r00 + 129*g00 + 25*b00 + 128) >> 8) + 16);
			y0[dx + 1] = (uint8_t)(((66*r01 + 129*g01 + 25*b01 + 128) >> 8) + 16);
			y1[dx]     = (uint8_t)(((66*r10 + 129*g10 + 25*b10 + 128) >> 8) + 16);
			y1[dx + 1] = (uint8_t)(((66*r11 + 129*g11 + 25*b11 + 128) >> 8) + 16);

			int r = (r00 + r01 + r10 + r11 + 2) >> 2;
			int g = (g00 + g01 + g10 + g11 + 2) >> 2;
			int b = (b00 + b01 + b10 + b11 + 2) >> 2;
			u_row[dx >> 1] = (uint8_t)(((-38*r - 74*g + 112*b + 128) >> 8) + 128);
			v_row[dx >> 1] = (uint8_t)(((112*r - 94*g - 18*b + 128) >> 8) + 128);
		}
	}
}

// i420_scale_into copies (when 1:1) or area-box downscales planar I420 directly into dst.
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

	for (int dy = 0; dy < dst_h; dy++) {
		int sy0, sy1;
		cotilla_box_bounds(dy, dst_h, src_h, &sy0, &sy1);
		uint8_t *drow = dy_plane + (size_t)dy * (size_t)dy_stride;
		for (int dx = 0; dx < dst_w; dx++) {
			int sx0, sx1;
			cotilla_box_bounds(dx, dst_w, src_w, &sx0, &sx1);
			drow[dx] = cotilla_box_avg_plane(sy, sy_stride, sx0, sx1, sy0, sy1);
		}
	}

	const int dst_cw = dst_w >> 1;
	const int dst_ch = dst_h >> 1;
	const int src_cw = src_w >> 1;
	const int src_ch = src_h >> 1;
	for (int dy = 0; dy < dst_ch; dy++) {
		int sy0, sy1;
		cotilla_box_bounds(dy, dst_ch, src_ch, &sy0, &sy1);
		uint8_t *du_row = du_plane + (size_t)dy * (size_t)du_stride;
		uint8_t *dv_row = dv_plane + (size_t)dy * (size_t)dv_stride;
		for (int dx = 0; dx < dst_cw; dx++) {
			int sx0, sx1;
			cotilla_box_bounds(dx, dst_cw, src_cw, &sx0, &sx1);
			du_row[dx] = cotilla_box_avg_plane(su, sc_stride, sx0, sx1, sy0, sy1);
			dv_row[dx] = cotilla_box_avg_plane(sv, sc_stride, sx0, sx1, sy0, sy1);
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

// packed_area_scale_to_rgba converts (1:1 fast path) or area-box downscales BGRA/RGBA into RGBA.
static void packed_area_scale_to_rgba(
	const uint8_t *src, int src_w, int src_h, int src_stride,
	int r_off, int g_off, int b_off,
	uint8_t *dst, int dst_w, int dst_h, int dst_stride
) {
	if (src_w == dst_w && src_h == dst_h) {
		if (r_off == 0 && g_off == 1 && b_off == 2) {
			for (int y = 0; y < dst_h; y++) {
				memcpy(dst + (size_t)y * (size_t)dst_stride, src + (size_t)y * (size_t)src_stride, (size_t)dst_w * 4);
			}
			return;
		}
		for (int y = 0; y < dst_h; y++) {
			const uint8_t *srow = src + (size_t)y * (size_t)src_stride;
			uint8_t *drow = dst + (size_t)y * (size_t)dst_stride;
			for (int x = 0; x < dst_w; x++) {
				drow[0] = srow[r_off];
				drow[1] = srow[g_off];
				drow[2] = srow[b_off];
				drow[3] = 255;
				srow += 4;
				drow += 4;
			}
		}
		return;
	}

	for (int dy = 0; dy < dst_h; dy++) {
		int sy0, sy1;
		cotilla_box_bounds(dy, dst_h, src_h, &sy0, &sy1);
		uint8_t *drow = dst + (size_t)dy * (size_t)dst_stride;
		for (int dx = 0; dx < dst_w; dx++) {
			int sx0, sx1, r, g, b;
			cotilla_box_bounds(dx, dst_w, src_w, &sx0, &sx1);
			cotilla_box_avg_rgb(src, src_stride, sx0, sx1, sy0, sy1, r_off, g_off, b_off, &r, &g, &b);
			drow[0] = (uint8_t)r;
			drow[1] = (uint8_t)g;
			drow[2] = (uint8_t)b;
			drow[3] = 255;
			drow += 4;
		}
	}
}

static void bgra_scale_to_rgba(
	const uint8_t *src, int src_w, int src_h, int src_stride,
	uint8_t *dst, int dst_w, int dst_h
) {
	packed_area_scale_to_rgba(src, src_w, src_h, src_stride, 2, 1, 0, dst, dst_w, dst_h, dst_w * 4);
}

static void rgba_area_scale_to_rgba(
	const uint8_t *src, int src_w, int src_h, int src_stride,
	uint8_t *dst, int dst_w, int dst_h, int dst_stride
) {
	packed_area_scale_to_rgba(src, src_w, src_h, src_stride, 0, 1, 2, dst, dst_w, dst_h, dst_stride);
}

#endif // COTILLA_CODEC_YUV_H
