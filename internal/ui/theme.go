package ui

import (
	"image/color"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// CotillaTheme customizes the Fyne v2.8 visual palette while delegating icons,
// fonts, and fallback metrics to theme.DefaultTheme().
type CotillaTheme struct {
	variant fyne.ThemeVariant
}

// NewCotillaTheme constructs a CotillaTheme with the requested Light or Dark variant.
func NewCotillaTheme(variant fyne.ThemeVariant) *CotillaTheme {
	return &CotillaTheme{variant: variant}
}

func (t *CotillaTheme) Color(name fyne.ThemeColorName, _ fyne.ThemeVariant) color.Color {
	switch name {
	case theme.ColorNamePrimary:
		return color.NRGBA{R: 0x63, G: 0x66, B: 0xF1, A: 0xFF} // Indigo accent
	case theme.ColorNameSuccess:
		return color.NRGBA{R: 0x22, G: 0xC5, B: 0x5E, A: 0xFF} // Emerald
	case theme.ColorNameError:
		return color.NRGBA{R: 0xEF, G: 0x44, B: 0x44, A: 0xFF} // Rose-red
	case theme.ColorNameWarning:
		return color.NRGBA{R: 0xF5, G: 0x9E, B: 0x0B, A: 0xFF} // Amber
	case theme.ColorNameBackground:
		if t.variant == theme.VariantLight {
			return color.NRGBA{R: 0xF8, G: 0xFA, B: 0xFC, A: 0xFF}
		}
		return color.NRGBA{R: 0x0F, G: 0x17, B: 0x2A, A: 0xFF}
	case theme.ColorNameInputBackground:
		if t.variant == theme.VariantLight {
			return color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
		}
		return color.NRGBA{R: 0x1E, G: 0x29, B: 0x3B, A: 0xFF}
	}
	return theme.DefaultTheme().Color(name, t.variant)
}

func (t *CotillaTheme) Font(style fyne.TextStyle) fyne.Resource {
	return theme.DefaultTheme().Font(style)
}

func (t *CotillaTheme) Icon(name fyne.ThemeIconName) fyne.Resource {
	return theme.DefaultTheme().Icon(name)
}

func (t *CotillaTheme) Size(name fyne.ThemeSizeName) float32 {
	switch name {
	case theme.SizeNamePadding:
		return 6
	case theme.SizeNameInlineIcon:
		return 18
	}
	return theme.DefaultTheme().Size(name)
}
