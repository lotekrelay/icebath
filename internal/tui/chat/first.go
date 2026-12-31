package chat

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// steps shows first-run setup. A message that has to wait for a model gives the keyboard back to the open step, which is all that is left
// to do for it.
var steps = component.View(func(c *state.Ctx) element.Node {
	chat, here := state.Use(c, thread.Current), state.Use(c, ui.Here)
	first := chat.First
	step, coming := state.UseRef[*element.Host](c, nil), state.UseRef(c, false)
	held := state.UseRef(c, first.Held)
	state.UseEffect(c, func() state.Cleanup {
		if first.Held != "" && first.Held != held.Current && step.Current != nil {
			step.Current.Focus()
		}
		held.Current = first.Held
		return nil
	}, state.On(first.Held))
	// What a step focuses as it opens is its list or field. The buttons under it are not what to come back to.
	take := here.Take
	here.Take = func() bool {
		// Who writes already goes on writing. The steps stand above, and Shift+Tab leads there.
		coming.Current = take() && chat.Draft.Get().Empty()
		return coming.Current
	}
	return component.Col(ui.Filling(component.Props{OnFocus: func(ev *event.FocusEvent) {
		if coming.Current {
			step.Current, coming.Current = ev.Target, false
		}
	}}), element.Provide(ui.Here, here, first.Steps()))
})
