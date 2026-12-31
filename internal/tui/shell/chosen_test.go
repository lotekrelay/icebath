package shell_test

import (
	"context"
	"slices"
	"testing"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// grove is a page with a list of trees, which a test changes the way a server does. D cuts a tree after a question, Enter waters it.
type grove struct {
	r        *harness.Rig
	set      func([]string)
	mark     func(string) // The tree whose status is "ripe".
	open     func(key, name string)
	cut, wet []string
}

func plant(t *testing.T, size harness.Options, trees ...string) *grove {
	o := &grove{}
	view := component.View(func(c *state.Ctx) element.Node {
		items, set := state.UseState(c, trees)
		ripe, mark := state.UseState(c, "")
		o.set, o.mark, o.open = set, mark, state.Use(c, ui.Here).Open
		cut := link.Do(c, link.Act[string]{Name: "Cut it", Ask: func(tree string) *link.Question {
			return &link.Question{Title: "Cut the " + tree + "?", Text: "It is gone then.", Yes: "Cut"}
		}, Call: func(_ context.Context, _ link.Conn, tree string) (link.Outcome, error) {
			o.cut = append(o.cut, tree)
			return link.Did("The " + tree + " is cut."), nil
		}})
		return ui.Browse(ui.Browser[string]{Label: "Trees", Items: items, Key: func(s string) string { return s },
			Row: func(s string) ui.Row {
				if s == ripe {
					return ui.Row{Name: s, Status: "ripe"}
				}
				return ui.Row{Name: s}
			},
			Detail: func(s string) element.Node { return component.Text("About the " + s) },
			Commands: func(s string) []ui.Command {
				return []ui.Command{ui.Can("Water it", "", func() { o.wet = append(o.wet, s) }), ui.Do("Cut it", "d", cut, s)}
			}})
	})
	size.Places = []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}
	o.r = harness.Start(t, size)
	o.r.See("Trees")
	return o
}

// change gives the list other rows and waits until it shows the last of them.
func (o *grove) change(trees ...string) {
	o.r.T.Helper()
	o.r.Act(func() { o.set(trees) })
	o.r.See(trees[len(trees)-1])
}

func (o *grove) about(tree, when string) {
	o.r.T.Helper()
	if !o.r.Shows("About the " + tree) {
		o.r.T.Fatalf("%s the pane does not show the %s:\n%s", when, tree, o.r.Text())
	}
}

const left = "It is no longer in this list."

// TestTheChosenRowStays has rows arrive above the one that shows, and the list sorted anew, before and after the person chose a row.
func TestTheChosenRowStays(t *testing.T) {
	o := plant(t, harness.Options{}, "fig", "pear")
	o.about("fig", "At first")
	o.change("apple", "fig", "pear")
	o.about("fig", "After a row arrived above it")
	o.change("pear", "apple", "fig")
	o.about("fig", "After another order")
	o.r.Keys("enter")
	if !slices.Equal(o.wet, []string{"fig"}) {
		t.Fatalf("Enter watered %v.", o.wet)
	}
	o.r.Keys("up")
	o.about("apple", "After a move")
	o.change("lime", "pear", "plum", "apple", "fig")
	o.about("apple", "After more rows arrived above the row the person chose")
	o.change("lime", "apple")
	o.about("apple", "After the rows around it left")
}

// TestAQuestionIsAboutItsRow has a row arrive above the chosen one while the question about that one is open.
func TestAQuestionIsAboutItsRow(t *testing.T) {
	o := plant(t, harness.Options{}, "fig", "pear")
	o.r.Keys("d")
	o.r.See("Cut the fig?")
	o.r.Act(func() { o.set([]string{"apple", "fig", "pear"}) })
	o.r.See("apple")
	o.r.Keys("left", "enter")
	o.r.Until("the tree to be cut", func() bool { return len(o.cut) > 0 })
	if o.cut[0] != "fig" {
		t.Fatalf("The question about the fig cut the %s.", o.cut[0])
	}
	o.about("fig", "After the question")
}

