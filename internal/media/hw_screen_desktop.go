//go:build cgo && !nocgo && !android

package media

import (
	"errors"
	"image"
	"io"
	"log"
	"sync"

	"go2tv.app/screencast/capture"
)

func hwStartScreen(stopCh <-chan struct{}, onImg func(image.Image)) error {
	stream, err := capture.Open(&capture.Options{
		StreamIndex:  0,
		IncludeAudio: false,
	})
	if err != nil {
		if errors.Is(err, capture.ErrCancelled) {
			return ErrScreenShareCancelled
		}
		return err
	}

	w, h := int(stream.Width), int(stream.Height)
	if w <= 0 || h <= 0 {
		_ = stream.Close()
		return capture.ErrNoVideoFormat
	}

	frameSize := w * h * 4
	rect := image.Rect(0, 0, w, h)

	var closeOnce sync.Once
	closeStream := func() {
		closeOnce.Do(func() {
			_ = stream.Close()
		})
	}

	go func() {
		<-stopCh
		closeStream()
	}()

	go func() {
		defer closeStream()

		for {
			select {
			case <-stopCh:
				return
			default:
			}

			buf := make([]byte, frameSize)
			if _, err := io.ReadFull(stream, buf); err != nil {
				select {
				case <-stopCh:
					return
				default:
					if !errors.Is(err, io.EOF) {
						log.Printf("[media] screen read error: %v", err)
					}
					return
				}
			}

			// screencast yields BGRA; image.RGBA expects RGBA.
			for i := 0; i < frameSize; i += 4 {
				buf[i], buf[i+2] = buf[i+2], buf[i]
			}

			if onImg != nil {
				onImg(&image.RGBA{
					Pix:    buf,
					Stride: w * 4,
					Rect:   rect,
				})
			}
		}
	}()

	return nil
}
