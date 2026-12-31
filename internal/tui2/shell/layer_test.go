package shell_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/utility"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// letters are the keys the page of these tests binds, each to a command that says it ran.
var letters = []string{"y", "d", "o", "x", "shift+r", "space", "alt+x"}

// yard is a page with a command on every letter and what the tests open over it. ran has what ran, in order.
type yard struct {
	ran              []string
	open, over, menu func(bool)
	ready            func(bool) // Turns the commands of the dialog on.
	lose             func(bool) // Takes the dialog's buttons away.
	quit             int        // How often the page was asked to stop something.
}

// did returns what ran since the last call.
func (y *yard) did() string {
	ran := strings.Join(y.ran, " ")
	y.ran = nil
	return ran
}

func (y *yard) say(what string) func() { return func() { y.ran = append(y.ran, what) } }

func (y *yard) place() shell.Place {
	// asks is the dialog. Its y is off until ready says so, and its d is under another dialog when over is open.
	asks := component.View(func(c *state.Ctx) element.Node {
		ready, setReady := state.UseState(c, false)
		over, setOver := state.UseState(c, false)
		lost, setLost := state.UseState(c, false)
		y.ready, y.over, y.lose = setReady, setOver, setLost
		allow := ui.Can("Allow everything", "y", y.say("dialog:y"))
		allow.Disabled = !ready
		more := ui.Can("Details", "d", y.say("dialog:d"))
		ui.UseCommands(c, allow, more)
		var second, buttons element.Node
		if over {
			second = ui.Dialog(component.DialogProps{Title: "Really?", Open: state.Bind(true, setOver)}, element.New(func(c *state.Ctx, _ struct{}) element.Node {
				sure := ui.Can("Sure", "s", y.say("second:s"))
				ui.UseCommands(c, sure)
				return ui.Buttons(false, sure)
			}, struct{}{}))
		}
		if !lost {
			buttons = ui.Buttons(false, ui.Can("Read on", "", y.say("dialog:read")), more, allow)
		}
		return component.Col(component.Props{Gap: 1}, component.Text("Read them first"), buttons, second)
	})
	view := component.View(func(c *state.Ctx) element.Node {
		open, setOpen := state.UseState(c, false)
		pick, setPick := state.UseState(c, "")
		y.open = setOpen
		commands := make([]ui.Command, len(letters))
		for i, key := range letters {
			commands[i] = ui.Can("Page "+key, key, y.say("page:"+key))
			commands[i].Global = strings.HasPrefix(key, "alt+")
		}
		ui.UseCommands(c, commands...)
		shell.UseInterrupt(c, func(by shell.Interrupt) bool { y.quit++; return true })
		var dialog element.Node
		if open {
			dialog = ui.Dialog(component.DialogProps{Title: "Let everything run?", Open: state.Bind(true, setOpen)}, asks())
		}
		choices := component.Choices[string]{Options: []component.Choice[string]{{Item: component.Item{Label: "Pear"}, Value: "pear"}, {Item: component.Item{Label: "Yew"}, Value: "yew"}}}
		searched := choices
		searched.Filter = component.Filter{Show: true}
		return component.Col(component.Props{Gap: 1}, component.Text("The yard, "+pick),
			ui.Select(component.SelectProps[string]{Field: component.Field[string]{Props: component.Props{Label: "Tree"}, Value: state.Bind(pick, setPick)}, Choices: choices}),
			ui.Select(component.SelectProps[string]{Field: component.Field[string]{Props: component.Props{Label: "Any tree"}, Value: state.Bind(pick, setPick)}, Choices: searched}), dialog)
	})
	return shell.Place{ID: "yard", Title: "Yard", Letter: "y", Pages: []shell.Page{page("yard", "Yard", plain(view)), page("shed", "Shed", func(shell.Visit) element.Node { return component.Text("The shed") })},
		Commands: func(*state.Ctx, shell.Nav) []component.Command {
			return []component.Command{{Label: "Dig", Keys: []string{"alt+g"}, Global: true, Run: y.say("place:alt+g")}}
		}}
}

