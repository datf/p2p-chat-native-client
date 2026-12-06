//go:build !cgo || nocgo || android

package media

import "image"

func newNativeCodecs() (AudioCodec, VideoCodec) {
	c := PureGoCodec{}
	return c, c
}

// ScaleBGRAToRGBA downscales packed BGRA into dst (*image.RGBA) in pure Go.
func ScaleBGRAToRGBA(bgra []byte, srcW, srcH int, dst *image.RGBA) {
	if dst == nil || srcW <= 0 || srcH <= 0 || len(bgra) < srcW*srcH*4 {
		return
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	if dw <= 0 || dh <= 0 || len(dst.Pix) < dw*dh*4 {
		return
	}
	for dy := 0; dy < dh; dy++ {
		sy := (dy * srcH) / dh
		srow := sy * srcW * 4
		drow := dy * dst.Stride
		for dx := 0; dx < dw; dx++ {
			sx := (dx * srcW) / dw
			si := srow + sx*4
			di := drow + dx*4
			dst.Pix[di+0] = bgra[si+2]
			dst.Pix[di+1] = bgra[si+1]
			dst.Pix[di+2] = bgra[si+0]
			dst.Pix[di+3] = 255
		}
	}
}
