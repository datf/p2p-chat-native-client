//go:build !android

package platform

// EnsureAudioPermission is a no-op on desktop platforms where OS prompts automatically.
func EnsureAudioPermission() bool {
	return true
}

// EnsureCameraPermission is a no-op on desktop platforms where OS prompts automatically.
func EnsureCameraPermission() bool {
	return true
}
