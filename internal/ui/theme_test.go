package ui

import (
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
	evaui "github.com/datf/fyne-evaui"
)

func TestNormalizeThemeName(t *testing.T) {
	if got := NormalizeThemeName(""); got != ThemeEVAOriginal {
		t.Fatalf("empty name = %q, want %q", got, ThemeEVAOriginal)
	}
	if got := NormalizeThemeName("unknown"); got != ThemeEVAOriginal {
		t.Fatalf("unknown name = %q, want %q", got, ThemeEVAOriginal)
	}
	for _, want := range AvailableThemes {
		if got := NormalizeThemeName(want); got != want {
			t.Fatalf("NormalizeThemeName(%q) = %q, want %q", want, got, want)
		}
	}
}

func TestNewAppTheme(t *testing.T) {
	cases := []struct {
		name string
		want fyne.Theme
	}{
		{ThemeEVAOriginal, evaui.NewTheme(evaui.PaletteOriginal)},
		{ThemeEVAModern, evaui.NewTheme(evaui.PaletteModern)},
		{ThemeEVAMono, evaui.NewTheme(evaui.PaletteMono)},
		{"fallback", evaui.NewTheme(evaui.PaletteOriginal)},
	}
	for _, tc := range cases {
		th := NewAppTheme(tc.name)
		if got, want := th.Color(theme.ColorNameBackground, theme.VariantDark), tc.want.Color(theme.ColorNameBackground, theme.VariantDark); got != want {
			t.Fatalf("theme %q background = %v, want %v", tc.name, got, want)
		}
		if res := th.Font(fyne.TextStyle{}); res == nil || res.Name() != "BarlowCondensed-Regular.ttf" {
			t.Fatalf("theme %q regular font = %v, want BarlowCondensed-Regular.ttf", tc.name, res)
		}
		if res := th.Font(fyne.TextStyle{Bold: true}); res == nil || res.Name() != "BarlowCondensed-SemiBold.ttf" {
			t.Fatalf("theme %q bold font = %v, want BarlowCondensed-SemiBold.ttf", tc.name, res)
		}
	}
}
