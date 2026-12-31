// Package knobs shows and changes what holds for this conversation: model, effort, speed, account, mixture, approvals and what Enter does.
//
// The row under the message field says it all the time, a picker changes each part, Alt+O lists every panel and control, and the panel
// This conversation holds the rest with the shortcuts of the profile. The choices and their words are the server's.
package knobs

import (
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// told is the notice with what the server said about the last change.
const told = "knob"

// menuOpen stands for the menu where a picker's knob stands.
const menuOpen knob = "menu"

// asked are the controls the server names in its answer to a command.
var asked = map[string]knob{"model": model, "reasoning": effort, "personality": personality}

// Status is the row under the message field. Each part of it is a control.
func Status() element.Node { return statusView() }

var statusView = component.View(func(c *state.Ctx) element.Node {
	f := useFacts(c)
	open, show := state.UseState(c, knob(""))
	close := func() { show("") }
	changer := useChanger(c, f, true, close)
	turn := func(k knob) {
		changer.clear()
		show(k)
	}
	key := func(label, key string, k knob) ui.Command {
		command := ui.Can(label, key, func() { turn(k) })
		command.Global = true
		return command
	}
	ui.UseCommands(c, key("Model", "alt+m", model), key("Effort", "alt+e", effort), key("Speed", "alt+s", speed),
		key("Everything about this conversation", "alt+o", menuOpen))
	// A command such as /model asks for a control. One asked for before this row was here has been answered.
	wanted := state.UseRef(c, f.chat.Want.Seq)
	answer := state.UseEffectEvent(c, func() {
		if want := f.chat.Want; want.Seq != wanted.Current {
			wanted.Current = want.Seq
			if k, has := asked[want.Control]; has {
				changer.clear()
				show(k)
			}
		}
	})
	state.UseEffect(c, func() state.Cleanup { answer(); return nil }, state.On(f.chat.Want.Seq))

	// What the server said about the change before is read by now, and would stand over the control.
	toasts := state.Use(c, component.Toasts)
	state.UseEffect(c, func() state.Cleanup {
		if open != "" {
			toasts.Dismiss(told)
		}
		return nil
	}, state.On(open))

	var over element.Node
	switch open {
	case "":
	case menuOpen:
		over = menu(menuProps{f, close, show})
	default:
		over = picker(pickerProps{open, f, changer, close})
	}
	return element.Fragment(line(lineProps{f, turn}), over)
})

// lower returns the server's title for the middle of a sentence.
func lower(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
