package ui

import (
	"fyne.io/fyne/v2"
	evaui "github.com/datf/fyne-evaui"
	"github.com/datf/fyne-evaui/fonts/barlow"
)

// Supported EVA-UI palette names persisted in application preferences.
const (
	ThemeEVAOriginal = "EVA Original"
	ThemeEVAModern   = "EVA Modern"
	ThemeEVAMono     = "EVA Mono"
)

// AvailableThemes lists the selectable EVA-UI palettes in Settings.
var AvailableThemes = []string{
	ThemeEVAOriginal,
	ThemeEVAModern,
	ThemeEVAMono,
}

// NormalizeThemeName returns name if it matches a supported EVA-UI palette,
// or ThemeEVAOriginal otherwise.
func NormalizeThemeName(name string) string {
	switch name {
	case ThemeEVAOriginal, ThemeEVAModern, ThemeEVAMono:
		return name
	default:
		return ThemeEVAOriginal
	}
}

// NewAppTheme constructs the EVA-UI theme for the requested palette name
// configured with the embedded Barlow Condensed font set.
func NewAppTheme(name string) fyne.Theme {
	var palette evaui.Palette
	switch NormalizeThemeName(name) {
	case ThemeEVAModern:
		palette = evaui.PaletteModern
	case ThemeEVAMono:
		palette = evaui.PaletteMono
	default:
		palette = evaui.PaletteOriginal
	}
	return evaui.NewTheme(palette).WithFonts(barlow.FontSet())
}
