package connection_test

import (
	"testing"

	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"

	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// looks runs a test at each size and in each light that pictures are taken in.
func looks(t *testing.T, run func(t *testing.T, o harness.Options, look string)) {
	for look, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(look, func(t *testing.T) { run(t, o, look) })
	}
}

// web returns the web client as the server has it now.
func web(t *testing.T, r *harness.Rig) *webappv1.GetResponse {
	t.Helper()
	got, err := webappv1connect.NewWebappServiceClient(r.Conn).Get(background(t), &webappv1.GetRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// signedIn waits until the server and the page have n browsers.
func signedIn(r *harness.Rig, n int) {
	r.T.Helper()
	r.Until("the browsers on the server", func() bool { return len(web(r.T, r).GetBrowsers()) == n })
	if n == 0 {
		r.See("No browser")
		return
	}
	r.Until("the browsers on the page", func() bool { return len(rows(r)) == n+1 })
}

// rows returns what the list holds: the web client and the browsers signed in.
func rows(r *harness.Rig) []*element.Host { return r.Find(utility.Query{Role: "option"}) }

// pick moves the cursor from the web client to the first browser. The list has the keyboard already.
func pick(r *harness.Rig) {
	r.T.Helper()
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Browsers" })
	r.Keys("home", "down")
}

// detail opens what the cursor is on, which a large window shows beside the list.
func detail(r *harness.Rig, look string) {
	r.T.Helper()
	if look == "small" {
		r.Keys("enter")
		r.Until("the page of the item", func() bool { return r.Focus() != "listbox Browsers" })
	}
}

// TestTheWebClientOfAnotherServer turns the web client of another server on, signs browsers in with its password and out again, and turns it
// off under a browser that is signed in.
func TestTheWebClientOfAnotherServer(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		o.Joins = true
		r, _ := start(t, o)
		r.See("An icebath server inside this program")
		address := harness.Other(t)
		r.Move(address)
		r.See("This window works there.")
		r.Keys("3")
		r.See("No browser")
		r.Shot("web-off-" + look)
		r.Keys("t")
		r.See("Turn the web client on?")
		r.See("server password")
		r.Shot("web-on-question-" + look)
		r.Keys("n")
		r.Gone("Turn the web client on?")
		if web(t, r).GetState() != webappv1.State_STATE_OFF {
			t.Fatal("It was turned on although the person said no.")
		}
		usable(r, "Turn on")
		r.Keys("t")
		r.See("Turn the web client on?")
		r.Keys("y")
		r.Until("the web client", func() bool { return web(t, r).GetState() == webappv1.State_STATE_ON })
		r.See("The web client is on")
		if look == "small" {
			detail(r, look)
			r.See("It stays on until it is turned off")
			r.Shot("web-on-detail-small")
			r.Keys("esc")
		} else {
			r.See("It stays on until it is turned off")
		}
		r.Shot("web-on-" + look)

		first := harness.Enter(t, address)
		if first.Refused != "" {
			t.Fatal("The server refused the browser: ", first.Refused)
		}
		signedIn(r, 1)
		pick(r)
		r.Shot("web-browser-" + look)
		detail(r, look)
		r.See("Signed in with the server password")
		r.See("never counts")
		r.Shot("web-password-" + look)
		r.Keys("o")
		r.See("Sign out Firefox on Linux?")
		r.Keys("n")
		r.Gone("Sign out Firefox on Linux?")
		if len(web(t, r).GetBrowsers()) != 1 {
			t.Fatal("The browser was signed out although the person said no.")
		}
		usable(r, "Sign out")
		r.Keys("o")
		r.See("Sign out Firefox on Linux?")
		r.Keys("y")
		signedIn(r, 0)
		r.See("1 browser is signed out.")

		harness.Enter(t, address)
		harness.Enter(t, address)
		signedIn(r, 2)
		usable(r, "Sign all out")
		for _, b := range web(t, r).GetBrowsers() {
			r.See("ID " + b.GetId()[:8]) // Both are Firefox and say the same of themselves.
		}
		r.Shot("web-browsers-" + look)
		r.Keys("shift+o")
		r.See("Sign every browser out?")
		r.Shot("web-out-question-" + look)
		r.Keys("n")
		r.Gone("Sign every browser out?")
		if n := len(web(t, r).GetBrowsers()); n != 2 {
			t.Fatalf("%d browsers are signed in although the person said no.", n)
		}
		usable(r, "Sign all out")
		r.Keys("shift+o")
		r.See("Sign every browser out?")
		r.Keys("y")
		signedIn(r, 0)
		r.See("2 browsers are signed out.")

		harness.Enter(t, address)
		signedIn(r, 1)
		usable(r, "Turn off")
		r.Keys("t")
		r.See("Turn the web client off?")
		r.See("Turning it off signs")
		r.Shot("web-off-question-" + look)
		r.Keys("y")
		r.Until("it to be off", func() bool { return web(t, r).GetState() == webappv1.State_STATE_OFF })
		signedIn(r, 0)
		r.Gone("Turn off")
		if late := harness.Enter(t, address); late.Refused != "off" || late.Browser != "" {
			t.Fatalf("A browser that comes after it was turned off gets %+v.", late)
		}
	})
}

