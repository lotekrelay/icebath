package sessions

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// shell shows the top page, the same way the program around the views does.
var shell = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("The chat.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client under test. It records what the views asked the chat to do.
type window struct {
	*testing.T
	env    *kit.Env
	h      *utility.Harness
	opened atomic.Pointer[string]
	sent   atomic.Pointer[string]
	fresh  atomic.Int32
}

// start returns a window on a new private server. seed can add sessions to the server before the window opens.
func start(t *testing.T, size style.Size, seed func(env *kit.Env)) *window {
	t.Helper()
	w := &window{T: t, env: kittest.Start(t, Views()...)}
	w.env.Bind(kit.Hooks{
		OpenSession: func(id, _ string) { w.opened.Store(&id) },
		Send:        func(text string) { w.sent.Store(&text) },
		NewSession:  func() { w.fresh.Add(1) },
	})
	if seed != nil {
		seed(w.env)
	}
	w.h = kittest.Mount(t, w.env, shell(), size)
	return w
}

// open opens a view.
func (w *window) open(target, arg string) {
	w.Helper()
	w.h.Act(func() { w.env.Open(target, arg) })
}

// see waits until a text shows. It also advances the clock, for work that waits until the user stops typing.
func (w *window) see(want string) {
	w.Helper()
	w.until("the text "+want, func() bool { return kittest.Shows(w.h, want) })
}

// gone waits until a text does not show.
func (w *window) gone(want string) {
	w.Helper()
	w.until("no text "+want, func() bool { return !kittest.Shows(w.h, want) })
}

// until waits until ok returns true.
func (w *window) until(what string, ok func() bool) {
	w.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); {
		if time.Now().After(end) {
			w.Fatalf("Waited for %s. The screen is\n%s", what, w.h.Screen().String())
		}
		time.Sleep(10 * time.Millisecond)
		w.h.Advance(100 * time.Millisecond)
	}
}

// show writes the screen to the log.
func (w *window) show(what string) {
	w.Helper()
	w.Log(what + "\n" + w.h.Screen().String())
}

// button presses a button.
func (w *window) button(label string) {
	w.Helper()
	all := w.h.Find(utility.Query{Role: "button", Label: label})
	if len(all) == 0 {
		w.Fatalf("There is no button %s. The screen is\n%s", label, w.h.Screen().String())
	}
	// A dialog's buttons come after the buttons in the view below it.
	host := all[len(all)-1]
	w.h.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.h.Click(host)
}

// was waits until the chat is asked to show the wanted session.
func (w *window) was(want string) {
	w.Helper()
	w.until("the session "+want+" in the chat", func() bool { got := w.opened.Load(); return got != nil && *got == want })
	w.opened.Store(nil)
}

// createdAs makes a session without messages and returns it.
func createdAs(t *testing.T, env *kit.Env, title string) *sessionsv1.Session {
	t.Helper()
	made, err := stored(env).Create(context.Background(), &sessionsv1.CreateRequest{Title: title, Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	return made.GetSession()
}

// talk imports a session with a prompt and a reply for each text in asks.
func talk(t *testing.T, env *kit.Env, id, title string, asks ...string) {
	t.Helper()
	at := time.Now().Add(-time.Hour)
	var all []*sessionsv1.Message
	for i, ask := range asks {
		all = append(all,
			&sessionsv1.Message{Role: sessionsv1.Role_ROLE_USER, Text: ask, Time: timestamppb.New(at.Add(time.Duration(2*i) * time.Minute))},
			&sessionsv1.Message{
				Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "Answer to: **" + ask + "**", FinishReason: "stop",
				Time: timestamppb.New(at.Add(time.Duration(2*i+1) * time.Minute)),
			})
	}
	_, err := stored(env).Import(context.Background(), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{
		Session:  &sessionsv1.Session{Id: id, Title: title, Source: "tui", Created: timestamppb.New(at), Updated: timestamppb.New(at)},
		Messages: all,
	}}})
	if err != nil {
		t.Fatal(err)
	}
}

var wide = style.Size{W: 120, H: 40}

