package browser

import (
	"testing"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The row a list shows as chosen stays chosen when another one arrives above it, also when the person has not moved in the list yet. The
// keys act on it, so a "remove" pressed as the row arrives must not work on another item.
func TestChosenStays(t *testing.T) {
	var add func()
	page := component.New(func(c *state.Ctx, _ shell.Visit) element.Node {
		items, set := state.UseState(c, []string{"first"})
		add = func() { set([]string{"arrived", "first"}) }
		return ui.Browse(ui.Browser[string]{Label: "Things", Items: items, Key: func(s string) string { return s }, Row: func(s string) ui.Row { return ui.Row{Name: s} },
			Detail: func(s string) element.Node { return component.Text("This is about " + s + ".") }})
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "things", Title: "Things", Letter: "t", Pages: []shell.Page{{ID: "things", Title: "Things", View: func(v shell.Visit) element.Node { return page(v) }}}}}})
	r.See("This is about first.")
	add()
	r.See("arrived")
	r.See("This is about first.")
}
