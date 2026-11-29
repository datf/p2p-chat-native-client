//go:build !cgo || nocgo || android

package media

func newNativeCodecs() (AudioCodec, VideoCodec) {
	c := PureGoCodec{}
	return c, c
}
