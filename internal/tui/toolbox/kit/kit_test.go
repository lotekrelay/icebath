package kit_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// TestReadingLeavesTheKeyboard has the list of a dialog go and come back while the person types in another field of it.
func TestReadingLeavesTheKeyboard(t *testing.T) {
	items := state.NewStore([]string{"one", "two"})
	page := component.New(func(c *state.Ctx, _ shell.Visit) element.Node {
		on, open := state.UseState(c, false)
		typed, set := state.UseState(c, "")
		all := state.Use(c, items)
		ui.UseCommands(c, ui.Can("Read", "r", func() { open(true) }))
		if !on {
			return component.Text("Closed")
		}
		return kit.Reading("Reading", func() { open(false) }, component.Col(ui.Filling(component.Props{}),
			component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Words"}, Value: state.Bind(typed, set)}}}),
			ui.Browse(ui.Browser[string]{Label: "Items", Items: all, Key: func(s string) string { return s }, Row: func(s string) ui.Row { return ui.Row{Name: s} },
				Detail: func(s string) element.Node { return component.Text("About " + s) }, Empty: ui.Empty("Nothing", "It is empty.", ui.Can("Fill it", "", func() {}))})))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "p", Title: "Place", Letter: "p", Pages: []shell.Page{{ID: "a", Title: "Page", View: func(v shell.Visit) element.Node { return page(v) }}}}}})
	keyboard := func(want string) {
		t.Helper()
		r.Until("the keyboard on "+want, func() bool { return r.Focus() == want })
	}
	r.See("Closed")
	r.Keys("r")
	keyboard("listbox Items") // The list takes it as the dialog opens.
	r.TabTo("textbox", "Words")
	r.Type("ab")
	for range 3 {
		r.Act(func() { items.Set(nil) })
		r.See("It is empty.")
		keyboard("textbox Words")
		r.Act(func() { items.Set([]string{"one", "two"}) })
		r.See("two")
		keyboard("textbox Words")
	}
	r.Type("c")
	r.See("abc")

	// Going into an item and back is the person's own move, and the keyboard follows it.
	r.TabTo("listbox", "Items")
	r.Keys("enter")
	r.See("About one")
	r.Keys("esc")
	keyboard("listbox Items")
	r.Keys("esc")
	r.See("Closed")
}

// TestARefusalIsSeen refuses a form that is taller than the window, and expects the reason, the buttons and what was typed.
func TestARefusalIsSeen(t *testing.T) {
	type note struct{ text string }
	var refuse atomic.Bool
	refuse.Store(true)
	page := component.New(func(c *state.Ctx, _ shell.Visit) element.Node {
		on, open := state.UseState(c, false)
		ui.UseCommands(c, ui.Can("Write", "w", func() { open(true) }))
		if !on {
			return component.Text("Closed")
		}
		return kit.Ask(kit.AskProps[note]{Title: "A long form", About: strings.Repeat("What this form is for and what it does. ", 8), Yes: "Save", Shut: func() { open(false) },
			Send: func(context.Context, note) error {
				if refuse.Load() {
					return errors.New("The file of notes is full.")
				}
				return nil
			},
			Fields: func(v state.Binding[note]) element.Node {
				fields := []element.Node{kit.Entry{Label: "Words", First: true}.In(v.Field(func(n *note) *string { return &n.text }))}
				for range 9 {
					fields = append(fields, kit.Entry{Label: "More", Hint: "Something to say about it."}.In(v.Field(func(n *note) *string { return &n.text })))
				}
				fields = append(fields, kit.Entry{Label: "Last"}.In(v.Field(func(n *note) *string { return &n.text })))
				return component.Col(component.Props{Gap: 1}, fields...)
			}})
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "p", Title: "Place", Letter: "p", Pages: []shell.Page{{ID: "a", Title: "Page", View: func(v shell.Visit) element.Node { return page(v) }}}}}})
	r.See("Closed")
	r.Keys("w")
	r.See("A long form")
	r.Until("the keyboard in the first field", func() bool { return r.Focus() == "textbox Words" })
	r.Type("kept")
	r.See("More below")
	r.Shot("kit-ask-tall-small")
	if !r.Shows("Save") || !r.Shows("Cancel") {
		t.Errorf("The buttons of a tall form are out of view:\n%s", r.Text())
	}
	r.Keys("enter")
	r.See("The file of notes is full.")
	r.Shot("kit-ask-refused-small")
	if !r.Shows("Save") || !r.Shows("kept") {
		t.Errorf("After a refusal the buttons and what was typed are still there:\n%s", r.Text())
	}
	refuse.Store(false)
	r.TabTo("button", "Save")
	r.Gone("More below") // The last field came into view on the way to the button.
	r.Keys("enter")
	r.See("Closed")
}

// TestATabLeavesItsItem opens an item in one tab and goes to another, where the header names the page alone and Esc has nothing to close.
func TestATabLeavesItsItem(t *testing.T) {
	list := func(label string) element.Node {
		return kit.Tab(label, ui.Browse(ui.Browser[string]{Label: label, Items: []string{label + " one", label + " two"}, Key: func(s string) string { return s },
			Row: func(s string) ui.Row { return ui.Row{Name: s} }, Detail: func(s string) element.Node { return component.Text("About " + s) }}))
	}
	page := component.New(func(c *state.Ctx, v shell.Visit) element.Node {
		return ui.Parts("Page", kit.UseTabs(c, v, "a", nil), ui.Part{ID: "a", Label: "First", Content: list("Apples")}, ui.Part{ID: "b", Label: "Second", Content: list("Pears")})
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "p", Title: "Place", Letter: "p", Pages: []shell.Page{{ID: "a", Title: "Page", View: func(v shell.Visit) element.Node { return page(v) }}}}}})
	r.See("Apples two")
	r.Keys("enter")
	r.See("About Apples one")
	r.See("Page / Apples one")
	r.Keys("2")
	r.See("Pears two")
	r.Gone("Page / Apples one")
	r.Keys("enter")
	r.See("About Pears one")
	r.Keys("esc")
	r.See("Pears two")
	r.Keys("1")
	r.See("Apples two")
	r.Gone("About Apples one")
}
