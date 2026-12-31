package shell

import (
	"context"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

type startProps struct {
	open     func(context.Context) (*link.Link, error)
	registry *Registry
}

// Start is the window from its first moment: it says that it connects while open runs, says what is wrong when open fails, and is [Root]
// from then on.
func Start(open func(context.Context) (*link.Link, error), r *Registry) element.Node {
	return starting(startProps{open, r})
}

var starting = component.New(func(c *state.Ctx, p startProps) element.Node {
	opening := state.UseResource(c, p.open, state.OnMount)
	got := state.Use(c, opening.Result())
	if got.Value != nil {
		return Root(got.Value, p.registry)
	}
	var body element.Node = component.Spinner(component.SpinnerProps{Label: "Connecting to the icebath server"})
	if got.Err != nil {
		body = refused(refusedProps{got.Err, opening.Reload})
	}
	return component.Col(component.Props{Width: style.Full, Height: style.Full, Gap: 1, Padding: style.XY(2, 1)}, ui.Brand(), body)
})

type refusedProps struct {
	err   error
	again func()
}

// refused says why the window has no server.
var refused = component.New(func(c *state.Ctx, p refusedProps) element.Node {
	again, quit := ui.Can("Try again", "r", p.again), ui.Can("Quit", "q", state.Use(c, app.Current).Quit)
	ui.UseCommands(c, again, quit)
	return component.Col(component.Props{Gap: 1, AlignItems: style.Start}, ui.Status(ui.Failed, link.Sentence(p.err)), ui.Buttons(false, again, quit))
})
