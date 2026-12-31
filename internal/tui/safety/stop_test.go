package safety_test

import (
	"strings"
	"testing"
	"time"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/safety"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// TestTheStopOpensOverEverything presses its key on a page, with a dialog of the page open, and with a question open over that. What was open is
// there again once the stop is put away, and nothing was paused.
func TestTheStopOpensOverEverything(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { set(t, conn, "approvals.mode", "manual") }})
	over := func(what, shows string) {
		t.Helper()
		r.See(shows)
		r.Keys("alt+.")
		r.See("Pause now")
		if at := r.Focus(); at != "button Pause now" {
			t.Fatalf("Over %s the keyboard is on %s.", what, at)
		}
		r.Keys("esc")
		r.Gone("Pause now")
		r.See(shows)
	}
	over("the page", "Nothing waits for you")
	tab(r, "2", "Profile default")
	r.Keys("m")
	over("a dialog", "Who asks in this profile")
	r.Keys("up", "up")
	r.TabTo("button", "Use this")
	r.Keys("enter")
	over("a question", "act without asking you in this profile?")
	settle(r)
	if paused(t, r).GetHolding() != nil || rules(t, r, "").GetEffectiveMode() != "manual" {
		t.Fatal("Something was paused or changed.")
	}
}

// TestTheStopBelongsToTheProfileItOpenedIn moves the window to another profile while the stop is open. It closes, says why, and pauses nothing.
func TestTheStopBelongsToTheProfileItOpenedIn(t *testing.T) {
	// Only a client that joins its server can move to another profile, and it has no server before the window opens.
	r := start(t, harness.Options{Joins: true})
	if _, err := profilev1connect.NewProfileServiceClient(r.Conn).Create(background(t), &profilev1.CreateRequest{Name: "work"}); err != nil {
		t.Fatal(err)
	}
	r.See("Not paused")
	r.Keys("alt+.")
	r.See("The profile default")
	if err := r.Link.Switch(background(t), "work"); err != nil {
		t.Fatal(err)
	}
	r.Gone("Pause now")
	r.See("The emergency stop closed")
	r.Shot("stop-moved")
	if stops := paused(t, r).GetStops(); len(stops) > 0 {
		t.Fatalf("The move paused %v.", stops)
	}
	r.Keys("alt+.")
	r.See("The profile work")
	r.TabTo("radiogroup", "What to pause")
	r.Keys("down")
	r.TabTo("button", "Pause now")
	r.Keys("enter")
	r.Until("the stop of that profile alone", func() bool {
		stops := paused(t, r).GetStops()
		return len(stops) == 1 && stops[0].GetProfile() == "work"
	})
}

// TestEscThenADotIsNoStop feeds the window what a plain terminal sends. Esc and a dot that come apart are two keys: the Esc leaves the filter as
// Esc does, and nothing opens. The same two bytes together are the key of the emergency stop.
func TestEscThenADotIsNoStop(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { set(t, conn, "approvals.deny", `["npm publish*"]`) }})
	registry, err := shell.New(safety.Place())
	if err != nil {
		t.Fatal(err)
	}
	r.Unmount()
	live := utility.Run(t, shell.Root(r.Link, registry), &utility.Options{Options: app.Options{Size: harness.Wide}})
	screen := func() string {
		b := live.Screen()
		var out strings.Builder
		for y := range b.H {
			out.WriteString(b.Row(y) + "\n")
		}
		return out.String()
	}
	see := func(text string) {
		t.Helper()
		live.WaitFor(func() bool { return strings.Contains(screen(), text) }, time.Minute)
	}
	see("Nothing waits for you")
	live.Input("3")
	see("npm publish*")
	time.Sleep(300 * time.Millisecond)
	live.Input("/")
	time.Sleep(300 * time.Millisecond)
	live.Input("npm")
	see("1 match")
	live.Input("\x1b")
	time.Sleep(300 * time.Millisecond)
	live.Input(".")
	time.Sleep(300 * time.Millisecond)
	field := func() string {
		for _, line := range strings.Split(screen(), "\n") {
			if _, after, found := strings.Cut(line, "⌕"); found {
				return strings.TrimSpace(after)
			}
		}
		return ""
	}
	// An Esc of its own leaves the filter and empties it. Taken with the dot for one key it would have left the filter as it was.
	if strings.HasPrefix(field(), "npm") {
		t.Fatalf("The Esc did not leave the filter, which holds %q:\n%s", field(), screen())
	}
	if strings.Contains(screen(), "Pause now") {
		t.Fatalf("A dot after Esc opened the emergency stop:\n%s", screen())
	}
	live.Input("\x1b.")
	see("Pause now")
	live.Input("\x1b")
	live.WaitFor(func() bool { return !strings.Contains(screen(), "Pause now") }, time.Minute)
	if paused(t, r).GetHolding() != nil {
		t.Fatal("Something was paused.")
	}
}
