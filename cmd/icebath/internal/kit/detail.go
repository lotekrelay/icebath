package kit

import (
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
)

// Fact is one named value of what a view shows.
type Fact struct {
	// Name says what the value is, in the window's language
	Name string
	// Value is the value. A fact with an empty value is left out
	Value string
	// Tone colors the value
	Tone core.Tone
	// Code draws the value as something a user may copy: a path, a command, a key
	Code bool
}

// Facts draws named values as a sheet: each name in a quiet column, its value beside it. Facts with no value are left out.
var Facts = m.Component(func(c *m.Ctx, facts []Fact) m.Node {
	return sheet(m.UseTheme(c), facts, 0)
})

// factsWideProps are a sheet and the smallest width for its name column.
type factsWideProps struct {
	facts []Fact
	width int
}

// factsWide draws FactsWide's sheet.
var factsWide = m.Component(func(c *m.Ctx, p factsWideProps) m.Node {
	return sheet(m.UseTheme(c), p.facts, p.width)
})

// FactsWide is Facts with the name column at least width cells wide. A view that draws several sheets on one page gives each the
// width FactsWidth returns for all of them, so their values start in one column.
func FactsWide(facts []Fact, width int) m.Node {
	return factsWide(factsWideProps{facts: facts, width: width})
}

// factsColumn is the maximum width of a sheet's name column.
const factsColumn = 24

// FactsWidth returns the width of the name column that fits every one of sheets.
func FactsWidth(sheets ...[]Fact) int {
	width := 0
	for _, facts := range sheets {
		for _, fact := range facts {
			if strings.TrimSpace(fact.Value) != "" {
				width = max(width, m.StringWidth(fact.Name))
			}
		}
	}
	return min(width, factsColumn)
}

// sheet draws facts with the name column at least least cells wide.
func sheet(th m.Theme, facts []Fact, least int) m.Node {
	width := max(FactsWidth(facts), min(least, factsColumn))
	rows := make([]m.Node, 0, len(facts))
	for _, fact := range facts {
		if strings.TrimSpace(fact.Value) == "" {
			continue
		}
		ink := th.FG
		switch {
		case fact.Tone != core.ToneInfo:
			ink = Tone(th, fact.Tone)
		case fact.Code:
			ink = th.FGHighlight
		}
		rows = append(rows, m.Row(m.Props{Key: fact.Name, Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text(fact.Name, m.NewStyle().W(width).Fixed().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
			m.Text(Clean(fact.Value), m.NewStyle().Flex(1).MinW(0).FGColor(ink).WrapMode(m.WrapWord)),
		))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// Heading draws the name of the thing a detail pane shows, with one quiet line under it.
func Heading(th m.Theme, title, about string) m.Node {
	rows := []m.Node{m.Text(title, m.NewStyle().Bold().FGColor(th.FGHighlight).WrapMode(m.WrapWord))}
	if strings.TrimSpace(about) != "" {
		rows = append(rows, m.Text(Clean(about), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// Part draws a titled part of a detail pane. A part with nothing in it is left out.
func Part(th m.Theme, title string, children ...m.Node) m.Node {
	kept := make([]m.Node, 0, len(children))
	for _, child := range children {
		if child != nil {
			kept = append(kept, child)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, append([]m.Node{Title(th, title)}, kept...)...)
}

// Prose draws text the server wrote as Markdown.
func Prose(text string) m.Node {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return m.Markdown(m.MarkdownProps{Content: text, SoftWrapCode: true, Style: m.NewStyle().WPct(100)})
}

// Quiet draws a paragraph of secondary words.
func Quiet(th m.Theme, text string) m.Node {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return m.Text(Clean(text), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord))
}

// Block draws text a user may copy on the carved surface code is shown on: a command, a path, a piece of a file.
func Block(th m.Theme, text string) m.Node {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return m.Surface(m.SurfaceProps{Elevation: -2, Borderless: true, Rounded: m.RadiusSM, Style: m.NewStyle().WPct(100).PadXY(1, 0)},
		m.Text(Clean(text), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapChar)))
}

// Items draws short lines as a list, each with a mark in the color its tone asks for.
func Items(th m.Theme, tone core.Tone, lines ...string) m.Node {
	rows := make([]m.Node, 0, len(lines))
	for _, text := range lines {
		if strings.TrimSpace(text) == "" {
			continue
		}
		rows = append(rows, m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			m.Text("·", m.NewStyle().W(1).Fixed().FGColor(Tone(th, tone))),
			m.Text(Clean(text), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)),
		))
	}
	if len(rows) == 0 {
		return nil
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}
