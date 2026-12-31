package signin

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

type steadyProps[T any] struct {
	id      string
	data    link.Data[T]
	waiting element.Node
	view    func(T) element.Node
}

// Steady shows something read from the server like ui.Show, and leaves the view in place when a later read fails. ui.Show draws the view
// anew then, which closes a dialog in it and loses what the person types. id names what is read: another one starts the view over.
func Steady[T any](id string, data link.Data[T], view func(T) element.Node) element.Node {
	return element.New(renderSteady[T], steadyProps[T]{id: id, data: data, view: view})
}

// SteadyAfter is [Steady] for a first read that takes long. waiting says so until something arrived.
func SteadyAfter[T any](id string, data link.Data[T], waiting element.Node, view func(T) element.Node) element.Node {
	return element.New(renderSteady[T], steadyProps[T]{id, data, waiting, view})
}

func renderSteady[T any](_ *state.Ctx, p steadyProps[T]) element.Node {
	value, has := p.data.Value()
	switch {
	case !has && p.waiting != nil && p.data.Err() == nil:
		return p.waiting
	case !has:
		return ui.Show(p.data, p.view)
	}
	var trouble element.Node
	if p.data.Err() != nil {
		trouble = component.Row(component.Props{Gap: 2, FlexShrink: style.Off, AlignItems: style.Start},
			ui.Status(ui.Failed, "This may be out of date. "+link.Sentence(p.data.Err())), ui.Button(ui.Can("Try again", "", p.data.Reload), false))
	}
	return component.Col(component.Props{Key: p.id, Gap: 1, FlexGrow: 1, MinHeight: style.Zero, MinWidth: style.Zero}, trouble, p.view(value))
}

// UseSearch is a hook that has / reach the search of a list from anywhere around it, and returns the ID the list takes. A list takes the key
// by itself only while it has the keyboard. From a button beside it, or from nowhere, the letters typed after it would run commands.
func UseSearch(c *state.Ctx, shown bool) string {
	name, program := state.UseID(c), state.Use(c, app.Current)
	search := ui.Can("Search", "/", func() {
		if field := program.Find(name + "-filter"); field != nil {
			field.Focus()
		}
	})
	search.Disabled = !shown
	ui.UseCommands(c, search)
	return name
}

type arrivingProps[T any] struct {
	ref  *state.RefObject[component.ListHandle]
	list component.ListProps[T]
}

// ArrivingList is a list that takes the keyboard as it appears, for a step whose next move is a choice, and whose search / reaches from
// anywhere around it. ref is the list's own.
func ArrivingList[T any](ref *state.RefObject[component.ListHandle], list component.ListProps[T]) element.Node {
	return element.New(renderArriving[T], arrivingProps[T]{ref, list})
}

func renderArriving[T any](c *state.Ctx, p arrivingProps[T]) element.Node {
	ui.UseArrival(c, func() ui.Target { return p.ref.Current })
	p.list.ID = UseSearch(c, p.list.Filter.Show)
	return component.List(p.list)
}
