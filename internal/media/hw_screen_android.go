//go:build cgo && !nocgo && android

package media

import (
	"errors"
)

var errNotImplemented = errors.New("media: hardware capture not implemented in Android")

func hwStartScreen(_ <-chan struct{}, _ func(image.Image)) error {
	return errNotImplemented
}