func TestBrowser(t *testing.T) {
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, "20260101_100000_aaaaaa", "Garden plans", "Which roses last through the winter?", "And which ones smell?")
		talk(t, env, "20260101_110000_bbbbbb", "Bread", "How long does the dough rest?")
		createdAs(t, env, "")
	})
	w.open("resume", "")
	w.see("Garden plans")
	w.see("Bread")
	w.show("The sessions")

	// Sessions without a message are listed on request.
	if kittest.Shows(w.h, "Untitled session") {
		t.Fatal("An empty session is listed by default.")
	}
	w.h.Press("v")
	w.see("Sessions without a message")
	w.show("The list options")
	w.h.Click(w.h.Get(utility.Query{Role: "switch", Label: "Sessions without a message"}))
	w.button("Show")
	w.see("Untitled session")

	// The list updates when the store changes.
	createdAs(t, w.env, "From another window")
	w.see("From another window")

	// The field filters the list, and Enter moves the focus from the field to the rows.
	w.h.Press("s")
	w.h.Type("garden")
	w.gone("Bread")
	w.h.Press("enter")
	w.h.Press("e")
	w.see("Rename the session")
	w.h.Press("home")
	w.h.Press("shift+end")
	w.h.Type("Garden and yard")
	w.h.Press("enter")
	w.gone("Rename the session")
	w.see("Garden and yard")
	w.h.Press("p")
	w.see("★ Garden")
	w.h.Press("a")
	w.see("Archived sessions are left out")
	w.see("No session matches")
	w.show("An archived session leaves the list")
	w.h.Click(w.h.Get(utility.Query{ID: "session-words"}))
	w.h.Press("end")
	w.h.Press("shift+home")
	w.h.Press("backspace")
	w.see("Bread")
	w.h.Press("enter")

	// The conditions are checked while the user types.
	w.h.Press("f")
	w.see("Idle")
	w.h.Click(w.h.Get(utility.Query{Role: "textbox", Label: "Idle"}))
	w.h.Type("soon")
	w.see("is not a time")
	w.show("An invalid condition")
	for range "soon" {
		w.h.Press("backspace")
	}
	w.h.Click(w.h.Get(utility.Query{Role: "textbox", Label: "Title"}))
	w.h.Type("bread")
	w.see("in the title")
	w.button("Apply the filter")
	w.gone("Apply the filter")
	w.see("Filter: with")
	w.gone("From another window")
	w.show("A filtered list")

	w.h.Press("enter")
	w.was("20260101_110000_bbbbbb")
}

func TestDelete(t *testing.T) {
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, "20260101_100000_aaaaaa", "Garden plans", "Which roses last through the winter?")
		talk(t, env, "20260101_110000_bbbbbb", "Bread", "How long does the dough rest?")
		env.SetSession(kit.Session{ID: "20260101_100000_aaaaaa"})
	})
	w.open("resume", "")
	w.see("Bread")
	w.h.Press("s")
	w.h.Type("garden")
	w.gone("Bread")
	w.h.Press("enter")
	w.h.Press("p")
	w.see("★")
	w.h.Press("d")
	w.see("is pinned. Delete it")
	w.show("The question before a pinned session is deleted")
	w.h.Press("y")
	w.until("a chat without a session", func() bool { return w.fresh.Load() == 1 })
	if _, err := stored(w.env).Resolve(context.Background(), &sessionsv1.ResolveRequest{Ref: "20260101_100000_aaaaaa"}); err == nil {
		t.Fatal("The session is still there.")
	}
}

func TestBranchAndDetails(t *testing.T) {
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, "20260101_100000_aaaaaa", "Garden plans", "Which roses last through the winter?", "And which ones smell?")
	})
	w.open("resume", "")
	w.see("Garden plans")
	w.h.Press("b")
	w.see("Branch title")
	w.h.Type("Only the smell")
	w.h.Press("enter")
	w.until("a branch in the chat", func() bool { return w.opened.Load() != nil })

	w.open("resume", "all")
	w.see("Only the smell")
	w.see("└")
	w.show("A branch below its parent")
	w.h.Press("i")
	w.see("Everything the server knows")
	w.show("A session's details")
}

func TestOpenedWith(t *testing.T) {
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, "20260101_100000_aaaaaa", "Garden plans", "Which roses last through the winter?")
		talk(t, env, "20260101_110000_bbbbbb", "Bread", "How long does the dough rest?")
	})
	w.open("resume", "20260101_110000_bbbbbb")
	w.was("20260101_110000_bbbbbb")
	w.open("resume", "garden")
	w.see("Garden plans")
	w.gone("Bread")
}

