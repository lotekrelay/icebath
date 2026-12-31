package ui

import (
	"strconv"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Trail is where a page stands in the window's history. The root window provides it to each page.
type Trail struct {
	Item string                 // The key of the item that is open inside the page, empty for the page itself.
	Open func(key, name string) // Opens an item as one step of the history, so Esc comes back from it. The header shows name.
	Back func()                 // Goes back one step.
	Come func()                 // Says that the person came to another part of the page, which then takes the focus.
	Heir func()                 // Says that what a dialog gives the focus back to is gone, and what takes its place gets the focus then.
	Owed func(Target)           // Names what gets the focus once the dialog that holds it closes, or what an arrival waits for.
	Take func() bool            // Reports, once for each time the person came to the page, that nothing has claimed the focus yet.
}

// Here provides the [Trail] of the page a component is in.
var Here = state.NewContext(Trail{Open: func(string, string) {}, Back: func() {}, Come: func() {}, Take: func() bool { return true }})

// Target is a handle to what a page puts the focus on: a *element.Host, or a handle of matrix that holds one, such as component.ListHandle
// and component.TextHandle.
type Target interface {
	Focus()
	State() style.State
}

// UseArrival is a hook that puts the focus on a page's main list or field when the person comes to the page, also when that appears only
// once its data arrived. When the target goes away while it has the focus, such as for a reload, it gets the focus back as it returns.
// Content that appears at any other time never takes the keyboard from the person.
func UseArrival(c *state.Ctx, target func() Target) { useArrival(c, target, state.OnMount) }

// useArrival is [UseArrival] for a component whose target appears and goes as deps change, while the component itself stays.
func useArrival(c *state.Ctx, target func() Target, deps state.Deps) {
	here := state.Use(c, Here)
	state.UseLayoutEffect(c, func() state.Cleanup {
		at := target()
		if here.Take() {
			arrive(here, at)
		}
		return func() {
			if holding(at) {
				here.Come()
			}
		}
	}, deps)
}

// Claim tells the page that the person chose where the keyboard goes, such as with the key of a filter. A list that appeared behind a dialog
// and still waits for the focus gets it no more.
func (t Trail) Claim() {
	t.Take()
	if t.Owed != nil {
		t.Owed(nil)
	}
}

// arrive puts the focus on a target. A dialog keeps the focus from what is behind it, and moves inside the dialog make matrix forget who asked,
// so the target is owed the focus then.
func arrive(here Trail, at Target) {
	if at.Focus(); !holding(at) && here.Owed != nil {
		here.Owed(at)
	}
}

// holding reports whether t has the focus.
func holding(t Target) bool { return t.State()&(style.Focused|style.FocusWithin) != 0 }

// Page lays a page out: a one-line bar of controls and facts, and a body that takes the rest. It is the Sheet and Stream shape, and what
// the others stand in.
func Page(bar []element.Node, body ...element.Node) element.Node {
	var top element.Node
	if len(bar) > 0 {
		top = component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexShrink: style.Off, FlexWrap: style.On, AlignItems: style.Center}, bar...)
	}
	return component.Col(Filling(component.Props{Gap: 1}), append([]element.Node{top}, body...)...)
}

// Part is one of the tabs of a page.
type Part struct {
	ID, Label string
	Content   element.Node
}

type partsProps struct {
	label string
	at    state.Binding[string]
	parts []Part
}

// Parts shows a page in tabs and keeps the ones out of sight as the person left them. The digits go to a tab from anywhere on the page.
func Parts(label string, at state.Binding[string], all ...Part) element.Node {
	return parts(partsProps{label, at, all})
}

var parts = component.New(func(c *state.Ctx, p partsProps) element.Node {
	here := state.Use(c, Here)
	panels, commands := make([]component.Panel, len(p.parts)), make([]Command, len(p.parts))
	for i, part := range p.parts {
		panels[i] = component.Panel{Item: component.Item{ID: part.ID, Label: part.Label}, Content: component.Col(component.Props{Style: Fill}, part.Content)}
		commands[i] = Can(part.Label, strconv.Itoa(i+1), func() {
			if p.at.Get() != part.ID {
				here.Come()
			}
			p.at.Set(part.ID)
		})
	}
	UseCommands(c, commands...)
	return component.Tabs(component.TabsProps{Label: p.label, Selected: p.at, KeepMounted: true, Panels: panels,
		Style: style.Merge(Fill, style.Style{Gap: 1, When: style.When{style.MaxHeight(22): {Gap: style.Zero}}})})
})

// Lane is one column of a [Board].
type Lane struct {
	Key   string
	Title string
	Count int
	Body  element.Node
}

// Board shows every lane side by side. A lane with nothing in it folds to a strip that still carries its name.
func Board(lanes ...Lane) element.Node {
	return component.Row(Filling(component.Props{Gap: 2, AlignItems: style.Stretch}),
		element.Each(lanes, func(l Lane) string { return l.Key }, func(_ int, l Lane) element.Node {
			if l.Count == 0 {
				return component.Col(component.Props{Width: 1, FlexShrink: style.Off, Label: l.Title + ", empty", Role: "group"},
					Quiet(strings.Join(strings.Split(l.Title, ""), "\n")))
			}
			return component.Col(Filling(component.Props{Gap: 1, Label: l.Title, Role: "group"}),
				Heading(l.Title+" "+strconv.Itoa(l.Count), Line), l.Body)
		}))
}
