package shell_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// conversation is a page with a draft and a session, which says so to the browser.
var conversation = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	draft, set := state.UseState(c, "")
	session, follow := state.UseState(c, "")
	field := state.UseRef(c, component.TextHandle{})
	ui.UseArrival(c, func() ui.Target { return field.Current })
	shell.UseVisit(c, v, func(v shell.Visit) { follow(v.Session) })
	shell.UseCarry(c, func() shell.Carry {
		return shell.Carry{Session: session, Draft: draft, More: map[string]string{"panel": "usage", "to": "nowhere", "ticket": "forged"}}
	})
	return component.Col(component.Props{Gap: 1}, component.Text("Shows "+session), component.TextArea(component.TextAreaProps{
		TextField: component.TextField{Ref: field, Field: component.Field[string]{Props: component.Props{Label: "Message"}, Value: state.Bind(draft, set)}}}))
})

// limited is a page that leaves something to the browser.
var limited = component.View(func(c *state.Ctx) element.Node {
	return component.Col(component.Props{Gap: 1}, component.Text("The settings a task needs"), ui.InBrowser("All settings", "w", "options", "general.timezone"))
})

// twins are the pages of these tests. The conversation takes no slash commands, so the window answers those itself.
func twins() []shell.Place {
	all := places()
	chat := page("chat", "Chat", func(v shell.Visit) element.Node { return conversation(v) })
	return []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{chat}}, all[1],
		{ID: "limits", Title: "Limits", Letter: "l", Pages: []shell.Page{page("limited", "Limited", plain(limited))}}}
}

func door(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = twins()
	return harness.Start(t, o)
}

// looks runs a test in the smallest window, and in three sizes and both themes when pictures are saved.
func looks(t *testing.T, name string, test func(t *testing.T, o harness.Options, picture string)) {
	for _, look := range []struct {
		name string
		at   harness.Options
	}{{"80-dark", harness.Options{Size: harness.Small}}, {"80-light", harness.Options{Size: harness.Small, Light: true}},
		{"120-dark", harness.Options{Size: style.Size{W: 120, H: 40}}}, {"120-light", harness.Options{Size: style.Size{W: 120, H: 40}, Light: true}},
		{"144-dark", harness.Options{}}, {"144-light", harness.Options{Light: true}}} {
		if look.name == "80-dark" || os.Getenv("ICEBATH_SHOTS") != "" {
			t.Run(look.name, func(t *testing.T) { test(t, look.at, name+"-"+look.name) })
		}
	}
}