func fence(t *testing.T, o harness.Options) (*harness.Rig, *yard) {
	y := &yard{}
	o.Places = append([]shell.Place{y.place()}, o.Places...)
	r := harness.Start(t, o)
	r.See("The yard")
	return r, y
}

// nothing fails the test when a key of the page or its place ran anything while what stands over it is open.
func (y *yard) nothing(t *testing.T, r *harness.Rig, when string) {
	t.Helper()
	for _, key := range append(slices.Clone(letters), "alt+g") {
		if key == "space" { // It presses a button that has the focus.
			continue
		}
		r.Keys(key)
		if ran := y.did(); ran != "" && !strings.HasPrefix(ran, "dialog:d") {
			t.Errorf("%s, %s ran %q.\n%s", when, key, ran, r.Text())
		}
	}
}

// all fails the test unless every key of the page works.
func (y *yard) all(t *testing.T, r *harness.Rig, when string) {
	t.Helper()
	r.Root().Read(app.ActiveElement).Blur()
	y.did()
	for _, key := range letters {
		r.Keys(key)
		if ran := y.did(); ran != "page:"+key {
			t.Errorf("%s, %s ran %q and not the page's command.", when, key, ran)
		}
	}
	r.Keys("alt+g")
	if ran := y.did(); ran != "place:alt+g" {
		t.Errorf("%s, alt+g ran %q and not the place's command.", when, ran)
	}
}

// TestAKeyThatIsOffStaysInTheDialog is the dialog of Hooks that keeps y off until everything was read, over a page whose y allows the row
// behind it.
func TestAKeyThatIsOffStaysInTheDialog(t *testing.T) {
	r, y := fence(t, harness.Options{Size: harness.Small})
	y.all(t, r, "Before the dialog")
	r.Act(func() { y.open(true) })
	r.See("Read them first")
	r.Keys("y")
	if ran := y.did(); ran != "" {
		t.Fatalf("The key that is off in the dialog ran %q.", ran)
	}
	r.Act(func() { y.ready(true) })
	r.Keys("y")
	if ran := y.did(); ran != "dialog:y" {
		t.Fatalf("The dialog's own key ran %q.", ran)
	}
	r.Keys("esc")
	r.Gone("Read them first")
	y.all(t, r, "Once the dialog closed")
}

// TestOnlyTheTopWorks presses every key of the page with the focus on a button of a dialog, with the focus nowhere, and with a second dialog
// over the first.
func TestOnlyTheTopWorks(t *testing.T) {
	r, y := fence(t, harness.Options{})
	r.Act(func() { y.open(true) })
	r.See("Read them first")
	r.TabTo("button", "Read on")
	y.nothing(t, r, "With a button in the dialog focused")
	r.Keys("d")
	if ran := y.did(); ran != "dialog:d" {
		t.Errorf("The dialog's d ran %q.", ran)
	}

	r.Root().Read(app.ActiveElement).Blur()
	r.Advance(50 * time.Millisecond)
	if at := r.Focus(); at != "nothing" {
		t.Fatalf("The focus is on %s, so this proves nothing.", at)
	}
	y.nothing(t, r, "With the focus nowhere")
	r.Keys("d")
	if ran := y.did(); ran != "dialog:d" {
		t.Errorf("With the focus nowhere the dialog's d ran %q.", ran)
	}

	r.Act(func() { y.over(true); y.ready(true) })
	r.See("Really?")
	for _, key := range append(slices.Clone(letters), "alt+g") {
		if key != "space" {
			r.Keys(key)
		}
	}
	if ran := y.did(); ran != "" {
		t.Errorf("Under a second dialog %q ran.", ran)
	}
	r.Keys("s")
	if ran := y.did(); ran != "second:s" {
		t.Errorf("The dialog on top ran %q.", ran)
	}
	r.Keys("esc")
	r.Gone("Really?")
	r.Keys("y")
	if ran := y.did(); ran != "dialog:y" {
		t.Errorf("Back in the first dialog y ran %q.", ran)
	}
	r.Keys("esc")
	r.Gone("Read them first")
	y.all(t, r, "Once both closed")
}

