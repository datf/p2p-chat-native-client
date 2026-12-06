package media

// VideoCaptureConfig configures webcam and screen-share capture resolution and FPS caps.
type VideoCaptureConfig struct {
	CamWidth        int // e.g. 640, 1280, 1920
	CamHeight       int // e.g. 360, 480, 720, 1080
	CamFPS          int // e.g. 10, 15, 24, 30
	ScreenMaxWidth  int // 0 == Native (uncapped)
	ScreenMaxHeight int // 0 == Native (uncapped)
	ScreenMaxFPS    int // e.g. 5, 10, 15, 24, 30
}

// DefaultVideoCaptureConfig returns balanced native defaults (480p@24fps cam, 720p@15fps screen).
func DefaultVideoCaptureConfig() VideoCaptureConfig {
	return VideoCaptureConfig{
		CamWidth:        640,
		CamHeight:       480,
		CamFPS:          24,
		ScreenMaxWidth:  1280,
		ScreenMaxHeight: 720,
		ScreenMaxFPS:    15,
	}
}

// Sanitize clamps FPS and ensures valid even dimensions (0 remains uncapped for screen max).
func (c VideoCaptureConfig) Sanitize() VideoCaptureConfig {
	def := DefaultVideoCaptureConfig()
	if c.CamWidth <= 0 || c.CamHeight <= 0 {
		c.CamWidth = def.CamWidth
		c.CamHeight = def.CamHeight
	}
	c.CamWidth = max(2, c.CamWidth&^1)
	c.CamHeight = max(2, c.CamHeight&^1)
	if c.CamFPS <= 0 {
		c.CamFPS = def.CamFPS
	}
	c.CamFPS = min(max(c.CamFPS, 1), 60)

	if c.ScreenMaxWidth <= 0 || c.ScreenMaxHeight <= 0 {
		c.ScreenMaxWidth = 0
		c.ScreenMaxHeight = 0
	} else {
		c.ScreenMaxWidth = max(2, c.ScreenMaxWidth&^1)
		c.ScreenMaxHeight = max(2, c.ScreenMaxHeight&^1)
	}
	if c.ScreenMaxFPS <= 0 {
		c.ScreenMaxFPS = def.ScreenMaxFPS
	}
	c.ScreenMaxFPS = min(max(c.ScreenMaxFPS, 1), 60)
	return c
}

// FitDimensions computes even aspect-preserving target dimensions <= (maxW, maxH).
// Never upscales and never stretches. Returns (srcW, srcH) even-clamped if max <= 0.
func FitDimensions(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW < 2 || srcH < 2 {
		return 2, 2
	}
	dstW, dstH := srcW, srcH
	if maxW > 0 && maxH > 0 && (srcW > maxW || srcH > maxH) {
		scaleW := float64(maxW) / float64(srcW)
		scaleH := float64(maxH) / float64(srcH)
		scale := min(scaleW, scaleH)
		dstW = int(float64(srcW) * scale)
		dstH = int(float64(srcH) * scale)
	}
	dstW = max(2, dstW&^1)
	dstH = max(2, dstH&^1)
	return dstW, dstH
}

// VideoResolutionPreset maps preset IDs to dimensions (0x0 means native/uncapped).
type VideoResolutionPreset struct {
	ID     string
	Label  string
	Width  int
	Height int
}

// WebcamResolutionPresets lists supported webcam capture presets.
var WebcamResolutionPresets = []VideoResolutionPreset{
	{ID: "360p", Label: "360p (640×360)", Width: 640, Height: 360},
	{ID: "480p", Label: "480p (640×480)", Width: 640, Height: 480},
	{ID: "720p", Label: "720p (1280×720)", Width: 1280, Height: 720},
	{ID: "1080p", Label: "1080p (1920×1080)", Width: 1920, Height: 1080},
}

// ScreenResolutionPresets lists supported maximum screen-share resolution presets.
var ScreenResolutionPresets = []VideoResolutionPreset{
	{ID: "720p", Label: "720p (1280×720)", Width: 1280, Height: 720},
	{ID: "1080p", Label: "1080p (1920×1080)", Width: 1920, Height: 1080},
	{ID: "1440p", Label: "1440p (2560×1440)", Width: 2560, Height: 1440},
	{ID: "native", Label: "Native (Uncapped)", Width: 0, Height: 0},
}

// WebcamFPSPresets lists supported webcam frame rates.
var WebcamFPSPresets = []int{10, 15, 24, 30}

// ScreenFPSPresets lists supported maximum screen-share frame rates.
var ScreenFPSPresets = []int{5, 10, 15, 24, 30}

// FindPresetByID looks up a preset by ID, returning the first fallback if not found.
func FindPresetByID(presets []VideoResolutionPreset, id string) (VideoResolutionPreset, bool) {
	for _, p := range presets {
		if p.ID == id {
			return p, true
		}
	}
	return VideoResolutionPreset{}, false
}

// FindPresetByDims looks up a preset matching (w, h).
func FindPresetByDims(presets []VideoResolutionPreset, w, h int) (VideoResolutionPreset, bool) {
	for _, p := range presets {
		if p.Width == w && p.Height == h {
			return p, true
		}
	}
	return VideoResolutionPreset{}, false
}