func brief(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// web reads the state of the web client from the server.
func web(t *testing.T, conn link.Conn) *webappv1.GetResponse {
	t.Helper()
	got, err := webappv1connect.NewWebappServiceClient(conn).Get(brief(t), &webappv1.GetRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// brings fails the test when a link does not bring exactly the values in want beside the name of this computer.
func brings(t *testing.T, got url.Values, want map[string]string) {
	t.Helper()
	computer, _ := os.Hostname()
	want["terminal"] = computer
	for name, value := range want {
		if got.Get(name) != value {
			t.Errorf("The link brings %s = %q, not %q.", name, got.Get(name), value)
		}
	}
	for name := range got {
		if _, wanted := want[name]; !wanted {
			t.Errorf("The link brings %s = %q too.", name, got.Get(name))
		}
	}
}

// palette runs a command by its name.
func palette(r *harness.Rig, name string) {
	r.T.Helper()
	r.Keys("ctrl+k")
	r.Type(name)
	r.Until("the command "+name, func() bool { return strings.Count(r.Text(), name) > 1 })
	r.Keys("enter")
}

// TestTheBrowserCarriesOn goes the whole way by keyboard: from a half-written message to a browser that is signed in on the same conversation
// with the same words, and out again.
func TestTheBrowserCarriesOn(t *testing.T) {
	looks(t, "3-signed-in", func(t *testing.T, o harness.Options, picture string) {
		o.Webapp = true
		r := door(t, o)
		if before := web(t, r.Conn); before.GetState() != webappv1.State_STATE_OFF || !before.GetAvailable() {
			t.Fatalf("The web client is not off at the start: %v", before)
		}
		r.Type("How thick & old is\nthe ice? 100% größer")
		r.See("the ice?")
		r.Shot(strings.Replace(picture, "3-signed-in", "1-header", 1))
		r.Keys("alt+k")
		address := r.Opens(1)
		if !strings.Contains(address, "/webapp/launch#ticket=") {
			t.Fatalf("The window opened %s.", address)
		}
		if at := r.Focus(); at != "textbox Message" {
			t.Fatalf("The field should keep the focus, not %s.", at)
		}
		if web(t, r.Conn).GetState() != webappv1.State_STATE_SESSION {
			t.Fatal("The web client is not on for the session.")
		}
		r.Shot(strings.Replace(picture, "3-signed-in", "2-opens", 1))
		came := harness.Arrive(t, address)
		if came.Refused != "" || came.Browser == "" || came.Profile != "default" {
			t.Fatalf("The browser was not signed in: %+v", came)
		}
		brings(t, came.Brought, map[string]string{"to": "chat", "profile": "default", "draft": "How thick & old is\nthe ice? 100% größer", "panel": "usage"})
		if again := harness.Arrive(t, address); again.Refused != "invalid_ticket" {
			t.Fatalf("The link signed a second browser in: %+v", again)
		}
		r.See("1 browser")
		if now := web(t, r.Conn).GetBrowsers(); len(now) != 1 || now[0].GetId() != came.Browser || now[0].GetSignIn() != webappv1.SignIn_SIGN_IN_LINK {
			t.Fatalf("The server lists %v.", now)
		}

		palette(r, "Browsers signed in")
		r.See("Firefox on Linux")
		r.See("This window opened it.")
		r.Shot(picture)
		r.Keys("a")
		r.See("Sign every browser out?")
		r.Keys("n")
		r.Gone("Sign every browser out?")
		if len(web(t, r.Conn).GetBrowsers()) != 1 {
			t.Fatal("It was signed out although the person said no.")
		}
		r.Keys("s")
		r.See("Sign out Firefox on Linux?")
		r.Shot(strings.Replace(picture, "3-signed-in", "4-sign-out", 1))
		r.Keys("n")
		r.Gone("Sign out Firefox on Linux?")
		if len(web(t, r.Conn).GetBrowsers()) != 1 {
			t.Fatal("It was signed out although the person said no.")
		}
		r.Keys("s")
		r.See("Sign out Firefox on Linux?")
		r.Keys("y")
		r.See("No browser is signed in")
		r.Shot(strings.Replace(picture, "3-signed-in", "5-signed-out", 1))
		if now := web(t, r.Conn).GetBrowsers(); len(now) != 0 {
			t.Fatalf("The server still lists %v.", now)
		}
		r.Keys("esc")
		r.Gone("No browser is signed in")
		r.Gone("1 browser")
	})
}

// TestAltBStaysWithTheField moves the caret one word back in the middle of a line, which opens nothing. The key of the browser opens it from
// the same field, with the draft as it stands.
func TestAltBStaysWithTheField(t *testing.T) {
	r := door(t, harness.Options{Webapp: true})
	r.See("Open in browser ↗")
	r.Type("cold clear water")
	r.Keys("left", "left", "left", "left", "left", "alt+b")
	r.Type("very ")
	r.See("cold very clear water")
	r.Advance(time.Second)
	if got := harness.Opened(t); len(got) != 0 || r.Focus() != "textbox Message" || web(t, r.Conn).GetState() != webappv1.State_STATE_OFF {
		t.Fatalf("Alt+B opened %q and left the focus on %s.\n%s", got, r.Focus(), r.Text())
	}
	r.Keys("alt+k")
	brings(t, harness.Arrive(t, r.Opens(1)).Brought, map[string]string{"to": "chat", "draft": "cold very clear water", "panel": "usage", "profile": "default"})
	if r.Focus() != "textbox Message" || !r.Shows("cold very clear water") {
		t.Fatalf("The draft or the focus is gone:\n%s", r.Text())
	}
	r.Keys("ctrl+k")
	r.Type("open in browser")
	r.See("Alt K")
}

// TestTheBrowserOpensOnWhatShows opens it from pages that say nothing about themselves: on the item chosen in a wide list, on the item open in
// a narrow one, on what the page was opened for, on the page alone, and on the conversation.
func TestTheBrowserOpensOnWhatShows(t *testing.T) {
	n := 0
	opens := func(r *harness.Rig, want map[string]string) {
		t.Helper()
		n++
		r.Keys("alt+k")
		want["profile"] = "default"
		brings(t, harness.Arrive(t, r.Opens(n)).Brought, want)
	}
	r := door(t, harness.Options{Webapp: true})
	r.Go("Fruit")
	r.See("All about the Apple")
	opens(r, map[string]string{"to": "fruit"})
	r.Keys("down")
	r.See("All about the Banana")
	opens(r, map[string]string{"to": "fruit", "arg": "Banana"})
	palette(r, "Open in browser")
	n++
	brings(t, harness.Arrive(t, r.Opens(n)).Brought, map[string]string{"to": "fruit", "arg": "Banana", "profile": "default"})
	r.Keys("ctrl+k")
	r.Type("time zone")
	r.See("Time zone")
	r.Keys("enter")
	r.See("Editing general.timezone")
	opens(r, map[string]string{"to": "options", "arg": "general.timezone"})
	r.Resize(harness.Small)
	r.Go("Fruit")
	r.Keys("down", "enter")
	r.See("All about the Cherry")
	opens(r, map[string]string{"to": "fruit", "arg": "Cherry"})
}

// TestTheConversationTravels opens the browser from a page that shows a session.
func TestTheConversationTravels(t *testing.T) {
	var nav shell.Nav
	all := twins()
	all[0].Pages[0].Console = true
	view := component.View(func(c *state.Ctx) element.Node { nav = state.Use(c, shell.Current); return component.Text("Elsewhere") })
	all[2].Pages[0] = page("limited", "Limited", plain(view))
	r := harness.Start(t, harness.Options{Webapp: true, Places: all})
	made, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Create(brief(t), &sessionsv1.CreateRequest{Title: "Cold chat", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	session := made.GetSession().GetId()
	r.Go("Limited")
	r.See("Elsewhere")
	r.Act(func() { nav.Chat("", session) })
	r.See("Shows " + session)
	r.Type("and then")
	r.Keys("alt+k")
	brings(t, harness.Arrive(t, r.Opens(1)).Brought, map[string]string{"to": "chat", "session": session, "draft": "and then", "panel": "usage", "profile": "default"})
}

// TestARowLeadsToTheBrowser takes the way on from a page that stops, with the key and with Enter on the row.
func TestARowLeadsToTheBrowser(t *testing.T) {
	looks(t, "row", func(t *testing.T, o harness.Options, picture string) {
		o.Webapp = true
		r := door(t, o)
		r.Go("Limited")
		r.See("All settings ↗")
		r.Shot(picture)
		r.Keys("w")
		want := map[string]string{"to": "options", "arg": "general.timezone", "profile": "default"}
		brings(t, harness.Arrive(t, r.Opens(1)).Brought, want)
		r.TabTo("button", "All settings ↗")
		r.Keys("enter")
		brings(t, harness.Arrive(t, r.Opens(2)).Brought, want)
	})
}

// TestNoWebClient is the state of a build without the web client, which the server says.
func TestNoWebClient(t *testing.T) {
	looks(t, "no-web-client", func(t *testing.T, o harness.Options, picture string) {
		r := door(t, o)
		r.Keys("alt+k")
		r.See("This server has no web client.")
		r.Shot(picture)
		if len(harness.Opened(t)) != 0 {
			t.Fatalf("The window opened %q.", harness.Opened(t))
		}
		r.Keys("esc")
		r.Gone("This server has no web client.")
		palette(r, "Browsers signed in")
		r.See("This server has no web client.")
	})
}

// clip returns what the window put on the clipboard.
func clip(r *harness.Rig) string {
	r.T.Helper()
	text, err := r.Terminal().ReadClipboard()
	if err != nil {
		r.T.Fatal(err)
	}
	return text
}

// TestFromARemoteShell shows the link and the port forward in place of opening a browser nobody sits at.
func TestFromARemoteShell(t *testing.T) {
	looks(t, "remote-shell", func(t *testing.T, o harness.Options, picture string) {
		o.Webapp = true
		r := door(t, o)
		t.Setenv("SSH_TTY", "/dev/pts/9")
		r.Type("half a thought")
		r.Keys("alt+k")
		r.See("runs in a remote shell")
		r.See("ssh -N -L ")
		r.Shot(picture)
		if len(harness.Opened(t)) != 0 {
			t.Fatalf("The window opened %q.", harness.Opened(t))
		}
		r.Keys("f")
		if command := clip(r); !strings.HasPrefix(command, "ssh -N -L ") {
			t.Fatalf("The command to copy is %q.", command)
		}
		r.Keys("c")
		first := clip(r)
		r.Keys("n")
		r.Until("another link", func() bool { r.Keys("c"); return clip(r) != first })
		came := harness.Arrive(t, clip(r))
		if came.Browser == "" || came.Brought.Get("draft") != "half a thought" {
			t.Fatalf("The link to copy brings %v and signed in %q: %s", came.Brought, came.Browser, came.Refused)
		}
		r.See("A browser signed in with this link.")
		r.Keys("esc")
		r.See("1 browser")
	})
}

// TestTheBrowserDoesNotStart shows why and the link to open by hand.
func TestTheBrowserDoesNotStart(t *testing.T) {
	looks(t, "no-start", func(t *testing.T, o harness.Options, picture string) {
		o.Webapp, o.Browser = true, func(context.Context, string) error {
			return errors.New("no browser opened the URL: xdg-open: exit status 3")
		}
		r := door(t, o)
		r.Keys("alt+k")
		r.See("The browser of this computer did not start.")
		r.See("exit status 3")
		r.Shot(picture)
		r.Keys("c")
		if came := harness.Arrive(t, clip(r)); came.Browser == "" {
			t.Fatalf("The link to copy signed nobody in: %+v", came)
		}
		r.See("A browser signed in with this link.")
	})
}

// TestTheLinkExpires waits a minute of the window's clock with a link no browser used: once it was opened, and once it shows to copy.
func TestTheLinkExpires(t *testing.T) {
	looks(t, "expired", func(t *testing.T, o harness.Options, picture string) {
		o.Webapp = true
		r := door(t, o)
		r.Keys("alt+k")
		r.Opens(1)
		r.See("opens in your browser")
		r.Advance(70 * time.Second)
		r.See("No browser used the link")
		r.Shot(picture)
		r.Keys("alt+n")
		r.TabTo("button", "Open in browser")
		r.Keys("enter")
		if came := harness.Arrive(t, r.Opens(2)); came.Browser == "" {
			t.Fatalf("The new link signed nobody in: %+v", came)
		}
		r.Keys("esc")
		r.See("1 browser")
	})
	looks(t, "expired-copy", func(t *testing.T, o harness.Options, picture string) {
		o.Webapp = true
		r := door(t, o)
		t.Setenv("SSH_TTY", "/dev/pts/9")
		r.Keys("alt+k")
		r.See("It signs one browser in")
		r.Advance(70 * time.Second)
		r.See("The link expired. Make a new one.")
		r.Shot(picture)
		r.Keys("n")
		r.Gone("The link expired. Make a new one.")
	})
}

// TestTooManyLinks is a launch the server refuses for a reason of its own, which the person reads in its words.
func TestTooManyLinks(t *testing.T) {
	looks(t, "refused", func(t *testing.T, o harness.Options, picture string) {
		o.Webapp = true
		r := door(t, o)
		for range 64 {
			if _, err := webappv1connect.NewWebappServiceClient(r.Conn).Launch(brief(t), &webappv1.LaunchRequest{}); err != nil {
				t.Fatal(err)
			}
		}
		r.Keys("alt+k")
		r.See("Too many links")
		r.Shot(picture)
	})
}

// TestOpenedAgainForSomethingElse chooses an item and opens the page for something else, which is then what shows. Alt+K twice in a row
// opens one page.
func TestOpenedAgainForSomethingElse(t *testing.T) {
	var nav shell.Nav
	asked := make(chan string, 4)
	slow := make(chan struct{})
	list := component.New(func(c *state.Ctx, v shell.Visit) element.Node { nav = state.Use(c, shell.Current); return fruit() })
	r := harness.Start(t, harness.Options{Webapp: true, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o",
		Pages: []shell.Page{page("fruit", "Fruit", func(v shell.Visit) element.Node { return list(v) })}}},
		Browser: func(_ context.Context, address string) error { asked <- address; <-slow; return nil }})
	r.Keys("down")
	r.See("All about the Banana")
	r.Act(func() { nav.Open("fruit", "ripe") })
	r.Keys("alt+k", "alt+k")
	r.Until("the browser to be asked", func() bool { return len(asked) > 0 })
	r.Keys("alt+k")
	close(slow)
	r.See("The page opens in your browser.")
	brings(t, harness.Arrive(t, <-asked).Brought, map[string]string{"to": "fruit", "arg": "ripe", "profile": "default"})
	if len(asked) != 0 {
		t.Fatal("A second press opened a second page while the first was opening.")
	}
}

// TestALongDraftStaysBehind opens the browser without a draft no program could be started with, and says so.
func TestALongDraftStaysBehind(t *testing.T) {
	r := door(t, harness.Options{Webapp: true})
	r.Paste(strings.Repeat("ice and water ", 3000))
	r.Keys("alt+k")
	brings(t, harness.Arrive(t, r.Opens(1)).Brought, map[string]string{"to": "chat", "panel": "usage", "profile": "default"})
	r.See("so it stays")
}

// TestALateDoorTakesNoKeys has the person type on while the browser fails to start. What to do waits in a notice.
func TestALateDoorTakesNoKeys(t *testing.T) {
	typed := make(chan struct{})
	r := door(t, harness.Options{Webapp: true, Browser: func(context.Context, string) error { <-typed; return errors.New("It did not answer.") }})
	r.Type("one")
	r.Keys("alt+k")
	r.Type(" two")
	close(typed)
	r.See("Show what to do")
	r.Type(" three")
	r.See("one two three")
	r.Keys("alt+n")
	r.TabTo("button", "Show what to do")
	r.Keys("enter")
	r.See("It did not answer.")
}

// TestAServerOnAnotherComputer moves the window to a server that gives it no link. The web client is turned on to stay there, in the words
// of the server, and the browser opens at the address that takes the password.
func TestAServerOnAnotherComputer(t *testing.T) {
	looks(t, "elsewhere", func(t *testing.T, o harness.Options, picture string) {
		o.Joins, o.Webapp = true, true
		r := door(t, o)
		r.Move(harness.Other(t))
		r.Until("the keyboard in the field of the new page", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
		r.Type("carried along")
		r.Keys("alt+k")
		r.See("Only a client on the server's computer")
		r.Shot(picture)
		r.Keys("t")
		r.See("Turn the web client on?")
		r.See("sign in with the server password")
		r.Shot(strings.Replace(picture, "elsewhere", "turn-on", 1))
		r.Keys("n")
		r.Gone("Turn the web client on?")
		if web(t, r.Conn).GetState() != webappv1.State_STATE_OFF {
			t.Fatal("It was turned on although the person said no.")
		}
		r.Keys("t")
		r.See("Turn the web client on?")
		r.Keys("y")
		address := r.Opens(1)
		if web(t, r.Conn).GetState() != webappv1.State_STATE_ON {
			t.Fatal("The web client is not on to stay.")
		}
		came := harness.Arrive(t, address)
		if !strings.HasPrefix(address, strings.TrimSuffix(r.Link.Here().Reach.Server, "/")+"/webapp/launch#") || came.Browser != "" {
			t.Fatalf("The window opened %s.", address)
		}
		brings(t, came.Brought, map[string]string{"to": "chat", "draft": "carried along", "panel": "usage", "profile": r.Link.Here().Profile})
		r.Gone("Only a client on the server's computer")
		r.See("The web client is on and")
		r.Shot(strings.Replace(picture, "elsewhere", "opens-elsewhere", 1))

		// The address other computers use comes before the port this window came through.
		if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(brief(t), &configv1.SetRequest{Key: "server.public_url", Value: `"https://ice.example"`, Consented: true}); err != nil {
			t.Fatal(err)
		}
		r.Keys("alt+k")
		if address := r.Opens(2); !strings.HasPrefix(address, "https://ice.example/webapp/launch#") {
			t.Fatalf("The window opened %s.", address)
		}
	})
}

// TestAServerNobodyReaches is another computer's server from a remote shell, where neither a link nor an address helps yet.
func TestAServerNobodyReaches(t *testing.T) {
	looks(t, "unreachable", func(t *testing.T, o harness.Options, picture string) {
		o.Joins, o.Webapp = true, true
		r := door(t, o)
		t.Setenv("SSH_TTY", "/dev/pts/9")
		r.Move(harness.Other(t))
		r.Keys("alt+k")
		r.See("Only a client on the server's computer")
		r.See("This server listens only on")
		r.Shot(picture)
		if len(harness.Opened(t)) != 0 {
			t.Fatalf("The window opened %q.", harness.Opened(t))
		}
	})
}

// TestTheSlashCommandUsesTheDoor says each form of /webapp and reads what the window does with the answer.
func TestTheSlashCommandUsesTheDoor(t *testing.T) {
	var nav shell.Nav
	all := twins()
	view := component.View(func(c *state.Ctx) element.Node { nav = state.Use(c, shell.Current); return component.Text("Elsewhere") })
	all[2].Pages[0] = page("limited", "Limited", plain(view))
	r := harness.Start(t, harness.Options{Webapp: true, Places: all})
	r.Go("Limited")
	r.See("Elsewhere")
	say := func(line string) { r.Act(func() { nav.Say(line) }) }

	say("/webapp")
	r.See("No browser is signed in")
	r.Keys("esc")
	r.Gone("No browser is signed in")

	say("/webapp open")
	came := harness.Arrive(t, r.Opens(1))
	if came.Browser == "" {
		t.Fatalf("The link of the command signed nobody in: %+v", came)
	}
	brings(t, came.Brought, map[string]string{"to": "limited", "profile": "default"})
	r.See("1 browser signed in")

	say("/webapp browsers")
	r.See("Firefox on Linux")
	r.Keys("esc")
	say("/webapp on")
	r.See("stays on until it is turned off")
	if web(t, r.Conn).GetState() != webappv1.State_STATE_ON {
		t.Fatal("The web client is not on to stay.")
	}
	r.Keys("esc")
	say("/webapp off")
	r.See("every browser is signed out")
	r.Keys("esc")
	r.Gone("1 browser signed in")

	t.Setenv("SSH_TTY", "/dev/pts/9")
	say("/webapp open")
	r.See("runs in a remote shell")
	if len(harness.Opened(t)) != 1 {
		t.Fatalf("The window opened %q.", harness.Opened(t))
	}
}

// TestTheFirstBrowserGetsTheKeyboard signs a browser in while the sheet shows that there is none. The list that takes the place of the empty
// state has the keyboard, so its keys and arrows work at once.
func TestTheFirstBrowserGetsTheKeyboard(t *testing.T) {
	r := door(t, harness.Options{Webapp: true, Size: harness.Small})
	palette(r, "Browsers signed in")
	r.See("No browser is signed in")
	at := func(want string) {
		t.Helper()
		r.Until("the focus on "+want, func() bool { return r.Focus() == want })
	}
	at("button Open in browser ↗")
	made, err := webappv1connect.NewWebappServiceClient(r.Conn).Launch(brief(t), &webappv1.LaunchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if came := harness.Arrive(t, made.GetUrl()); came.Browser == "" {
		t.Fatalf("The browser was not signed in: %+v", came)
	}
	r.See("Firefox on Linux")
	at("listbox Browsers")
	r.See("Signed in with a link that")
	r.Keys("s")
	r.See("Sign out Firefox on Linux?")
	r.Keys("y")
	r.See("No browser is signed in")
	at("button Open in browser ↗")
	r.Keys("esc")
	at("textbox Message")
}

// TestAPasswordBrowserIsShownAsOne signs a browser in with the server password on a server that is on to stay.
func TestAPasswordBrowserIsShownAsOne(t *testing.T) {
	looks(t, "password", func(t *testing.T, o harness.Options, picture string) {
		o.Joins, o.Webapp = true, true
		r := door(t, o)
		address := harness.Other(t)
		r.Move(address)
		if came := harness.Enter(t, address); came.Browser != "" || came.Refused != "off" {
			t.Fatalf("A browser came in while the web client is off: %+v", came)
		}
		if _, err := webappv1connect.NewWebappServiceClient(r.Conn).Turn(brief(t), &webappv1.TurnRequest{On: true}); err != nil {
			t.Fatal(err)
		}
		if came := harness.Enter(t, address); came.Browser == "" {
			t.Fatalf("The browser was not signed in: %+v", came)
		}
		palette(r, "Browsers signed in")
		r.See("with the server password")
		r.See("Signed in with the server password.")
		r.Shot(picture)
		if now := web(t, r.Conn).GetBrowsers(); len(now) != 1 || now[0].GetSignIn() != webappv1.SignIn_SIGN_IN_PASSWORD {
			t.Fatalf("The server lists %v.", now)
		}
		r.Keys("s")
		r.See("Sign out Firefox on Linux?")
		r.Keys("y")
		r.See("No browser is signed in")
		if now := web(t, r.Conn).GetBrowsers(); len(now) != 0 {
			t.Fatalf("The server still lists %v.", now)
		}
	})
}

// TestAnotherWindowsBrowserIsNotCounted signs a browser in with a link another client asked for. The sheet lists it, and the header, which
// speaks of the browsers this window opened, does not.
func TestAnotherWindowsBrowserIsNotCounted(t *testing.T) {
	r := door(t, harness.Options{Webapp: true})
	made, err := webappv1connect.NewWebappServiceClient(r.Conn).Launch(brief(t), &webappv1.LaunchRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// Both links are good when the other client's browser comes first, so the time alone would give it to this window.
	r.Keys("alt+k")
	link := r.Opens(1)
	other := harness.Arrive(t, made.GetUrl())
	palette(r, "Browsers signed in")
	r.See("Firefox on Linux")
	if r.Shows("This window opened it.") || r.Shows("1 browser signed in") {
		t.Fatal("The window takes another client's browser for its own:\n", r.Text())
	}
	r.Keys("esc")
	r.Gone("Firefox on Linux")
	mine := harness.Arrive(t, link)
	r.See("1 browser signed in")
	palette(r, "Browsers signed in")
	r.Until("both browsers", func() bool { return strings.Count(r.Text(), "Firefox on Linux") >= 2 })
	if _, err := webappv1connect.NewWebappServiceClient(r.Conn).SignOut(brief(t), &webappv1.SignOutRequest{Id: mine.Browser}); err != nil {
		t.Fatal(err)
	}
	r.Until("the header to say nothing", func() bool { return !strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "signed in") })
	left := web(t, r.Conn).GetBrowsers()
	if !slices.ContainsFunc(left, func(b *webappv1.Browser) bool { return b.GetId() == other.Browser }) || len(left) != 1 {
		t.Fatalf("The server lists %v.", left)
	}
}