// TestEscWithoutAFocus closes the dialog and leaves the page where it is.
func TestEscWithoutAFocus(t *testing.T) {
	r, y := fence(t, harness.Options{})
	r.Go("Shed")
	r.See("The shed")
	r.Go("Yard")
	r.See("The yard")
	r.Act(func() { y.open(true) })
	r.See("Read them first")
	r.Root().Read(app.ActiveElement).Blur()
	r.Keys("ctrl+c")
	r.See("Quit icebath?")
	if y.quit != 0 {
		t.Error("Ctrl+C stopped something behind the dialog.")
	}
	r.Keys("n")
	r.Gone("Quit icebath?")
	r.Root().Read(app.ActiveElement).Blur()
	r.Keys("esc")
	r.Gone("Read them first")
	r.See("The yard")
	r.Keys("ctrl+c")
	if y.quit != 1 {
		t.Error("Ctrl+C did not reach the page once the dialog closed.")
	}
	r.Keys("esc")
	r.See("The shed")
}

// TestAHeldKeyAnswersOnce holds the key that closes a dialog down. The page has the same key, and its command waits for a new press.
func TestAHeldKeyAnswersOnce(t *testing.T) {
	r, y := fence(t, harness.Options{})
	r.Act(func() { y.open(true) })
	r.See("Read them first")
	hold := func(repeat bool) {
		r.Dispatch(&event.KeyEvent{Key: event.KeyRune, Rune: 'd', Text: "d", Repeat: repeat})
		r.Advance(20 * time.Millisecond)
	}
	hold(false)
	if ran := y.did(); ran != "dialog:d" {
		t.Fatalf("The press ran %q.", ran)
	}
	r.Act(func() { y.open(false) })
	r.Gone("Read them first")
	hold(true)
	hold(true)
	if ran := y.did(); ran != "" {
		t.Fatalf("The key that is still down ran %q on the page.", ran)
	}
	hold(false)
	hold(true)
	if ran := y.did(); ran != "page:d page:d" {
		t.Fatalf("Pressed again it ran %q.", ran)
	}
}

// TestAMenuHoldsThePageBack opens a menu, and one with a search field, over the page.
func TestAMenuHoldsThePageBack(t *testing.T) {
	r, y := fence(t, harness.Options{})
	for _, label := range []string{"Tree", "Any tree"} {
		r.TabTo("combobox", label)
		y.did()
		r.Keys("down")
		r.See("Yew")
		for _, key := range []string{"alt+x", "alt+g", "shift+r", "o"} {
			r.Keys(key)
		}
		if ran := y.did(); ran != "" {
			t.Errorf("Behind the menu %s %q ran.", label, ran)
		}
		r.Keys("esc") // In the menu with a search field the first one clears what was typed.
		if label == "Any tree" {
			r.Keys("esc")
		}
		r.Until("the menu to close", func() bool { return !r.Shows("Yew") && !r.Shows("No matches") })
		if r.Focus() != "combobox "+label {
			r.TabTo("combobox", label)
		}
		r.Keys("alt+x")
		if ran := y.did(); ran != "page:alt+x" {
			t.Errorf("Once the menu %s closed alt+x ran %q.", label, ran)
		}
	}
	y.all(t, r, "Once both menus closed")
}

