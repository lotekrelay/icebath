package link_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// TestDoneReloadsWhatShows changes the language while an action runs, which reads everything anew. What the action does once it worked is
// that of the drawing on screen: the reload of the drawing it was started in would read something nobody looks at, and the page would keep the
// value from before the action.
func TestDoneReloadsWhatShows(t *testing.T) {
	var value atomic.Int32
	started, finish := make(chan struct{}), make(chan struct{})
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		read := link.Load(c, func(context.Context, link.Conn) (int32, error) { return value.Load(), nil })
		act := link.Do(c, link.Act[struct{}]{Name: "Change it", Done: func(struct{}, link.Outcome) { read.Reload() },
			Call: func(context.Context, link.Conn, struct{}) (link.Outcome, error) {
				close(started)
				<-finish
				value.Store(1)
				return link.Outcome{}, nil
			}})
		ui.UseCommands(c, ui.Do("Change it", "x", act, struct{}{}))
		return ui.Show(read, func(n int32) element.Node { return component.Text(fmt.Sprintf("value %d", n)) })
	}))
	r.Until("the first language", func() bool { return r.Link.Here().Language != "" })
	r.See("value 0")
	r.Keys("x")
	r.Until("the action to run", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	speaks(r, "de")
	r.See("value 0")
	close(finish)
	r.See("value 1")
}

// TestDoneOfATaskReloadsWhatShows changes a key of what the page reads while long work runs.
func TestDoneOfATaskReloadsWhatShows(t *testing.T) {
	var value atomic.Int32
	var pick func(string)
	started, finish := make(chan struct{}), make(chan struct{})
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		of, set := state.UseState(c, "pears")
		pick = set
		read := link.Load(c, func(context.Context, link.Conn) (string, error) { return fmt.Sprintf("%s %d", of, value.Load()), nil }, of)
		job := link.Task(c, link.Job[struct{}, int]{Name: "Count them", Done: func(struct{}, link.Outcome) { read.Reload() },
			Run: func(context.Context, *icebath.Client, struct{}, func(int)) (link.Outcome, error) {
				close(started)
				<-finish
				value.Store(7)
				return link.Outcome{}, nil
			}})
		ui.UseCommands(c, ui.Do("Count them", "x", job, struct{}{}))
		return ui.Show(read, func(said string) element.Node { return component.Text(said) })
	}))
	r.See("pears 0")
	r.Keys("x")
	<-started
	r.Act(func() { pick("plums") })
	r.See("plums 0")
	close(finish)
	r.See("plums 7")
}

// TestATryAfterASignInDoesWhatWasAsked has an action wait for a sign-in while the page goes on to something else. Tried again it does what
// the person asked for, and what it does once it worked is of the page as it is by then.
func TestATryAfterASignInDoesWhatWasAsked(t *testing.T) {
	var pick func(string)
	var did, after []string
	needs := true
	view := component.View(func(c *state.Ctx) element.Node {
		of, set := state.UseState(c, "pears")
		pick = set
		act := link.Do(c, link.Act[struct{}]{Name: "Eat them", Done: func(struct{}, link.Outcome) { after = append(after, of) },
			Call: func(context.Context, link.Conn, struct{}) (link.Outcome, error) {
				did = append(did, of)
				if needs {
					needs = false
					return link.Outcome{Tone: link.Broke, Said: "Sign in first.", Need: link.NeedSignIn}, nil
				}
				return link.Did("They are eaten."), nil
			}})
		ui.UseCommands(c, ui.Do("Eat them", "x", act, struct{}{}))
		return component.Text("The " + of)
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return view() }}},
		Sheets: map[link.Need]shell.Sheet{link.NeedSignIn: func(_ link.Wanted, done func(bool)) element.Node {
			return ui.Button(ui.Can("I signed in", "", func() { done(true) }), true)
		}}}}})
	r.Keys("x")
	r.See("I signed in")
	r.Act(func() { pick("plums") })
	r.See("The plums")
	r.TabTo("button", "I signed in")
	r.Keys("enter")
	r.See("They are eaten.")
	r.Until("what comes after", func() bool { return len(after) > 0 })
	if fmt.Sprint(did, after) != "[pears pears] [plums]" {
		t.Fatalf("It did %v, and after that %v.", did, after)
	}
}
