//go:build cgo && !nocgo && !android

package media

import (
	"bytes"
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"go2tv.app/screencast/capture"
)

const screenStaticKeepalive = 2 * time.Second

func hwStartScreen(
	stopCh <-chan struct{},
	getCfg func() VideoCaptureConfig,
	forceKF func() bool,
	onBGRA func(bgra []byte, srcW, srcH int),
) error {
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

		// Two reused capture buffers swapped by pointer: zero per-frame allocations,
		// zero copies, and exact SIMD static-frame detection via bytes.Equal.
		rawBuf := make([]byte, frameSize)
		prevBuf := make([]byte, frameSize)
		var lastSent time.Time
		hasPrev := false

		for {
			select {
			case <-stopCh:
				return
			default:
			}

			// Always drain PipeWire/WGC/SCKit continuously to avoid producer stalls.
			if _, err := io.ReadFull(stream, rawBuf); err != nil {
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

			cfg := DefaultVideoCaptureConfig()
			if getCfg != nil {
				cfg = getCfg().Sanitize()
			}
			minInterval := time.Second / time.Duration(max(cfg.ScreenMaxFPS, 1))
			now := time.Now()
			kfRequested := forceKF != nil && forceKF()
			if !kfRequested && !lastSent.IsZero() && now.Sub(lastSent) < minInterval {
				continue
			}

			if !kfRequested && hasPrev && now.Sub(lastSent) < screenStaticKeepalive && bytes.Equal(rawBuf, prevBuf) {
				continue
			}

			lastSent = now
			hasPrev = true
			if onBGRA != nil {
				onBGRA(rawBuf, w, h)
			}
			rawBuf, prevBuf = prevBuf, rawBuf
		}
	}()

	return nil
}