// TestTheWindowsOwnLayersHoldThePageBack opens each dialog of the window over the page and loses its focus.
func TestTheWindowsOwnLayersHoldThePageBack(t *testing.T) {
	r, y := fence(t, harness.Options{Size: harness.Small})
	for _, layer := range []struct{ key, shows string }{{"?", "Close or go back"}, {"alt+p", "Profile and server"}, {"ctrl+o", "Shed"}, {"alt+n", "Notifications"},
		{"alt+k", "This server has no web client."}, {"ctrl+k", "Places"}} {
		r.Root().Read(app.ActiveElement).Blur() // A menu takes ? as the start of a word.
		r.Keys(layer.key)
		r.See(layer.shows)
		if y.did(); layer.key != "ctrl+k" {
			r.Root().Read(app.ActiveElement).Blur()
		}
		y.nothing(t, r, "Behind "+layer.key)
		r.Keys("esc")
		if layer.key == "ctrl+k" { // The first Esc clears what the letters typed.
			r.Keys("esc")
		}
		r.Gone(layer.shows)
		y.all(t, r, "After "+layer.key)
	}
	r.Act(func() {
		link.Once(r.Link, link.Act[string]{Name: "Burn it", Ask: func(string) *link.Question {
			return &link.Question{Title: "Burn the yard?", Text: "It is gone then.", Yes: "Burn"}
		},
			Call: func(context.Context, link.Conn, string) (link.Outcome, error) {
				y.say("burned")()
				return link.Outcome{}, nil
			}}, "")
	})
	r.See("Burn the yard?")
	r.Root().Read(app.ActiveElement).Blur()
	y.nothing(t, r, "Behind a question")
	r.Keys("esc")
	r.Gone("Burn the yard?")
	y.all(t, r, "After the question")
}

// TestHelpAndSearchShowWhatWorks opens both over the page and over a dialog. Each lists the commands of what is under it, and the search
// runs one of them once it closed.
func TestHelpAndSearchShowWhatWorks(t *testing.T) {
	r, y := fence(t, harness.Options{})
	r.Keys("?")
	r.See("Page shift+r")
	r.Keys("esc")
	r.Gone("Page shift+r")
	r.Keys("ctrl+k")
	r.Type("page shift")
	r.See("Page shift+r")
	r.Keys("enter")
	if ran := y.did(); ran != "page:shift+r" {
		t.Fatalf("The search ran %q.", ran)
	}

	r.Act(func() { y.open(true) })
	r.See("Read them first")
	r.Keys("?")
	r.See("Close or go back")
	if !r.Shows("Allow everything") || !r.Shows("Details") || r.Shows("Page shift+r") || r.Shows("Dig") {
		t.Fatal("Help over a dialog does not list what works there:\n", r.Text())
	}
	r.Keys("esc")
	r.Gone("Close or go back")
	r.See("Read them first")
	r.Keys("ctrl+k")
	r.Type("details")
	r.Until("the command", func() bool { return strings.Count(r.Text(), "Details") > 1 || r.Shows("This page") })
	r.Keys("enter")
	r.Until("the dialog's command", func() bool { return len(y.ran) > 0 })
	if ran := y.did(); ran != "dialog:d" {
		t.Fatalf("The search over the dialog ran %q.", ran)
	}
}

