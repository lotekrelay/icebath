// Package ui is the thin layer over matrix that screens share: the theme, the four page shapes, status marks, empty and broken states.
// Screens use matrix components directly for everything else.
//
// The package keeps no state of its own and reads no viewport, and theme.go is the only file with a color in it.
package ui

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"
)

// Look is the person's choice of theme.
type Look string

const (
	System Look = ""      // Follows the terminal.
	Dark   Look = "dark"  // Always dark.
	Light  Look = "light" // Always light.
)

// Next returns the look that Alt+T turns to: the opposite of what shows, whichever way the person got there.
func (l Look) Next(shown style.Scheme) Look {
	if shown == style.Light {
		return Dark
	}
	return Light
}

// Seed returns the brand's palette for a look. shown is the scheme the terminal resolved, which System follows.
func Seed(look Look, shown style.Scheme) style.Seed {
	seed := style.Seed{Settings: style.Settings{Density: style.Compact}, Background: 0x0B0F15, Primary: 0x7DD3FC, Secondary: 0xEF233C}
	switch look {
	case Dark:
		seed.Scheme, shown = style.Dark, style.Dark
	case Light:
		seed.Scheme, shown = style.Light, style.Light
	}
	if shown == style.Light {
		seed.Background, seed.Primary, seed.Secondary = 0xF4F7FA, 0x0369A1, 0xDC2626
	}
	return seed
}

// Brand is the wordmark.
var Brand = component.View(func(c *state.Ctx) element.Node {
	t := state.Use(c, app.Theme)
	return component.RichText(component.Props{TextWrap: style.WrapNone, FlexShrink: style.Off, Label: "icebath"},
		text.Span{Text: "ice", Ink: style.Ink{FG: t.Primary, Attrs: style.Bold}},
		text.Span{Text: "┃", Ink: style.Ink{FG: t.Secondary, Attrs: style.Bold}},
		text.Span{Text: "bath", Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}})
})

// voice is one of the ways the client writes.
type voice struct {
	text  string
	ink   func(style.Theme) style.Ink
	looks style.Style
}

var written = component.New(func(c *state.Ctx, v voice) element.Node {
	return component.Text(v.text, style.Style{Ink: v.ink(state.Use(c, app.Theme))}, v.looks)
})

// Title writes the one heading of a pane.
func Title(text string, styles ...style.Style) element.Node {
	return written(voice{text, func(t style.Theme) style.Ink { return style.Ink{FG: t.FGHighlight, Attrs: style.Bold} }, style.Merge(styles...)})
}

// Heading writes the heading of a group.
func Heading(text string, styles ...style.Style) element.Node {
	return written(voice{text, func(t style.Theme) style.Ink { return style.Ink{FG: t.FGSecondary, Attrs: style.Bold} }, style.Merge(styles...)})
}

// Quiet writes descriptions and metadata.
func Quiet(text string, styles ...style.Style) element.Node {
	return written(voice{text, func(t style.Theme) style.Ink { return style.Ink{FG: t.FGSecondary} }, style.Merge(styles...)})
}

// Line keeps text on one line and cuts what does not fit.
var Line = style.Style{TextWrap: style.WrapTruncate}

// Prose wraps text at a width that reads well.
var Prose = style.Style{TextWrap: style.WrapWord, MaxWidth: 88}

// Fill makes a pane take the room that is left, however large its content is.
var Fill = style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, MinHeight: style.Zero}

// Filling returns p with [Fill] under its own style.
func Filling(p component.Props) component.Props {
	p.Style = style.Merge(Fill, p.Style)
	return p
}