// TestAStrayEnterSignsNobodyOut presses Enter on the row of a browser, and on what that opens, as a person does who expects to look at it.
func TestAStrayEnterSignsNobodyOut(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		o.Webapp = true
		r, _ := start(t, o)
		r.Keys("3")
		r.See("No browser")
		r.Keys("b")
		came := harness.Arrive(t, r.Opens(1))
		signedIn(r, 1)
		pick(r)
		r.Keys("enter")
		if look == "small" {
			r.See("Signed in with a link")
			r.Keys("enter")
		}
		r.See("Sign out Firefox on Linux?")
		r.Shot("web-enter-" + look)
		r.Keys("enter")
		r.Gone("Sign out Firefox on Linux?")
		usable(r, "Sign out")
		if left := web(t, r).GetBrowsers(); len(left) != 1 || left[0].GetId() != came.Browser {
			t.Fatalf("After Enter the browsers signed in are %v.", left)
		}
	})
}

// TestABrowserComesByALink opens the web client from the page. The link signs a browser of this computer in while the web client is on for
// the session, and the person then keeps it on.
func TestABrowserComesByALink(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		o.Webapp = true
		r, _ := start(t, o)
		r.Keys("3")
		r.See("No browser")
		r.Keys("b")
		came := harness.Arrive(t, r.Opens(1))
		if came.Refused != "" || came.Browser == "" {
			t.Fatal("The server refused the link: ", came.Refused)
		}
		if to := came.Brought.Get("to"); to != "connection" {
			t.Fatalf("The browser opens on %q.", to)
		}
		signedIn(r, 1)
		r.See("on for this session")
		r.Shot("web-session-" + look)
		pick(r)
		detail(r, look)
		r.See("Signed in with a link, on the server's")
		r.See("the client that")
		r.Shot("web-link-" + look)
		if by := web(t, r).GetBrowsers()[0].GetSignIn(); by != webappv1.SignIn_SIGN_IN_LINK {
			t.Fatal("The browser signed in with ", by)
		}
		usable(r, "Keep it on")
		r.Keys("s")
		r.See("Turn the web client on?")
		r.Keys("y")
		r.Until("it to stay on", func() bool { return web(t, r).GetState() == webappv1.State_STATE_ON })
		r.Gone("on for this session")
		if n := len(web(t, r).GetBrowsers()); n != 1 {
			t.Fatalf("Keeping it on left %d browsers signed in.", n)
		}
	})
}

// TestAnotherServerGivesNoLink opens the web client of a server the window reaches from elsewhere, which gives a link to nobody there.
func TestAnotherServerGivesNoLink(t *testing.T) {
	looks(t, func(t *testing.T, o harness.Options, look string) {
		o.Joins = true
		r, _ := start(t, o)
		r.See("An icebath server inside this program")
		r.Move(harness.Other(t))
		r.See("This window works there.")
		r.Keys("3")
		r.See("No browser")
		r.Keys("b")
		r.See("Only a client on the server's computer")
		r.Shot("web-refused-" + look)
		if web(t, r).GetState() != webappv1.State_STATE_OFF || len(harness.Opened(t)) > 0 {
			t.Fatal("A refused link turned the web client on or opened a browser.")
		}
		r.Keys("esc")
		r.Gone("Only a client on the server's computer")
	})
}