// TestARowThatLeaves takes the chosen row away. No key works on another row until the person moves to one, and the arrows go on from its
// place.
func TestARowThatLeaves(t *testing.T) {
	for name, size := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o := plant(t, size, "apple", "fig", "pear", "plum")
			gone := func(keys string) {
				o.r.T.Helper()
				o.change("apple", "pear", "plum")
				o.r.See(left)
				o.r.Keys("d", "enter")
				if o.r.Shows("Cut the") || len(o.wet) > 0 || o.r.Shows("About the") {
					t.Fatalf("A key worked on another row, watered %v:\n%s", o.wet, o.r.Text())
				}
				o.r.Keys(keys)
				o.r.Gone(left)
				o.r.Keys("d")
			}
			o.r.Keys("down")
			gone("down")
			o.r.See("Cut the pear?")
			o.r.Keys("esc")
			o.r.Gone("Cut the pear?")
			o.change("apple", "fig", "pear", "plum")
			o.r.Keys("up")
			gone("up")
			o.r.See("Cut the apple?")
		})
	}
}

// TestAButtonOfARowThatLeaves has the keyboard on a button beside the list as its row leaves, with and without a dialog over the page. The
// list gets it.
func TestAButtonOfARowThatLeaves(t *testing.T) {
	o := plant(t, harness.Options{}, "apple", "fig", "pear")
	o.r.TabTo("button", "Cut it")
	o.change("fig", "pear")
	o.r.See(left)
	o.r.Until("the list to have the keyboard", func() bool { return o.r.Focus() == "listbox Trees" })
	o.r.Keys("down")
	o.about("fig", "After a move")
	o.r.TabTo("button", "Cut it")
	o.r.Keys("enter")
	o.r.See("Cut the fig?")
	o.r.Act(func() { o.set([]string{"pear"}) })
	o.r.See(left)
	o.r.Keys("esc")
	o.r.Gone("Cut the fig?")
	o.r.Until("the list to have the keyboard after the dialog", func() bool { return o.r.Focus() == "listbox Trees" })
}

// TestAnotherListStartsAtItsFirstRow gives the list rows that share none with those before, as a page does whose person chose another scope.
func TestAnotherListStartsAtItsFirstRow(t *testing.T) {
	o := plant(t, harness.Options{}, "apple", "fig")
	o.r.Keys("down")
	o.about("fig", "After a move")
	o.change("oak", "elm")
	o.about("oak", "With another list")
	o.change("ash", "oak", "elm")
	o.about("oak", "After a row arrived in the other list")
}

// TestAFilterMovesTheChoice narrows the list around the chosen row and past it.
func TestAFilterMovesTheChoice(t *testing.T) {
	o := plant(t, harness.Options{}, "apple", "fig", "pear", "plum")
	o.r.Keys("down", "down", "/")
	o.about("pear", "Before the filter")
	o.r.Type("p")
	o.r.Gone("fig")
	o.about("pear", "While the filter holds it")
	o.r.Type("l")
	o.r.Until("the first row the filter found", func() bool { return o.r.Shows("About the apple") })
	o.r.Keys("ctrl+u")
	o.r.Until("the chosen row again", func() bool { return o.r.Shows("About the pear") })

	// A row the person chose earlier comes to match the filter while another one shows.
	o.r.Act(func() { o.mark("plum") })
	o.r.Type("ripe")
	o.r.Until("the ripe one", func() bool { return o.r.Shows("About the plum") })
	o.r.Act(func() { o.mark("pear") })
	o.r.See(left)
	o.r.Act(func() { o.mark("plum") })
	o.r.Until("the ripe one again", func() bool { return o.r.Shows("About the plum") })
}

// TestAnItemOpenedBesideItsList opens an item while its list shows in a wide window. It is the chosen one as soon as it is there, and the list
// has the keyboard, after a dialog too.
func TestAnItemOpenedBesideItsList(t *testing.T) {
	o := plant(t, harness.Options{}, "apple", "fig")
	inList := func(when string) {
		o.r.T.Helper()
		o.r.Until("the list to have the keyboard "+when, func() bool { return o.r.Focus() == "listbox Trees" })
	}
	o.r.Act(func() { o.open("fig", "fig") })
	o.r.See("About the fig")
	inList("after an item opened")
	o.r.Act(func() { o.open("plum", "plum") })
	o.about("fig", "Before the item is in the list")
	o.change("apple", "fig", "plum")
	o.r.See("About the plum")
	inList("after an item arrived")

	o.r.Keys("d")
	o.r.See("Cut the plum?")
	o.r.Act(func() { o.open("apple", "apple") })
	o.r.Keys("esc")
	o.r.Gone("Cut the plum?")
	inList("after a dialog")
	o.about("apple", "After the dialog")
}
