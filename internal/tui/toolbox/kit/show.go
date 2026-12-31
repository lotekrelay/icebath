package kit

import (
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// aim is an item a page is about to open.
type aim struct {
	words string
	made  bool // It was just made, so it comes with a later list.
}

// UseAim is a hook that opens the item a page was opened for, such as the server in "/mcp acme", once the list that holds it is ready. find
// returns the key and the name of the item that words name, and an empty key for none. It returns the function that opens an item that was
// just made, as soon as the list has it.
func UseAim(c *state.Ctx, v shell.Visit, ready bool, find func(words string) (key, name string)) func(made string) {
	here := state.Use(c, ui.Here)
	at, set := state.UseState(c, aim{})
	shell.UseVisit(c, v, func(v shell.Visit) {
		// A command for another profile leads to the page alone, since the item is not the one of this window's profile.
		if words := strings.TrimSpace(v.Argument); !strings.HasPrefix(words, "@") {
			set(aim{words: words})
		}
	})
	key, name := "", ""
	if at.words != "" && ready {
		key, name = find(at.words)
	}
	state.UseEffect(c, func() state.Cleanup {
		if ready && at.words != "" && (key != "" || !at.made) {
			set(aim{})
			if key != "" && here.Item != key {
				here.Open(key, name)
			}
		}
		return nil
	}, state.On(at, key, ready))
	return func(made string) { set(aim{words: made, made: true}) }
}

// Option is one of the choices of a [Choose].
func Option(value, label, about string) component.Choice[string] {
	return component.Choice[string]{Item: component.Item{ID: "value:" + value, Label: label, Description: about}, Value: value}
}

// Choose is a field with a list to pick one value from. A long list can be filtered.
func Choose(label, hint string, value state.Binding[string], failed error, options ...component.Choice[string]) element.Node {
	return ui.Select(component.SelectProps[string]{Placeholder: "Choose one", Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value, Err: failed},
		Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 10, Placeholder: "Filter"}}})
}

// Tick is a field that is on or off.
func Tick(label, hint string, value state.Binding[bool]) element.Node {
	return component.Checkbox(component.ToggleProps{Field: component.Field[bool]{Props: component.Props{Label: label}, Hint: hint, Value: value}})
}
