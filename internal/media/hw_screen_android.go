//go:build cgo && !nocgo && android

package media

import (
	"errors"
)

var errNotImplemented = errors.New("media: hardware capture not implemented in Android")

func hwStartScreen(_ <-chan struct{}, _ func() VideoCaptureConfig, _ func() bool, _ func(bgra []byte, srcW, srcH int)) error {
	return errNotImplemented
}
