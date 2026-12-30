package theme

import "github.com/lotekrelay/matrix/style"

// Dark is the official icebath dark palette seed:
// deep glacial slate ground, crisp frosted ice blue primary, crimson accent reserved for voice/errors/alerts.
var Dark = style.Seed{
	Settings:   style.Settings{Scheme: style.Dark},
	Background: style.RGB(0x16, 0x1C, 0x24),
	Text:       style.RGB(0xE2, 0xE8, 0xF0),
	Primary:    style.RGB(0x7D, 0xD3, 0xFC),
	Secondary:  style.RGB(0xFB, 0x71, 0x85),
}

// Light is the official icebath daylight palette seed:
// cool glacial paper ground with WCAG AA (>5:1) deep ocean primary ink across active bars and wordmark.
var Light = style.Seed{
	Settings:   style.Settings{Scheme: style.Light},
	Background: style.RGB(0xF1, 0xF5, 0xF9),
	Text:       style.RGB(0x0F, 0x17, 0x2A),
	Primary:    style.RGB(0x00, 0x64, 0x9E),
	Secondary:  style.RGB(0xDC, 0x26, 0x26),
}

// Crimson returns the brand crimson accent adjusted for active polarity (high readability in both Dark and Light).
func Crimson(t style.Theme) style.Color {
	if t.Scheme == style.Light {
		return style.RGB(0xDC, 0x26, 0x26)
	}
	return style.RGB(0xFB, 0x71, 0x85)
}

// BrandGradient returns the clockwise glacial-blue -> crimson gradient stops for the hero border.
func BrandGradient(t style.Theme) []style.Color {
	if t.Scheme == style.Light {
		return []style.Color{
			style.RGB(0x02, 0x84, 0xC7),
			style.RGB(0x03, 0x69, 0xA1),
			style.RGB(0xDC, 0x26, 0x26),
			style.RGB(0x03, 0x69, 0xA1),
		}
	}
	return []style.Color{
		style.RGB(0x7D, 0xD3, 0xFC),
		style.RGB(0x38, 0xBD, 0xF8),
		style.RGB(0xFB, 0x71, 0x85),
		style.RGB(0x38, 0xBD, 0xF8),
	}
}

// Still locks Hovered and Pressed BG, FG, and Border.Color on non-interactive filled surfaces
// (matching Matrix widget.Still) so hovering over child controls never flashes or dims the parent panel.
func Still(t style.Theme, surf style.Surface) style.When {
	if surf.Material == style.Plain || surf.Material == style.Glass || surf.Material == style.Skeleton {
		return nil
	}
	bg, fg, bdr := t.Paint(surf, 0)
	lock := style.Style{
		Ink:    style.Ink{BG: bg, FG: fg},
		Border: style.Border{Color: bdr},
	}
	return style.When{
		style.Hovered: lock,
		style.Pressed: lock,
	}
}