// TestARequestHoldsThePageBack opens an approval over a page whose y allows something else.
func TestARequestHoldsThePageBack(t *testing.T) {
	model := harness.NewModel(t)
	model.On("RISK", harness.Say{Tool: "terminal", Args: map[string]any{"command": "rm -rf /tmp/icebath-harness-nothing-here"}}, harness.Say{Text: "It is done."})
	r, y := fence(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	ctx := brief(t)
	own := r.Link.Client().Conn()
	made, err := sessionsv1connect.NewSessionServiceClient(own).Create(ctx, &sessionsv1.CreateRequest{Title: "Risky chat", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentv1connect.NewAgentServiceClient(own).Send(ctx, &agentv1.SendRequest{SessionId: made.GetSession().GetId(), Text: "RISK", RequestId: "one"}); err != nil {
		t.Fatal(err)
	}
	r.See("1 waiting")
	r.Keys("alt+r")
	r.See("rm -rf")
	r.Root().Read(app.ActiveElement).Blur()
	for _, key := range []string{"d", "o", "x", "shift+r", "alt+x", "alt+g"} { // y, s, a and n answer the request.
		r.Keys(key)
	}
	if ran := y.did(); ran != "" {
		t.Fatalf("Behind the request %q ran.", ran)
	}
	r.Keys("n")
	r.Gone("1 waiting")
	r.Gone("rm -rf")
	if ran := y.did(); ran != "" {
		t.Fatalf("The answer ran %q on the page.", ran)
	}
	y.all(t, r, "Once the request was answered")
}

// TestASheetHoldsThePageBack opens what an action needs first.
func TestASheetHoldsThePageBack(t *testing.T) {
	sheet := shell.Place{ID: "keys", Title: "Keys", Letter: "k", Pages: []shell.Page{page("keyring", "Keyring", func(shell.Visit) element.Node { return component.Text("Keys") })},
		Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: func(link.Wanted, func(bool)) element.Node { return component.Text("Sign in here") }}}
	r, y := fence(t, harness.Options{Places: []shell.Place{sheet}})
	r.Act(func() {
		link.Once(r.Link, link.Act[string]{Name: "Ask", Call: func(context.Context, link.Conn, string) (link.Outcome, error) {
			return link.Outcome{Tone: link.Broke, Said: "Sign in first.", Need: link.NeedSignIn}, nil
		}}, "")
	})
	r.See("Sign in here")
	y.nothing(t, r, "Behind the sheet")
	r.Keys("esc")
	r.Gone("Sign in here")
	y.all(t, r, "Once the sheet closed")
}

// TestAListBehindADialogWithoutTheFocus has the list of a page appear while the dialog over it is open and has lost the focus. The dialog stays
// on top, no notice comes over it, and the list has the keyboard once it closed.
func TestAListBehindADialogWithoutTheFocus(t *testing.T) {
	var open, load func(bool)
	view := component.View(func(c *state.Ctx) element.Node {
		shows, setShows := state.UseState(c, false)
		loaded, setLoaded := state.UseState(c, false)
		open, load = setShows, setLoaded
		var list, dialog element.Node = component.Text("Loading"), nil
		if loaded {
			list = ui.Browse(ui.Browser[string]{Label: "Fruit", Items: []string{"Apple", "Pear"}, Key: func(s string) string { return s },
				Row: func(s string) ui.Row { return ui.Row{Name: s} }, Detail: func(s string) element.Node { return component.Text("About " + s) }})
		}
		if shows {
			dialog = ui.Dialog(component.DialogProps{Title: "Which one?", Open: state.Bind(true, setShows)}, ui.Button(ui.Can("This one", "", func() {}), false))
		}
		return component.Col(component.Props{Style: ui.Fill}, list, dialog)
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See("Loading")
	r.Act(func() { open(true) })
	r.See("Which one?")
	r.Root().Read(app.ActiveElement).Blur()
	r.Act(func() { load(true) })
	r.See("Apple")
	r.Act(func() { r.Link.Tell(link.Notice{Title: "News from the yard"}) })
	r.Advance(time.Second)
	if r.Shows("News from the yard") || !r.Shows("Which one?") {
		t.Fatal("A notice covers the dialog:\n", r.Text())
	}
	r.Keys("esc")
	r.Gone("Which one?")
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Fruit" })
	r.See("News from the yard")
}

// TestAPopoverHoldsThePageBack opens one that takes the keyboard, and one that only stands beside what the person goes on with.
func TestAPopoverHoldsThePageBack(t *testing.T) {
	for name, beside := range map[string]bool{"over": false, "beside": true} {
		t.Run(name, func(t *testing.T) {
			ran := ""
			inner := component.View(func(c *state.Ctx) element.Node {
				k := ui.Can("Take it", "t", func() { ran += "inner" })
				ui.UseCommands(c, k)
				return ui.Button(k, false)
			})
			var show func(bool)
			view := component.View(func(c *state.Ctx) element.Node {
				open, set := state.UseState(c, false)
				show = set
				ui.UseCommands(c, ui.Can("Remove", "d", func() { ran += "page" }))
				return ui.Popover(component.PopoverProps{Open: state.Bind(open, set), NonModal: beside, Content: component.Col(component.Props{}, component.Text("More about it"), inner())}, component.Text("The page"))
			})
			r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
			r.Act(func() { show(true) })
			r.See("More about it")
			r.Keys("d")
			if want := map[bool]string{false: "", true: "page"}[beside]; ran != want {
				t.Errorf("Beside the page %v: d ran %q, not %q.", beside, ran, want)
			}
			ran = ""
			r.Keys("t") // A list takes k.
			if ran != "inner" {
				t.Errorf("Beside the page %v: the popover's own key ran %q.", beside, ran)
			}
			r.Keys("esc")
			r.Gone("More about it")
			ran = ""
			r.Keys("d")
			if ran != "page" {
				t.Errorf("Beside the page %v: once it closed d ran %q.", beside, ran)
			}
		})
	}
}

// TestAKeyThatIsOffDoesNotReachTheWindow has a dialog use a key of the window. While the dialog's command is off the key does nothing, and help
// does not open over the dialog.
func TestAKeyThatIsOffDoesNotReachTheWindow(t *testing.T) {
	ran := 0
	var ready func(bool)
	body := component.View(func(c *state.Ctx) element.Node {
		on, set := state.UseState(c, false)
		ready = set
		k := ui.Can("Explain it", "?", func() { ran++ })
		k.Disabled = !on
		ui.UseCommands(c, k)
		return ui.Button(ui.Can("Leave it", "", func() {}), false)
	})
	var open func(bool)
	view := component.View(func(c *state.Ctx) element.Node {
		shows, set := state.UseState(c, false)
		open = set
		return component.Col(component.Props{}, component.Text("The page"), ui.Dialog(component.DialogProps{Title: "Which one?", Open: state.Bind(shows, set)}, body()))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See("The page")
	r.Act(func() { open(true) })
	r.See("Which one?")
	r.Keys("?")
	r.Advance(time.Second)
	if ran != 0 || r.Shows("Close or go back") {
		t.Fatalf("The key that is off ran %d times, or opened help:\n%s", ran, r.Text())
	}
	r.Act(func() { ready(true) })
	r.Keys("?")
	if ran != 1 || r.Shows("Close or go back") {
		t.Fatalf("The key of the dialog ran %d times, or opened help:\n%s", ran, r.Text())
	}
}

// TestAnotherCommandOfThePageHasTheKey puts two components with one key on a page. The one that is on answers, whichever came first.
func TestAnotherCommandOfThePageHasTheKey(t *testing.T) {
	for name, offFirst := range map[string]bool{"off first": true, "on first": false} {
		t.Run(name, func(t *testing.T) {
			ran := 0
			part := component.New(func(c *state.Ctx, on bool) element.Node {
				k := ui.Can("Go in", "alt+g", func() { ran++ })
				k.Global, k.Disabled = true, !on
				ui.UseCommands(c, k)
				return nil
			})
			r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", func(shell.Visit) element.Node {
				return component.Col(component.Props{}, component.Text("The page"), part(!offFirst), part(offFirst))
			})}}}})
			r.See("The page")
			r.Keys("alt+g")
			if ran != 1 {
				t.Errorf("With the one that is off first (%v), the key ran %d times.", offFirst, ran)
			}
			if n := len(slices.DeleteFunc(slices.Clone(r.Commands()), func(k component.Command) bool { return k.Label != "Go in" })); n != 2 {
				t.Errorf("The window lists %d of the two commands.", n)
			}
		})
	}
}

// TestAButtonThatWentLeavesTheDialogOnTop takes the focused button out of an open dialog.
func TestAButtonThatWentLeavesTheDialogOnTop(t *testing.T) {
	r, y := fence(t, harness.Options{})
	r.Act(func() { y.open(true) })
	r.See("Read them first")
	r.TabTo("button", "Read on")
	r.Act(func() { y.lose(true) })
	r.Until("the button to go", func() bool { return len(r.Find(utility.Query{Role: "button", Label: "Read on"})) == 0 })
	y.nothing(t, r, "With the focused button gone")
}
