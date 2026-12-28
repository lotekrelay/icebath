package kit

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"
	"strconv"
)

// Fill is the style for an element that takes the remaining room in a row or a column, and shrinks when there is less.
var Fill = style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, MinHeight: style.Zero}

// BodyProps are the props for Body.
type BodyProps struct {
	About   string   // A sentence at the top that explains the view
	Actions []Action // The view's actions, shown as buttons at the top and available by their keys
	Group   string   // Heading for the actions in the command list. Empty means "This view".
	Scroll  bool     // Makes the whole content scroll. Leave it off in a view with a table or a log, because they scroll on their own.
	Plain   bool     // Leaves out the space around the content
}

// Body is a view's content: its description, its actions, and below them the children, which take the remaining room.
func Body(props BodyProps, children ...element.Node) *element.Element {
	// Each child keeps its position in the call, even when another child is nil. A banner that appears or disappears above a table
	// does not reset the table.
	placed := make([]element.Node, 0, len(children))
	for i, child := range children {
		if child != nil {
			placed = append(placed, element.Fragment(child).Key(strconv.Itoa(i)))
		}
	}
	return body(props, placed...)
}

var body = component.New(func(c *state.Ctx, props BodyProps) element.Node {
	UseActions(c, or(props.Group, T("This view")), props.Actions...)
	// Each part has a fixed position, whether it is visible or not, so that the content keeps its state when another part appears
	// or disappears.
	pad := style.XY(1, 0)
	if props.Plain {
		pad = style.Edges{}
	}
	inside := element.Children(c)
	var content element.Node
	if props.Scroll {
		content = component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: Fill}},
			component.Col(component.Props{Gap: 1}, inside...))
	} else {
		content = component.Col(component.Props{Style: style.Merge(Fill, style.Style{Gap: 1})}, inside...)
	}
	return component.Col(component.Props{Style: style.Merge(Fill, style.Style{Gap: 1, Padding: pad})},
		Quiet(props.About), Buttons(props.Actions...), content)
})

// Section is a part of a view with a heading.
func Section(title string, children ...element.Node) *element.Element {
	return section(title, children...)
}

var section = component.New(func(c *state.Ctx, title string) element.Node {
	theme := state.Use(c, app.Theme)
	inside := element.Children(c)
	all := make([]element.Node, 0, len(inside)+1)
	all = append(all, component.Text(title, style.Style{
		Ink: style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}, FlexShrink: style.Off,
	}))
	all = append(all, inside...)
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
})

// Panel is a frame with a title around children. Its border takes the accent color while the focus is inside.
func Panel(title string, children ...element.Node) *element.Element {
	return panel(title, children...)
}

var panel = component.New(func(c *state.Ctx, title string) element.Node {
	theme := state.Use(c, app.Theme)
	return component.Col(component.Props{
		Style: style.Merge(Fill, style.Style{
			Padding: style.XY(1, 0),
			Border:  style.Border{Frame: style.FrameRounded, Title: title},
			When:    style.When{style.FocusWithin: {Border: style.Border{Color: theme.BorderFocused}}},
		}),
	}, element.Children(c)...)
})

// Fact is a labeled value.
type Fact struct {
	Label string       // Name
	Value string       // Text
	Tone  style.Tone   // Color and meaning
	Node  element.Node // Shown instead of the value
	Hint  string       // More information, shown while the mouse is over the line
}

// Facts shows a list of labeled values. A fact that has neither a value nor a node is left out.
func Facts(facts ...Fact) element.Node {
	shown := make([]Fact, 0, len(facts))
	for _, f := range facts {
		if f.Value != "" || f.Node != nil {
			shown = append(shown, f)
		}
	}
	if len(shown) == 0 {
		return nil
	}
	return factList(shown)
}

var factList = component.New(func(c *state.Ctx, facts []Fact) element.Node {
	theme := state.Use(c, app.Theme)
	wide := 0
	for _, f := range facts {
		wide = max(wide, text.Width(f.Label))
	}
	wide = min(wide, 28)
	rows := make([]element.Node, len(facts))
	for i, f := range facts {
		value := f.Node
		if value == nil {
			ink := style.Ink{}
			if f.Tone != style.ToneAuto && f.Tone != style.Neutral {
				ink.FG = theme.Tone(f.Tone)
			}
			value = component.Text(f.Value, style.Style{Ink: ink, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero})
		}
		rows[i] = component.Row(component.Props{Gap: 2, Tooltip: f.Hint},
			component.Text(f.Label, style.Style{
				Ink: style.Ink{FG: theme.FGSecondary}, Width: style.Cells(wide), FlexShrink: style.Off,
				TextWrap: style.WrapTruncate,
			}),
			value,
		)
	}
	return component.Col(component.Props{FlexShrink: style.Off}, rows...)
})

