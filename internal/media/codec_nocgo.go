//go:build !cgo || nocgo || android

package media

import "image"

func newNativeCodecs() (AudioCodec, VideoCodec) {
	c := PureGoCodec{}
	return c, c
}

func boxBounds(d, dstN, srcN int) (int, int) {
	a := (d * srcN) / dstN
	b := ((d + 1) * srcN) / dstN
	if b <= a {
		b = a + 1
	}
	if a >= srcN {
		a = srcN - 1
	}
	if b > srcN {
		b = srcN
	}
	return a, b
}

func packedAreaScaleToRGBA(src []byte, srcW, srcH, srcStride, rOff, gOff, bOff int, dst *image.RGBA) {
	db := dst.Bounds()
	dw, dh := db.Dx(), db.Dy()
	if dw <= 0 || dh <= 0 {
		return
	}
	dOff := dst.PixOffset(db.Min.X, db.Min.Y)
	for dy := 0; dy < dh; dy++ {
		sy0, sy1 := boxBounds(dy, dh, srcH)
		drow := dOff + dy*dst.Stride
		for dx := 0; dx < dw; dx++ {
			sx0, sx1 := boxBounds(dx, dw, srcW)
			var sr, sg, sb uint32
			count := uint32((sx1 - sx0) * (sy1 - sy0))
			for sy := sy0; sy < sy1; sy++ {
				srow := sy*srcStride + sx0*4
				for sx := sx0; sx < sx1; sx++ {
					sr += uint32(src[srow+rOff])
					sg += uint32(src[srow+gOff])
					sb += uint32(src[srow+bOff])
					srow += 4
				}
			}
			half := count >> 1
			di := drow + dx*4
			dst.Pix[di+0] = byte((sr + half) / count)
			dst.Pix[di+1] = byte((sg + half) / count)
			dst.Pix[di+2] = byte((sb + half) / count)
			dst.Pix[di+3] = 255
		}
	}
}

// ScaleBGRAToRGBA downscales packed BGRA into dst (*image.RGBA) using area-box averaging.
func ScaleBGRAToRGBA(bgra []byte, srcW, srcH int, dst *image.RGBA) {
	if dst == nil || srcW <= 0 || srcH <= 0 || len(bgra) < srcW*srcH*4 {
		return
	}
	packedAreaScaleToRGBA(bgra, srcW, srcH, srcW*4, 2, 1, 0, dst)
}

// ScaleRGBAToRGBA downscales src into dst (*image.RGBA) using area-box averaging.
func ScaleRGBAToRGBA(src, dst *image.RGBA) {
	if src == nil || dst == nil {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	sOff := src.PixOffset(sb.Min.X, sb.Min.Y)
	packedAreaScaleToRGBA(src.Pix[sOff:], sw, sh, src.Stride, 0, 1, 2, dst)
}
