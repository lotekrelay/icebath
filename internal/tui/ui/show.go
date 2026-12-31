package ui

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// Show draws something read from the server in whatever phase it is. Loading, broken and ended each look like what they are, and view
// draws the value alone. A value that may be out of date keeps showing under a line that says so.
func Show[T any](d link.Data[T], view func(T) element.Node) element.Node {
	value, has := d.Value()
	again := Can("Try again", "", d.Reload)
	switch {
	case has:
		// The value stands in the same place with and without the line above it, so what the person is in stays as it is.
		var old element.Node
		if d.Phase() != link.Ready && (d.Phase() != link.Ended || d.Err() != nil) {
			old = component.Row(component.Props{Gap: 2, FlexShrink: style.Off, AlignItems: style.Start},
				Status(Failed, "This may be out of date. "+link.Sentence(d.Err())), Button(again, false))
		}
		return element.Fragment(old, view(value))
	case d.Phase() == link.Loading:
		return component.Spinner(component.SpinnerProps{Label: "Loading"})
	case d.Phase() == link.Ended && d.Err() == nil:
		return Status(Plain, "The server sent nothing.")
	}
	return failed(failedProps{link.Sentence(d.Err()), again})
}

type failedProps struct {
	why   string
	again Command
}

// failed says why there is nothing to show and offers to read it again. It is all the person can do there, so it takes the keyboard as
// they come, and hands it on to what a later read brings.
var failed = component.New(func(c *state.Ctx, p failedProps) element.Node {
	whole, button := state.UseRef[*element.Host](c, nil), state.UseRef(c, element.FragmentHandle{})
	UseArrival(c, func() Target { return emptied{whole.Current, button.Current} })
	// The column is not aligned to its start: matrix would measure the sentence before it takes the mark off, and a long word would run past the edge.
	return component.Col(component.Props{Ref: whole, Gap: 1, Role: "alert"},
		Status(Failed, p.why), component.Row(component.Props{}, element.FragmentWithRef(button, Button(p.again, false))))
})

type emptyProps struct {
	title, why string
	fill       Command
}

// Empty says that there is nothing here and offers what fills it.
func Empty(title, why string, fill Command) element.Node { return empty(emptyProps{title, why, fill}) }

// emptied is what an empty or failed state puts the focus on: its button. The state comes from the whole, which still knows that the button had the
// focus when the list that fills the place has taken the button away.
type emptied struct {
	*element.Host
	button element.FragmentHandle
}

func (e emptied) Focus() { e.button.Focus() }

var empty = component.New(func(c *state.Ctx, p emptyProps) element.Node {
	here := state.Use(c, Here)
	whole, button := state.UseRef[*element.Host](c, nil), state.UseRef(c, element.FragmentHandle{})
	UseArrival(c, func() Target { return emptied{whole.Current, button.Current} })

	// A dialog that opened over the button has the focus for now and gives it back to the button. What fills the place while the dialog is
	// open takes the button away, so it gets the focus in its stead.
	lent := state.UseRef(c, false)
	state.UseLayoutEffect(c, func() state.Cleanup {
		return func() {
			if lent.Current && here.Heir != nil {
				here.Heir()
			}
		}
	}, state.OnMount)
	return component.Col(component.Props{Ref: whole, OnFocus: func(*event.FocusEvent) { lent.Current = false },
		OnBlur: func(ev *event.FocusEvent) { lent.Current = InDialog(ev.RelatedTarget) }, Gap: 1, AlignItems: style.Start, Padding: style.XY(1, 0)},
		component.Col(component.Props{}, Title(p.title), Quiet(p.why, Prose)), element.FragmentWithRef(button, Button(p.fill, false)))
})

// InDialog reports whether h is in a dialog.
func InDialog(h *element.Host) bool {
	for ; h != nil; h = h.Parent() {
		if h.Role() == "dialog" {
			return true
		}
	}
	return false
}

// Fact is a line of a [Sheet].
type Fact struct {
	Label string
	Value string
	State State
	Notes []string // What explains the value or says what to do, one line each.
	Rows  []Fact   // The facts under this one.
}

// Sheet shows facts as a column of labels and a column of values, with the facts under a fact indented.
func Sheet(facts ...Fact) element.Node {
	return component.Col(component.Props{MinWidth: style.Zero, FlexShrink: style.Off}, lines(facts, 0)...)
}

func lines(facts []Fact, depth int) []element.Node {
	const labels = 24
	var all []element.Node
	for _, f := range facts {
		all = append(all, component.Row(component.Props{Gap: 2, FlexShrink: style.Off, Padding: style.Edges{Left: style.Cells(2 * depth)}},
			Quiet(f.Label, style.Style{Width: style.Clamp(10, style.Pct(36), style.Cells(max(labels-2*depth, 12))), FlexShrink: style.Off, TextWrap: style.WrapWord}),
			component.Row(Filling(component.Props{Gap: 1}), Mark(f.State),
				component.Col(component.Props{Style: Fill}, append([]element.Node{component.Text(f.Value)}, notes(f.Notes)...)...))))
		all = append(all, lines(f.Rows, depth+1)...)
	}
	return all
}

func notes(all []string) []element.Node {
	nodes := make([]element.Node, len(all))
	for i, note := range all {
		nodes[i] = Quiet(note, Prose)
	}
	return nodes
}
