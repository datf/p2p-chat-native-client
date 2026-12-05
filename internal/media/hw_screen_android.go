//go:build cgo && !nocgo && android

package media

func hwStartCamera(_ string, _ <-chan struct{}, _ func(image.Image)) error {
	return errNoHardware
}
