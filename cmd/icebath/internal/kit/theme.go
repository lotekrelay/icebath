// Package kit is the terminal client's design system on the matrix framework: its themes, the small pieces every view is built from,
// the page and the collection every view shares, and the hooks that read a server.
package kit

import (
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
)

// Accent is one accent color a user picks.
type Accent struct {
	// Name is what the client keeps in its settings
	Name string
	// Title is what the user reads
	Title string
	// Hue is the color's hue in degrees, and Chroma how strong it is
	Hue, Chroma float64
}

// Accents are the accent colors a user picks from, the first one the default.
var Accents = []Accent{
	{Name: "ice", Title: "Ice", Hue: 222, Chroma: 0.105},
	{Name: "mint", Title: "Mint", Hue: 165, Chroma: 0.115},
	{Name: "amber", Title: "Amber", Hue: 78, Chroma: 0.125},
	{Name: "violet", Title: "Violet", Hue: 295, Chroma: 0.12},
	{Name: "rose", Title: "Rose", Hue: 12, Chroma: 0.12},
	{Name: "stone", Title: "Stone", Hue: 250, Chroma: 0.012},
}

// accent returns the accent named name, and the default accent for a name the client does not know.
func accent(name string) Accent {
	for _, a := range Accents {
		if a.Name == name {
			return a
		}
	}
	return Accents[0]
}

// Themes returns the dark and the light theme the client's settings ask for.
func Themes(prefs core.Prefs) (dark, light m.Theme) {
	a := accent(prefs.Accent)
	density := m.DensityComfortable
	if prefs.Compact {
		density = m.DensityCompact
	}
	dark = m.BuildTheme(m.ThemeOpts{
		Name:          "icebath dark",
		Mode:          m.ModeDark,
		Density:       density,
		Background:    m.OKLCH(0.205, 0.016, 255),
		Text:          m.OKLCH(0.93, 0.008, 255),
		Primary:       m.OKLCH(0.80, a.Chroma, a.Hue),
		Secondary:     m.OKLCH(0.78, a.Chroma*0.8, a.Hue+58),
		DisableMotion: prefs.Still,
	})
	light = m.BuildTheme(m.ThemeOpts{
		Name:          "icebath light",
		Mode:          m.ModeLight,
		Density:       density,
		Background:    m.OKLCH(0.968, 0.006, 255),
		Text:          m.OKLCH(0.26, 0.015, 255),
		Primary:       m.OKLCH(0.52, a.Chroma+0.02, a.Hue),
		Secondary:     m.OKLCH(0.50, a.Chroma, a.Hue+58),
		DisableMotion: prefs.Still,
	})
	return dark, light
}

// Tone returns the theme color for tone.
func Tone(th m.Theme, tone core.Tone) m.Color {
	switch tone {
	case core.ToneGood:
		return th.Success
	case core.ToneWarn:
		return th.Warning
	case core.ToneError:
		return th.Error
	}
	return th.FGSecondary
}