// Quiet is text in a less prominent color.
func Quiet(said string) element.Node {
	if said == "" {
		return nil
	}
	return toned(tonedProps{said: said, quiet: true})
}

// Strong is bold, highlighted text.
func Strong(said string) element.Node {
	return toned(tonedProps{said: said, strong: true})
}

// Toned is text in a tone's color.
func Toned(said string, tone style.Tone) element.Node {
	return toned(tonedProps{said: said, tone: tone})
}

type tonedProps struct {
	said          string
	tone          style.Tone
	quiet, strong bool
}

var toned = component.New(func(c *state.Ctx, props tonedProps) element.Node {
	theme := state.Use(c, app.Theme)
	ink := style.Ink{}
	switch {
	case props.quiet:
		ink.FG = theme.FGSecondary
	case props.strong:
		ink = style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}
	case props.tone != style.ToneAuto && props.tone != style.Neutral:
		ink.FG = theme.Tone(props.tone)
	}
	return component.Text(props.said, style.Style{Ink: ink})
})

// Badge is a short label in a tone's color. It returns nil if the label is empty.
func Badge(label string, tone style.Tone) element.Node {
	if label == "" {
		return nil
	}
	return component.Badge(component.BadgeProps{Props: component.Props{
		Label: label, Style: style.Style{Surface: style.Surface{Tone: tone}, FlexShrink: style.Off},
	}})
}

// Tab is one of the parts that Tabs shows.
type Tab struct {
	ID      string       // Identity among the other tabs. Empty means the label.
	Label   string       // Name on the bar
	Badge   string       // Short text after the name, such as a count
	Content element.Node // The tab's content
}

// Tabs shows one of several parts of a view, and a bar to switch between them. It starts with the tab that has the ID start, or
// with the first tab if start is empty.
func Tabs(start string, tabs ...Tab) element.Node {
	panels := make([]component.Panel, len(tabs))
	for i, t := range tabs {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	var selected state.Prop[string]
	if start != "" {
		selected = state.Default(start)
	}
	return component.Tabs(component.TabsProps{
		Props: component.Props{Style: Fill}, Panels: panels, Selected: selected,
	})
}

// TabsProps are the props for TabsOf.
type TabsProps struct {
	Selected state.Prop[string] // The selected tab's ID, for a view that changes it or keeps it across pages
	Tabs     []Tab              // The parts
	Keep     bool               // Keeps the hidden parts mounted, with their state
}

// TabsOf is like Tabs, for a view that keeps the selected tab in its own state.
func TabsOf(props TabsProps) element.Node {
	panels := make([]component.Panel, len(props.Tabs))
	for i, t := range props.Tabs {
		panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label, Badge: t.Badge}, Content: t.Content}
	}
	return component.Tabs(component.TabsProps{
		Props: component.Props{Style: Fill}, Panels: panels, Selected: props.Selected, KeepMounted: props.Keep,
	})
}

// Split shows two parts of a view side by side, or one below the other when there is not enough room. The first part gets the given
// share of the room, from 0 to 1.
func Split(id string, share float64, first, second element.Node) element.Node {
	if second == nil {
		return first
	}
	return component.Responsive(component.Props{Style: Fill}, func(size style.Size) element.Node {
		props := component.SplitPaneProps{
			Props: component.Props{ID: id, Style: style.Merge(Fill, style.Style{Surface: style.Surface{Material: style.Plain}})},
			Ratio: state.Default(share), MinFirst: 12, MinSecond: 12,
		}
		if size.W < 100 {
			props.FlexDirection = style.Column
			props.MinFirst, props.MinSecond = 4, 4
		}
		return component.SplitPane(props, first, second)
	})
}

// or returns the first value that is not empty.
func or(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// Or returns the first value that is not empty.
func Or(values ...string) string {
	return or(values...)
}

// ToneColor returns the theme's color for a tone, for text that a view draws itself.
func ToneColor(c *state.Ctx, tone style.Tone) style.Color {
	return state.Use(c, app.Theme).Tone(tone)
}