func TestFind(t *testing.T) {
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, "20260101_100000_aaaaaa", "Garden plans", "Which roses last through the winter?")
	})
	w.open("resume", "")
	w.see("Garden plans")
	w.h.Press("g")
	w.see("ID or title")
	w.h.Type("20260101_10")
	w.h.Press("enter")
	w.see("Open in the chat")
	w.show("A session found by the start of its ID")
	w.button("Open in the chat")
	w.was("20260101_100000_aaaaaa")

	w.open("resume", "")
	w.see("Garden plans")
	w.h.Press("c")
	w.see("This is the profile's newest session")
	w.show("The session to continue")
	w.button("Open in the chat")
	w.was("20260101_100000_aaaaaa")

	w.open("resume", "")
	w.see("Garden plans")
	w.h.Press("w")
	w.see("Separate git worktree")
	w.show("A session with options")
	w.h.Click(w.h.Get(utility.Query{Role: "textbox", Label: "Title"}))
	w.h.Type("Started by hand")
	w.button("Start")
	w.until("a new session in the chat", func() bool { return w.opened.Load() != nil })
}

func TestRunning(t *testing.T) {
	id := "20260101_100000_aaaaaa"
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, id, "Garden plans", "Which roses last through the winter?")
	})
	w.open("resume", "")
	w.see("Garden plans")
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Running"}))
	w.see("No sessions are open")
	// The server runs a session while a window shows it.
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	w.env.Client.FollowSession(ctx, id, icebath.SessionOptions{})
	w.see("Garden plans")
	w.show("The running sessions")
	w.h.Press("i")
	w.see("Watchers")
	w.h.Act(func() { w.env.Back() })
	w.see("All sessions")
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Running"}))
	w.see("Garden plans")
	w.h.Press("w")
	w.see("New session title")
	w.h.Type("Next year")
	w.h.Press("enter")
	w.until("the new session in the chat", func() bool { got := w.opened.Load(); return got != nil && *got != id })
	leave()

	w.open("resume", "")
	w.see("All sessions")
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Notices"}))
	w.see("no notices")
}

func TestSearch(t *testing.T) {
	var many []string
	for i := range 80 {
		many = append(many, fmt.Sprintf("Question number %d about the weather", i+1))
	}
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, "20260101_100000_aaaaaa", "Garden plans", "Which roses last through the winter?", "And which ones smell?")
		talk(t, env, "20260101_110000_bbbbbb", "Weather", append(many, "Does it snow on Mount Fuji?")...)
	})
	w.open("search", "roses")
	w.see("Garden plans")
	w.show("The matches")
	w.h.Press("o")
	w.was("20260101_100000_aaaaaa")

	w.open("search", "")
	w.see("Type the words")
	w.h.Type("weather")
	w.see("More matches")
	w.h.Press("enter")
	w.h.Press("m")
	w.h.Press("f")
	w.see("Written by")
	w.show("The search filter")
	w.h.Press("esc")
	w.h.Press("s")
	for range "weather" {
		w.h.Press("backspace")
	}
	w.h.Type("fuji")
	w.see("Fuji")
	w.h.Press("enter")
	w.h.Press("v")
	w.see(" 2 of 162")
	w.show("The transcript around a match")
	w.see("Does it snow")
	w.h.Press("[")
	w.until("older messages", func() bool { return !kittest.Shows(w.h, " 2 of 162") })
}

func TestHistory(t *testing.T) {
	id := "20260101_100000_aaaaaa"
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, id, "Garden plans", "Which roses last through the winter?", "And which ones smell?", "How often do I water them?")
	})
	w.open("history", "")
	w.see("no session yet")
	w.h.Act(func() { w.env.SetSession(kit.Session{ID: id, Title: "Garden plans"}) })
	w.see("How often do I water")
	w.show("The sent messages")
	w.open("history", "2")
	w.see("Message 2")
	w.h.Press("b")
	w.until("the command", func() bool { got := w.sent.Load(); return got != nil && *got == "/rewind clone 2" })

	w.open("history", "2")
	w.see("Message 2")
	w.h.Press("enter")
	w.see("of 6 messages")
	w.show("The transcript from a message")
	w.h.Act(func() { w.env.Back() })

	w.see("Message 2")
	w.h.Press("down")
	w.see("Message 3")
	w.h.Press("u")
	w.see("Nothing is sent in its place")
	w.h.Press("y")
	w.gone("How often do I water")
	w.show("After a message was taken back")

	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Transcript"}))
	w.see("Showing 4 messages")
	w.h.Press("v")
	w.see("Model context")
	w.h.Click(w.h.Get(utility.Query{Role: "option", Text: "Everything"}))
	w.see("Showing 6 messages")
	w.see("taken back")
	w.show("Every message")
	w.h.Press("up")
	w.h.Click(w.h.Find(utility.Query{Role: "option"})[0])
	w.see("Everything the server knows")
	w.show("A complete message")
	w.h.Act(func() { w.env.Back() })

	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Stored messages"}))
	w.see("messages at")
	w.h.Press("w")
	w.see("Newer messages")
	w.h.Press("]")
	w.show("The stored messages")
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "About"}))
	w.see("Everything the server knows")
}

