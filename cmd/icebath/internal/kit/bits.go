package kit

import (
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
)

// Fill returns the style for a box that takes all the room its parent gives it.
func Fill() m.Style {
	return m.NewStyle().WPct(100).HPct(100)
}

// Line returns the style for one row of text that never wraps and is cut where it ends.
func Line() m.Style {
	return m.NewStyle().H(1).Fixed().NoWrapText().Truncate()
}

// Faint returns the color for what a reader may pass over: rules, marks, placeholders.
func Faint(th m.Theme) m.Color {
	return m.Mix(th.FGSecondary, th.BG, 0.45)
}

// Hint is one entry in a footer's key list: a key and what it does.
type Hint struct {
	// Key is the key the user presses, such as "ctrl+k"
	Key string
	// Does says what the key does, in the window's language
	Does string
	// Run does it, for a user who clicks the hint. Nil draws a hint that cannot be clicked
	Run func()
}

// Hints draws key hints on one row, the most important first. Hints that do not fit are left out from the end.
func Hints(th m.Theme, hints ...Hint) m.Node {
	nodes := make([]m.Node, 0, len(hints))
	for _, hint := range hints {
		if hint.Key == "" && hint.Does == "" {
			continue
		}
		spans := []m.Span{m.S(hint.Key, m.NewStyle().FGColor(th.FG))}
		if hint.Does != "" {
			spans = append(spans, m.S(" "+hint.Does, m.NewStyle().FGColor(th.FGSecondary)))
		}
		props := m.Props{Key: hint.Key + hint.Does, Style: m.NewStyle().H(1).Fixed().NoWrapText()}
		if run := hint.Run; run != nil {
			props.OnClick = func(*m.MouseEvent) { run() }
			props.Style = props.Style.CursorShape(m.MouseShapePointer)
		}
		nodes = append(nodes, m.RichText(props, spans...))
	}
	return m.Row(m.Props{Style: m.NewStyle().H(1).GapAll(3).Clip().Shrink(1).MinW(0)}, nodes...)
}

// Dot draws the mark that says how a row is doing.
func Dot(th m.Theme, tone core.Tone) m.Node {
	return m.Text("●", m.NewStyle().FGColor(Tone(th, tone)).W(1).Fixed())
}

// Meter draws how full something is as a bar of width cells, in the color its fullness asks for.
func Meter(th m.Theme, share float64, width int) m.Node {
	share = max(0, min(1, share))
	filled := int(share*float64(width) + 0.5)
	if share > 0 && filled == 0 {
		filled = 1
	}
	ink := th.FGSecondary
	switch {
	case share >= 0.9:
		ink = th.Error
	case share >= 0.75:
		ink = th.Warning
	}
	return m.RichText(m.Props{Style: m.NewStyle().H(1).W(width).Fixed().NoWrapText()},
		m.S(strings.Repeat("━", filled), m.NewStyle().FGColor(ink)),
		m.S(strings.Repeat("━", width-filled), m.NewStyle().FGColor(Faint(th))),
	)
}

// Title draws the heading for one part of a view.
func Title(th m.Theme, text string) m.Node {
	return m.Text(text, Line().FGColor(th.FGSecondary).Bold())
}

// Press draws one row of text that does something when the user clicks it.
func Press(text string, style m.Style, run func()) *m.Element {
	return m.Row(m.Props{Style: m.NewStyle().H(1).Shrink(1).MinW(0).CursorShape(m.MouseShapePointer), OnClick: func(*m.MouseEvent) { run() }},
		m.Text(text, style))
}
