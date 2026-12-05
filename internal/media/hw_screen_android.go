//go:build cgo && !nocgo && android

package media

func hwStartScreen(_ <-chan struct{}, _ func(image.Image)) error {
	return errNoHardware
}
