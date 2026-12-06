//go:build cgo && !nocgo && !android

package media

import (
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

		// Single reused capture buffer: zero heap allocations per frame.
		rawBuf := make([]byte, frameSize)
		var lastSent time.Time
		var prevHash uint64
		var hasHash bool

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

			hash := BGRAFingerprint(rawBuf, w, h)
			if !kfRequested && hasHash && hash == prevHash && now.Sub(lastSent) < screenStaticKeepalive {
				continue
			}

			prevHash = hash
			hasHash = true
			lastSent = now
			if onBGRA != nil {
				onBGRA(rawBuf, w, h)
			}
		}
	}()

	return nil
}