// TestSmall shows the views in the smallest supported terminal.
func TestSmall(t *testing.T) {
	id := "20260101_100000_aaaaaa"
	w := start(t, style.Size{W: 80, H: 24}, func(env *kit.Env) {
		talk(t, env, id, "Garden plans", "Which roses last through the winter?", "And which ones smell?")
		talk(t, env, "20260101_110000_bbbbbb", "Bread", "How long does the dough rest?")
		env.SetSession(kit.Session{ID: id})
	})
	w.open("resume", "")
	w.see("Garden plans")
	w.show("The sessions")
	w.open("search", "roses")
	w.see("Around the match")
	w.show("The search")
	w.open("history", "")
	w.see("And which ones")
	w.show("The history")
}

func TestHighlighted(t *testing.T) {
	var said strings.Builder
	spans := highlighted(style.Theme{}, "The >>>roses<<< and the >>>rose")
	for _, s := range spans {
		said.WriteString("[" + s.Text + "]")
	}
	if got := said.String(); got != "[The ][roses][ and the >>>rose]" {
		t.Fatal(got)
	}
}

func TestEnd(t *testing.T) {
	const left, stopped, ended = "20260101_100000_aaaaaa", "20260101_110000_bbbbbb", "20260101_120000_cccccc"
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, left, "Garden plans", "Which roses last through the winter?")
		talk(t, env, stopped, "Bread", "How long does the dough rest?")
		talk(t, env, ended, "Weather", "Does it snow?")
	})
	// run shows a session in a window, which keeps it running on the server until the returned function is called.
	run := func(id string) context.CancelFunc {
		ctx, leave := context.WithCancel(context.Background())
		w.env.Client.FollowSession(ctx, id, icebath.SessionOptions{})
		return leave
	}
	w.open("resume", "")
	w.see("Garden plans")
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Running"}))
	w.see("No sessions are open")

	leave := run(left)
	w.see("Garden plans")
	leave()
	w.h.Press("l")
	w.see("No sessions are open")

	leave = run(stopped)
	w.see("Bread")
	w.h.Press("s")
	w.see("Its messages stay")
	w.h.Press("y")
	// The server refuses to close a session while a window shows it, and the client shows the refusal.
	w.see("open in a window")
	w.show("A session that cannot be closed")
	leave()
	w.see("No sessions are open")

	leave = run(ended)
	defer leave()
	w.see("Weather")
	w.h.Press("e")
	w.see("End this session for good")
	w.h.Press("y")
	w.until("the end of the session", func() bool {
		found, err := stored(w.env).Resolve(context.Background(), &sessionsv1.ResolveRequest{Ref: ended})
		return err == nil && found.GetSession().GetEnded() != nil
	})
}

func TestSendChanged(t *testing.T) {
	id := "20260101_100000_aaaaaa"
	w := start(t, wide, func(env *kit.Env) {
		talk(t, env, id, "Garden plans", "Which roses last through the winter?", "And which ones smell?")
		env.SetSession(kit.Session{ID: id})
	})
	w.open("history", "2")
	w.see("Message 2")
	w.h.Press("e")
	w.see("New text")
	w.show("Editing a sent message")
	w.h.Click(w.h.Get(utility.Query{Role: "textbox", Label: "New text"}))
	w.h.Press("end")
	w.h.Type(" And which climb?")
	w.button("Go back and send")
	w.was(id)
	w.until("the new text in the session", func() bool {
		got, err := stored(w.env).Get(context.Background(), &sessionsv1.GetRequest{Id: id})
		return err == nil && slices.ContainsFunc(got.GetMessages(), func(m *sessionsv1.Message) bool {
			return m.GetText() == "And which ones smell? And which climb?"
		})
	})
}
