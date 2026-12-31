package shell_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// talk stands in for the conversation: a field with a draft, and the session it was opened on.
var talk = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	draft, set := state.UseState(c, "")
	sent, send := state.UseState(c, "")
	field := state.UseRef(c, component.TextHandle{})
	ui.UseArrival(c, func() ui.Target { return field.Current })
	shell.UseVisit(c, v, func(v shell.Visit) { send(v.Line + v.Session) })
	shell.UseInterrupt(c, func(by shell.Interrupt) bool {
		if by == shell.CtrlC && draft != "" {
			set("")
			return true
		}
		return false
	})
	return component.Col(component.Props{Gap: 1}, component.Text("Sent: "+sent), component.TextArea(component.TextAreaProps{SubmitOnEnter: true,
		TextField: component.TextField{Ref: field, Field: component.Field[string]{Props: component.Props{Label: "Message"}, Value: state.Bind(draft, set)},
			OnSubmit: func(text string) { send(text); set("") }}}))
})

// fruit is a Browser with a command and an action.
var fruit = component.View(func(c *state.Ctx) element.Node {
	said, say := state.UseState(c, "nothing")
	return component.Col(component.Props{Style: ui.Fill}, component.Text("Ate "+said), ui.Browse(ui.Browser[string]{Label: "Fruit", Items: []string{"Apple", "Banana", "Cherry"},
		Key: func(s string) string { return s }, Row: func(s string) ui.Row { return ui.Row{State: ui.Good, Name: s, About: "A fruit", Status: "ripe"} },
		Detail: func(s string) element.Node { return component.Text("All about the " + s) },
		Commands: func(s string) []ui.Command {
			return []ui.Command{ui.Can("Eat", "e", func() { say(s) }), ui.Can("Peel", "p", func() { say("peeled " + s) })}
		}}))
})

// chats lists the stored chats, so a test sees it change with the server.
var chats = component.View(func(c *state.Ctx) element.Node {
	return ui.Show(link.Load(c, func(ctx context.Context, conn link.Conn) (string, error) {
		listed, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeEmpty: true}})
		titles := []string{}
		for _, s := range listed.GetSessions() {
			titles = append(titles, s.GetTitle())
		}
		return strings.Join(titles, ", "), err
	}).On(c, link.TopicSessions), func(titles string) element.Node { return component.Text("Stored: " + titles) })
})

var broken = component.View(func(c *state.Ctx) element.Node {
	return ui.Show(link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Message, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Get(ctx, &sessionsv1.GetRequest{Id: "no-such-session"})
		return got.GetMessages(), err
	}), func(all []*sessionsv1.Message) element.Node {
		return ui.Empty("No messages", "Nothing here.", ui.Can("Write one", "w", func() {}))
	})
})

// script is a stream that sends what it is told and then ends.
type script struct{ left []string }

func (s *script) Receive() (*string, error) {
	if len(s.left) == 0 {
		return nil, io.EOF
	}
	next := s.left[0]
	s.left = s.left[1:]
	return &next, nil
}

func (*script) Close() error { return nil }

var work = component.View(func(c *state.Ctx) element.Node {
	job := link.Task(c, link.Job[[]string, string]{Name: "Copy", Inline: true, Run: link.Drain(
		func(_ context.Context, _ link.Conn, says []string) (icebath.Stream[string], error) {
			return &script{says}, nil
		},
		func(_ []string, _ string, message *string) (string, *link.Outcome) {
			if *message == "done" {
				return *message, &link.Outcome{Said: "All of it was copied."}
			}
			return *message, nil
		})})
	full, cut := ui.Do("Copy", "c", job, []string{"half", "done"}), ui.Do("Copy a part", "x", job, []string{"half"})
	ui.UseCommands(c, full, cut)
	return component.Col(component.Props{Gap: 1}, ui.Buttons(false, full, cut), component.Text("At "+job.State()), ui.Outcome(job))
})

func page(id, title string, view func(shell.Visit) element.Node) shell.Page {
	return shell.Page{ID: id, Title: title, View: view}
}

func plain(view func(...element.Node) *element.Element) func(shell.Visit) element.Node {
	return func(shell.Visit) element.Node { return view() }
}

func places() []shell.Place {
	chat := page("chat", "Chat", func(v shell.Visit) element.Node { return talk(v) })
	chat.Wide, chat.Console, chat.Targets = true, true, []string{"resume"}
	options := page("options", "Options", func(v shell.Visit) element.Node { return component.Text("Editing " + v.Argument) })
	options.Areas = []string{"*"}
	return []shell.Place{
		{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{chat}},
		{ID: "pantry", Title: "Pantry", Letter: "p", Pages: []shell.Page{page("fruit", "Fruit", plain(fruit)), page("stored", "Stored chats", plain(chats)),
			page("broken", "Broken", plain(broken)), page("work", "Work", plain(work)), options}},
	}
}

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = places()
	return harness.Start(t, o)
}

func TestTypingAtLaunchGoesIntoTheField(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.Type("hello?")
	r.See("hello?")
	if r.Shows("Keys") {
		t.Fatal("? opened help while the person typed:\n", r.Text())
	}
}

func TestEscWalksBackWithDraftsIntact(t *testing.T) {
	for _, size := range []struct {
		name string
		at   harness.Options
	}{{"small", harness.Options{Size: harness.Small}}, {"wide", harness.Options{}}} {
		t.Run(size.name, func(t *testing.T) {
			r := start(t, size.at)
			r.Type("a half-written thought")
			r.Keys("ctrl+o")
			r.Until("the rail to have the focus", func() bool { return r.Focus() == "tree Places" })
			r.Keys("p")
			r.See("Ate nothing")
			if at := r.Focus(); at != "listbox Fruit" {
				t.Fatalf("The page's list should have the focus, not %s.\n%s", at, r.Text())
			}
			r.Keys("down")
			if size.name == "small" {
				r.Keys("enter")
				r.See("All about the Banana")
				if !r.Shows("Fruit / Banana") {
					t.Fatal("The header does not name the item:\n", r.Text())
				}
				r.Shot("browse-80-detail")
				r.Keys("p")
				r.See("Ate peeled Banana")
				r.Keys("esc")
				r.Gone("All about the Banana")
			}
			if at := r.Focus(); at != "listbox Fruit" {
				t.Fatalf("The list should have the focus again, not %s.", at)
			}
			r.Go("Stored chats")
			r.See("Stored:")
			r.Keys("esc")
			r.See("Ate")
			r.Keys("esc")
			r.See("a half-written thought")
			if at := r.Focus(); at != "textbox Message" {
				t.Fatalf("The draft's field should have the focus again, not %s.", at)
			}
			r.Type(" goes on")
			r.See("a half-written thought goes on")
			r.Keys("ctrl+c")
			r.Gone("half-written")
		})
	}
}

// TestVisitRunsOncePerOpening opens a page for something, leaves it and comes back. What it was opened for happens once, and again only
// when it is opened again. A page that was only gone to runs nothing.
func TestVisitRunsOncePerOpening(t *testing.T) {
	var nav shell.Nav
	runs := map[string]int{}
	opened := component.New(func(c *state.Ctx, v shell.Visit) element.Node {
		nav = state.Use(c, shell.Current)
		shell.UseVisit(c, v, func(shell.Visit) { runs["pears"]++ })
		return component.Text("The pears")
	})
	visited := component.New(func(c *state.Ctx, v shell.Visit) element.Node {
		shell.UseVisit(c, v, func(shell.Visit) { runs["plums"]++ })
		return component.Text("The plums")
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{
		page("pears", "Pears", func(v shell.Visit) element.Node { return opened(v) }), page("plums", "Plums", func(v shell.Visit) element.Node { return visited(v) })}}}})
	expect := func(want int, when string) {
		t.Helper()
		if runs["pears"] != want || runs["plums"] != 0 {
			t.Fatalf("%s, the visits ran %v, not %d for the pears and none for the plums.", when, runs, want)
		}
	}
	expect(0, "At the start")
	r.Act(func() { nav.Open("pears", "ripe") })
	expect(1, "Once opened")
	r.Go("Plums")
	r.See("The plums")
	r.Keys("esc")
	r.See("The pears")
	expect(1, "Back with Esc")
	r.Go("Plums")
	r.Go("Pears")
	r.See("The pears")
	expect(1, "Back through the search")
	r.Act(func() { nav.Open("pears", "ripe") })
	expect(2, "Opened again for the same")
}

// TestFocusComesBackToWhereItWas leaves a page with the focus on its second field and comes back both ways.
func TestFocusComesBackToWhereItWas(t *testing.T) {
	fields := component.View(func(c *state.Ctx) element.Node {
		first := state.UseRef(c, component.TextHandle{})
		ui.UseArrival(c, func() ui.Target { return first.Current })
		return component.Col(component.Props{}, component.Input(component.InputProps{Ref: first, Label: "Main"}), component.Input(component.InputProps{Label: "Second"}))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o",
		Pages: []shell.Page{page("fields", "Fields", plain(fields)), page("other", "Other", func(shell.Visit) element.Node { return component.Text("Elsewhere") })}}}})
	at := func(want string) {
		t.Helper()
		if got := r.Focus(); got != want {
			t.Fatalf("The focus is on %s, not on %s.", got, want)
		}
	}
	at("textbox Main")
	r.Keys("tab")
	at("textbox Second")
	r.Go("Other")
	r.See("Elsewhere")
	r.Keys("esc")
	r.See("Second")
	at("textbox Second")
	r.Go("Other")
	r.See("Elsewhere")
	r.Go("Fields")
	r.See("Second")
	at("textbox Second")
}

// TestListTakesTheFocusOfTheEmptyStateItReplaces fills an empty page while its button has the focus. A fact joins the bar in the same
// moment, which takes the button off the screen before the page is asked who had the focus.
func TestListTakesTheFocusOfTheEmptyStateItReplaces(t *testing.T) {
	var fill func([]string)
	fruits := component.New(func(c *state.Ctx, items []string) element.Node {
		list := state.UseRef(c, component.ListHandle{})
		ui.UseArrival(c, func() ui.Target { return list.Current })
		return component.List(component.ListProps[string]{Ref: list, Label: "Fruit", Items: items})
	})
	view := component.View(func(c *state.Ctx) element.Node {
		items, set := state.UseState(c, []string{})
		fill = set
		hold := ui.Button(ui.Can("Hold", "", func() {}), false)
		if len(items) > 0 {
			return ui.Page([]element.Node{ui.Quiet("1 fruit"), ui.Quiet("Up to 10"), hold}, fruits(items))
		}
		return ui.Page([]element.Node{ui.Quiet("Up to 10"), hold}, ui.Empty("No fruit", "Nothing grew.", ui.Can("Plant a tree", "", func() {})))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	if got := r.Focus(); got != "button Plant a tree" {
		t.Fatalf("The focus starts on %s.", got)
	}
	r.Act(func() { fill([]string{"Apple"}) })
	r.See("Apple")
	if got := r.Focus(); got != "listbox Fruit" {
		t.Fatalf("The list took the place of the button, and the focus is on %s.", got)
	}
}

// TestListTakesTheFocusAfterADialogOfTheEmptyState opens a dialog from the button of an empty page. The first item arrives while the dialog is
// open, and the list has the keyboard once it closes.
func TestListTakesTheFocusAfterADialogOfTheEmptyState(t *testing.T) {
	var fill func([]string)
	view := component.View(func(c *state.Ctx) element.Node {
		items, set := state.UseState(c, []string{})
		open, show := state.UseState(c, false)
		fill = set
		plant := ui.Can("Plant a tree", "p", func() { show(true) })
		var dialog element.Node
		if open {
			dialog = ui.Dialog(component.DialogProps{Title: "Which tree?", Open: state.Bind(true, show)}, ui.Button(ui.Can("Apple tree", "", func() {}), false))
		}
		return ui.Page([]element.Node{ui.Buttons(false, plant)}, ui.Browse(ui.Browser[string]{Label: "Fruit", Items: items, Key: func(s string) string { return s },
			Row: func(s string) ui.Row { return ui.Row{Name: s} }, Detail: func(s string) element.Node { return component.Text("About " + s) }, Page: []ui.Command{plant},
			Empty: ui.Empty("No fruit", "Nothing grew.", ui.Can("Plant the first tree", "", func() { show(true) }))}), dialog)
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	at := func(want string) {
		t.Helper()
		r.Until("the focus on "+want, func() bool { return r.Focus() == want })
	}
	// Without a dialog in between, the list that fills the page takes the focus of the button.
	at("button Plant the first tree")
	r.Act(func() { fill([]string{"Plum"}) })
	at("listbox Fruit")
	r.Act(func() { fill(nil) })
	at("button Plant the first tree")

	r.Keys("enter")
	r.See("Which tree?")
	r.TabTo("button", "Apple tree")
	r.Act(func() { fill([]string{"Apple"}) })
	r.Advance(100 * time.Millisecond)
	if got := r.Focus(); got != "button Apple tree" {
		t.Fatalf("The first item took the focus from the dialog to %s.", got)
	}
	r.Keys("tab", "tab") // The person goes on in the dialog.
	r.Keys("esc")
	r.Gone("Which tree?")
	at("listbox Fruit")

	// A person who opened the dialog from another control finds that control again.
	r.Act(func() { fill(nil) })
	r.See("No fruit")
	r.TabTo("button", "Plant a tree")
	r.Keys("enter")
	r.See("Which tree?")
	r.Act(func() { fill([]string{"Pear"}) })
	r.Keys("esc")
	r.Gone("Which tree?")
	at("button Plant a tree")
}

// TestTitleHoldsWhileItsPageShows names two pages after what they hold. Each name shows with its own page alone and is back when the
// person is.
func TestTitleHoldsWhileItsPageShows(t *testing.T) {
	var name func(string)
	named := component.View(func(c *state.Ctx) element.Node {
		title, set := state.UseState(c, "")
		name = set
		shell.UseTitle(c, title)
		return component.Text("The first page")
	})
	other := component.View(func(c *state.Ctx) element.Node {
		shell.UseTitle(c, "Pears")
		return component.Text("The second page")
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(named))}},
		{ID: "two", Title: "Two", Letter: "t", Pages: []shell.Page{page("two", "Two", plain(other))}}}})
	header := func() string { return strings.SplitN(r.Text(), "\n", 2)[0] }
	is := func(want, not string) {
		t.Helper()
		r.Until("the header to name "+want, func() bool { return strings.Contains(header(), want) && !strings.Contains(header(), not) })
	}
	is("One", "Apples")
	r.Act(func() { name("Apples") })
	is("Apples", "One")
	r.Go("Two")
	is("Pears", "Apples")
	r.Act(func() { name("Plums") })
	r.Advance(100 * time.Millisecond)
	is("Pears", "Plums")
	r.Keys("esc")
	is("Plums", "Pears")
	r.Act(func() { name("") })
	is("One", "Plums")
}

// TestBehindNamesWhatEscGoesBackTo reads it with nothing behind, behind a page, and behind an item opened inside a page.
func TestBehindNamesWhatEscGoesBackTo(t *testing.T) {
	var nav shell.Nav
	var open func(key, name string)
	view := func(says string) func(...element.Node) *element.Element {
		return component.View(func(c *state.Ctx) element.Node {
			nav, open = state.Use(c, shell.Current), state.Use(c, ui.Here).Open
			return component.Text(says)
		})
	}
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o",
		Pages: []shell.Page{page("one", "First", plain(view("one"))), page("two", "Second", plain(view("two")))}}}})
	behind := func(want string) {
		t.Helper()
		if got := nav.Behind(); got != want {
			t.Fatalf("Esc goes back to %q, and Behind says %q.", want, got)
		}
	}
	behind("")
	r.Go("Second")
	r.See("two")
	behind("First")
	r.Act(func() { open("pear", "Pear") })
	behind("Second")
	r.Act(func() { open("plum", "Plum") })
	behind("Pear")
	r.Keys("esc", "esc", "esc")
	behind("")
}

func TestBrowserRunsItsCommands(t *testing.T) {
	r := start(t, harness.Options{})
	r.Keys("ctrl+o", "p")
	r.See("All about the Apple")
	r.Shot("browse-144")
	r.Keys("down", "enter")
	r.See("Ate Banana")
	r.Keys("down", "p")
	r.See("Ate peeled Cherry")
	r.Keys("?")
	r.See("Peel")
	r.Keys("esc", "/")
	r.Type("app")
	r.Gone("Banana  ")
	if r.Shows("Ate peeled app") {
		t.Fatal("Typing in the filter ran a command.")
	}
}

func TestFailedLoadLooksBroken(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.Go("Broken")
	r.See("Try again")
	if r.Shows("No messages") || !r.Shows("✕") {
		t.Fatal("A failed load does not look like one:\n", r.Text())
	}
	r.Shot("broken-80")
}

func TestEarlyEndIsAFailure(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Work")
	r.Keys("x")
	r.See("before it said how this ended")
	r.Keys("c")
	r.See("All of it was copied.")
}

func TestMovingReloadsWhatShows(t *testing.T) {
	r := start(t, harness.Options{Joins: true})
	r.Go("Stored chats")
	r.See("Stored:")
	if _, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Create(context.Background(), &sessionsv1.CreateRequest{Title: "Only here", Directory: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	r.See("Stored: Only here") // The server's signal alone reloads it.
	r.Save(harness.Other(t))
	r.Gone("Only here")
	r.See("Stored:")
	if !r.Shows("127.0.0.1") {
		t.Fatal("The header does not name the server:\n", r.Text())
	}
	r.Shot("moved-144")
}

func TestRequestDoesNotTakeTheKeyboard(t *testing.T) {
	model := harness.NewModel(t)
	model.On("RISK", harness.Say{Tool: "terminal", Args: map[string]any{"command": "rm -rf /tmp/icebath-harness-nothing-here"}}, harness.Say{Text: "It is done."})
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// The window owns the chat, as it owns one it started. Reading back goes through the other client.
	own := r.Link.Client().Conn()
	made, err := sessionsv1connect.NewSessionServiceClient(own).Create(ctx, &sessionsv1.CreateRequest{Title: "Risky chat", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	session := made.GetSession().GetId()
	agent := agentv1connect.NewAgentServiceClient(r.Conn)
	waiting := func() bool {
		live, err := agent.Live(ctx, &agentv1.LiveRequest{})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range live.GetSessions() {
			if s.GetSessionId() == session {
				return s.GetWaiting()
			}
		}
		return false
	}
	r.Type("I am writ")
	if _, err := agentv1connect.NewAgentServiceClient(own).Send(ctx, &agentv1.SendRequest{SessionId: session, Text: "RISK", RequestId: "one"}); err != nil {
		t.Fatal(err)
	}
	r.See("1 waiting")
	if at := r.Focus(); at != "textbox Message" {
		t.Fatalf("The request took the focus: %s.", at)
	}
	r.Type("ing")
	r.Keys("enter")
	r.See("Sent: I am writing")
	if !waiting() {
		t.Fatal("Enter in the field answered the request.")
	}
	// A notice in a small window stands under the header, which still says that something waits.
	r.Resize(harness.Small)
	r.Act(func() {
		r.Link.Tell(link.Notice{Tone: link.Broke, Title: "Something broke", Body: "It says what in a few words."})
	})
	r.See("Something broke")
	if top := strings.SplitN(r.Text(), "\n", 2)[0]; !strings.Contains(top, "1 waiting") || !strings.Contains(top, "Search") {
		t.Fatalf("The notice covers the header:\n%s", r.Text())
	}
	r.Shot("notice-waiting-80")
	r.Resize(harness.Wide)
	r.Keys("alt+r")
	r.See("rm -rf")
	r.Shot("approval-144")
	r.Keys("enter", "enter")
	if !waiting() {
		t.Fatal("A stray Enter answered the request as it opened.")
	}
	r.Resize(harness.Small)
	r.Advance(100 * time.Millisecond)
	r.Shot("approval-80")
	r.TabTo("button", "Deny")
	r.Keys("n")
	r.Until("the request to be answered", func() bool { return !waiting() })
	r.Gone("1 waiting")
	r.Gone("rm -rf")
	if at := r.Focus(); at != "textbox Message" {
		t.Fatalf("The field should have the focus again, not %s.", at)
	}
}

func TestEveryListedCommandOpensAPageOrAnswers(t *testing.T) {
	r := start(t, harness.Options{})
	listed, err := slashv1connect.NewSlashServiceClient(r.Conn).List(context.Background(), &slashv1.ListRequest{Surface: icebath.KindTUI})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := shell.New(places()...)
	if err != nil {
		t.Fatal(err)
	}
	taken := 0
	for _, k := range listed.GetCommands() {
		if k.GetUiAction().GetKind() != slashv1.UiActionKind_UI_ACTION_KIND_OPEN_VIEW {
			continue
		}
		if page, ok := registry.Target(k.GetUiAction().GetTarget()); ok {
			taken++
			if page.ID != "chat" {
				t.Errorf("/%s opens %s, which does not claim it.", k.GetName(), page.ID)
			}
		}
	}
	if taken == 0 {
		t.Error("/resume opens nothing.")
	}
	// A command no page claims is said in the conversation.
	r.Keys("ctrl+k")
	r.Type("/version")
	r.See("Show the icebath version")
	r.Keys("enter")
	r.See("Sent: /version")
}

func TestSearchFindsSettingsAndChats(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	made, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Create(ctx, &sessionsv1.CreateRequest{Title: "Cold chat", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	id := made.GetSession().GetId()
	if _, err := agentv1connect.NewAgentServiceClient(r.Conn).Send(ctx, &agentv1.SendRequest{SessionId: id, Text: "How thick is a glacier?", RequestId: "one"}); err != nil {
		t.Fatal(err)
	}
	r.Until("the model to be asked", func() bool { return len(model.Asked()) == 1 })
	r.Keys("ctrl+k")
	r.Type("glacier")
	r.Until("the chat in the search", func() bool { return strings.Contains(r.Text(), "How thick is a") }) // The rail names it all the time.
	r.Keys("enter")
	r.See("Sent: " + id)

	r.Keys("ctrl+k")
	r.Type("time zone")
	r.See("Time zone")
	r.Shot("palette-settings")
	r.Keys("enter")
	r.See("Editing general.timezone")

	// A name is found too, and what is nowhere finds nothing, not every command there is.
	r.Keys("ctrl+k")
	r.Type("cold ch")
	r.See("How thick is a glacier?") // The rail shows the name all the time.
	r.Keys("enter")
	r.See("Sent: " + id)
	r.Keys("ctrl+k")
	r.Type("zzqx nowhere")
	r.Until("the search to end without a result", func() bool { return r.Shows("zzqx nowhere") && !r.Shows("Dark or light") && !r.Shows("Loading") })
	r.Advance(500 * time.Millisecond)
	if r.Shows("Dark or light") || r.Shows("Quit") {
		t.Fatalf("Words that match nothing list the commands:\n%s", r.Text())
	}
	r.Shot("palette-nothing")
}

func TestThemeIsKept(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	dark := r.Screen().At(style.Point{})
	r.Keys("alt+t")
	r.Advance(200 * time.Millisecond)
	if r.Screen().At(style.Point{}) == dark {
		t.Fatal("Alt+T changed nothing.")
	}
	r.Shot("light-80")
}

func TestRegistryRefusesTwoClaims(t *testing.T) {
	twice := places()
	twice[1].Pages[0].Targets = []string{"/Resume"}
	if _, err := shell.New(twice...); err == nil {
		t.Fatal("Two pages claimed one target.")
	}
	if _, err := shell.New(); err == nil {
		t.Fatal("A window without a page was accepted.")
	}
	sheets := places()
	for i := range 2 {
		sheets[i].Sheets = map[link.Need]shell.Sheet{link.NeedSignIn: func(link.Wanted, func(bool)) element.Node { return nil }}
	}
	if _, err := shell.New(sheets...); err == nil {
		t.Fatal("Two places brought a sheet for one need.")
	}
	sheets[1].Sheets = map[link.Need]shell.Sheet{link.NeedModel: sheets[0].Sheets[link.NeedSignIn]}
	if _, err := shell.New(sheets...); err != nil {
		t.Fatalf("Two places brought sheets for different needs: %v", err)
	}
}

func TestQuitAsksOnce(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.Keys("ctrl+c")
	r.See("Quit icebath?")
	r.Keys("n")
	r.Gone("Quit icebath?")
}

func TestQuestionsAreAnswered(t *testing.T) {
	model := harness.NewModel(t)
	model.On("ASK", harness.Say{Tool: "clarify", Args: map[string]any{"questions": []any{
		map[string]any{"question": "Which color should it be?", "choices": []any{"Glacier blue", "Crimson"}},
		map[string]any{"question": "What should it be called?"},
	}}}, harness.Say{Text: "Thank you."})
	r := start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	own := r.Link.Client().Conn()
	made, err := sessionsv1connect.NewSessionServiceClient(own).Create(ctx, &sessionsv1.CreateRequest{Title: "Curious chat", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agentv1connect.NewAgentServiceClient(own).Send(ctx, &agentv1.SendRequest{SessionId: made.GetSession().GetId(), Text: "ASK", RequestId: "one"}); err != nil {
		t.Fatal(err)
	}
	r.See("1 waiting")
	r.Keys("alt+r")
	r.See("Which color should it be?")
	r.Shot("questions-80")
	r.TabTo("radiogroup", "")
	r.Keys("down", "down")
	r.TabTo("button", "Answer")
	r.Keys("enter")
	r.See("What should it be called?")
	r.TabTo("textbox", "Your answer")
	r.Type("Bergy")
	r.Keys("enter")
	r.Until("the agent to have the answers", func() bool { return len(model.Told()) == 1 })
	if told := model.Told()[0]; !strings.Contains(told, "Crimson") || !strings.Contains(told, "Bergy") {
		t.Fatalf("The agent was told %s.", told)
	}
	r.Gone("waiting")
}

// shown draws requests that an isolated server has no way to raise, so their looks are seen and every answer is reached.
var shown = component.View(func(*state.Ctx) element.Node {
	return component.ScrollView(component.ScrollViewProps{Style: ui.Fill}, component.Col(component.Props{Gap: 1},
		shell.Request(link.Request{Key: "edits", Approval: &agentv1.Approval{Id: "1", Reason: "It changes how the server is reached.", SmartDenied: true,
			Choices: []*agentv1.Choice{{Value: "once", Label: "Allow once"}, {Value: "deny", Label: "Deny"}},
			Edits: []*agentv1.Edit{{Path: "/srv/icebath/config.yaml", Before: new("address: 127.0.0.1:7433\n"), After: new("address: 0.0.0.0:7433\n")},
				{Path: "/srv/icebath/.env", After: new("KEY=1\n")}}}}),
		shell.Request(link.Request{Key: "sudo", Sudo: &terminalv1.SudoAsk{Id: "2", Command: "sudo apt install jq", Again: true}}),
		shell.Request(link.Request{Key: "secret", Secret: &skillsv1.SecretAsk{Id: "4", Skill: "weather", Variable: "WEATHER_KEY", Prompt: "The key of your weather service."}}),
		shell.Request(link.Request{Key: "code", Code: &browserv1.CodeAsk{Id: "5", Site: "shop.example", Hint: "Sent to a phone that ends in 12."}}),
		shell.Request(link.Request{Key: "account", Account: &agentv1.AccountExhausted{ProviderTitle: "Acme", Words: "The account Main is out of credit until 5 PM.",
			Remedies: []*agentv1.Remedy{{Kind: agentv1.RemedyKind_REMEDY_KIND_WAIT_RESET, Label: "Send it again at 5 PM", About: "Waits for the reset."}}}}),
		shell.Request(link.Request{Key: "device", Device: &link.Device{DeviceConsent: icebath.DeviceConsent{Tool: "terminal", Summary: "List files", Detail: "ls -la", Hidden: true}}}),
		shell.Request(link.Request{Key: "link", Connection: &mcpv1.Operation{Id: "3", Targets: []*mcpv1.Target{
			{Name: "linear", State: "pending", Instructions: "Give it a key.", Launch: &mcpv1.Launch{Kind: "remote", Target: "https://mcp.linear.app"},
				Required: []*mcpv1.EnvSpec{{Name: "LINEAR_KEY", Prompt: "Linear key", Secret: true, Required: true}}}, {Name: "files", State: "connected", Resolved: true}}}})))
})

func TestRequestsShowEverythingTheyDo(t *testing.T) {
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t", Pages: []shell.Page{page("shown", "Requests", plain(shown))}}}})
	r.See("2 files")
	r.See("/srv/icebath/config.yaml")
	r.See("/srv/icebath/.env")
	r.See("The reviewer flagged this as dangerous.")
	for _, control := range [][2]string{{"button", "Deny"}, {"textbox", "Password"}, {"button", "Do not run it"}, {"textbox", "WEATHER_KEY"}, {"button", "Skip"},
		{"textbox", "Code"}, {"button", "Send it again at 5 PM"}, {"button", "Allow for this chat"}, {"textbox", "Linear key"},
		{"button", "Connect"}, {"button", "Skip"}, {"button", "Go on without the rest"}} {
		r.TabTo(control[0], control[1])
	}
	r.Shot("requests-144")
}

// TestABrokenReadKeepsTheKeyboard reads a list again without success while the person is in it. The list stays with the focus and the row
// they were on, under a line that says it may be out of date, and that line goes when a read succeeds.
func TestABrokenReadKeepsTheKeyboard(t *testing.T) {
	var broken atomic.Bool
	var again func()
	fruits := component.New(func(c *state.Ctx, items []string) element.Node {
		list := state.UseRef(c, component.ListHandle{})
		ui.UseArrival(c, func() ui.Target { return list.Current })
		at, move := state.UseState(c, "")
		return element.Fragment(component.Text("On "+at), component.List(component.ListProps[string]{Ref: list, Label: "Fruit", Items: items,
			ItemKey: func(s string) string { return s }, Selected: state.Bind(at, move)}))
	})
	view := component.View(func(c *state.Ctx) element.Node {
		read := link.Load(c, func(context.Context, link.Conn) ([]string, error) {
			if broken.Load() {
				return nil, errors.New("The orchard is closed.")
			}
			return []string{"Apple", "Banana", "Cherry"}, nil
		})
		again = read.Reload
		return ui.Page(nil, ui.Show(read, func(items []string) element.Node { return fruits(items) }))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.Until("the keyboard in the list", func() bool { return r.Focus() == "listbox Fruit" })
	r.Keys("down", "down")
	r.See("On Banana")
	for _, state := range []bool{true, false} {
		broken.Store(state)
		r.Act(again)
		r.Until("the read to end", func() bool { return r.Shows("This may be out of date. The orchard is closed.") == state })
		if at := r.Focus(); at != "listbox Fruit" || !r.Shows("On Banana") {
			t.Fatalf("With broken %v the focus is on %s:\n%s", state, at, r.Text())
		}
	}
}

// TestAPageKeepsItsNameOverALongItem opens an item with a long name. The place and the page keep their names, and the item's is cut, with a
// mark where.
func TestAPageKeepsItsNameOverALongItem(t *testing.T) {
	const long = "A browser that calls itself by sixty characters, all of these"
	looks(t, "header-long-item", func(t *testing.T, o harness.Options, picture string) {
		var open func(key, name string)
		view := component.View(func(c *state.Ctx) element.Node { open = state.Use(c, ui.Here).Open; return component.Text("The page") })
		o.Places = []shell.Place{{ID: "system", Title: "System", Letter: "s", Pages: []shell.Page{page("connection", "Connection", plain(view))}}}
		r := harness.Start(t, o)
		r.Act(func() { open("one", long) })
		header := func() string { return strings.SplitN(r.Text(), "\n", 2)[0] }
		r.Until("the item in the header", func() bool { return strings.Contains(header(), "System / Connection / A browser") })
		if strings.Contains(header(), long) || !strings.Contains(header(), "…") || !strings.Contains(header(), "Search") {
			t.Fatalf("The header is %q.", header())
		}
		r.Shot(picture)
	})
}

// TestTheHeaderNamesWhatIsOpen opens an item on a page whose title is longer than the line. The title is cut, and the item's name is whole.
func TestTheHeaderNamesWhatIsOpen(t *testing.T) {
	var here ui.Trail
	view := component.View(func(c *state.Ctx) element.Node {
		here = state.Use(c, ui.Here)
		shell.UseTitle(c, "Look at the project and tell me what it does and how it is built")
		return component.Text("Body")
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	line := func() string { return strings.SplitN(r.Text(), "\n", 2)[0] }
	r.Until("the title, cut with a mark", func() bool {
		return strings.Contains(line(), "Look at the project") && strings.Contains(line(), "…") && strings.Contains(line(), "Search")
	})
	r.Act(func() { here.Open("history", "History") })
	r.Until("the name of the item", func() bool {
		return strings.Contains(line(), "Look at the") && strings.Contains(line(), "… / History") && strings.Contains(line(), "Search")
	})
}

// TestLinksOpenThroughTheProgramsOpener opens the link of a server's action. It goes to the opener the window was given, one that is no web
// address goes nowhere, and one that does not open is there to copy.
func TestLinksOpenThroughTheProgramsOpener(t *testing.T) {
	var nav shell.Nav
	view := component.View(func(c *state.Ctx) element.Node { nav = state.Use(c, shell.Current); return component.Text("The page") })
	open := func(r *harness.Rig, address string) {
		r.Act(func() {
			nav.Act(&slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION, Target: icebath.ActionOpen, Argument: address})
		})
	}
	one := []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}
	r := harness.Start(t, harness.Options{Places: one})
	open(r, "https://example.com/sign-in")
	r.Until("the link to open", func() bool { return len(harness.Opened(t)) == 1 })
	open(r, "file:///etc/passwd")
	r.See("so it was not opened")
	if got := harness.Opened(t); len(got) != 1 || got[0] != "https://example.com/sign-in" {
		t.Fatalf("The window opened %q.", got)
	}
}

func TestALinkThatDoesNotOpenIsShown(t *testing.T) {
	var nav shell.Nav
	view := component.View(func(c *state.Ctx) element.Node { nav = state.Use(c, shell.Current); return component.Text("The page") })
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}},
		Browser: func(context.Context, string) error { return errors.New("No browser answered.") }})
	r.Act(func() {
		nav.Act(&slashv1.UiAction{Kind: slashv1.UiActionKind_UI_ACTION_KIND_CLIENT_ACTION, Target: icebath.ActionOpen, Argument: "https://example.com/"})
	})
	r.See("No browser answered.")
	r.See("Open it yourself: https://") // The notice breaks the address over two lines.
}

// TestBrowserKeepsTheKeyboardAsItFills has a list that a person looks at get its first item and lose its last one. The keyboard goes from
// the empty state to the list and back, and never to a person who is somewhere else.
func TestBrowserKeepsTheKeyboardAsItFills(t *testing.T) {
	var fill func([]string)
	view := component.View(func(c *state.Ctx) element.Node {
		items, set := state.UseState(c, []string{})
		fill = set
		return ui.Page([]element.Node{ui.Button(ui.Can("Elsewhere", "", func() {}), false)}, ui.Browse(ui.Browser[string]{Label: "Fruit", Items: items,
			Key: func(s string) string { return s }, Row: func(s string) ui.Row { return ui.Row{Name: s} },
			Detail: func(s string) element.Node { return component.Text("It is a " + s) }, Empty: ui.Empty("No fruit", "Nothing grew.", ui.Can("Plant a tree", "", func() {}))}))
	})
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			r := harness.Start(t, harness.Options{Size: size, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
			at := func(want string) {
				t.Helper()
				r.Until("the keyboard on "+want, func() bool { return strings.HasPrefix(r.Focus(), want) })
			}
			at("button Plant a tree")
			r.Act(func() { fill([]string{"Apple"}) })
			at("listbox Fruit")
			r.Act(func() { fill(nil) })
			at("button Plant a tree")
			r.TabTo("button", "Elsewhere")
			r.Act(func() { fill([]string{"Apple"}) })
			r.See("Apple")
			r.Advance(200 * time.Millisecond)
			at("button Elsewhere")
		})
	}
}

// TestAButtonKeepsTheKeyboardWhileAnotherRuns starts one action by its key while the keyboard is on the button of another, and answers the
// question it asks first. The button has the keyboard again, does nothing while the first runs, and works afterwards.
func TestAButtonKeepsTheKeyboardWhileAnotherRuns(t *testing.T) {
	hold := make(chan struct{})
	var ran atomic.Int32
	view := component.View(func(c *state.Ctx) element.Node {
		act := link.Do(c, link.Act[string]{Name: "Work", Ask: func(what string) *link.Question {
			if what == "quick" {
				return nil
			}
			return &link.Question{Title: "Work slowly?", Text: "It takes a while.", Yes: "Work"}
		}, Call: func(ctx context.Context, _ link.Conn, what string) (link.Outcome, error) {
			if what == "slow" {
				select {
				case <-hold:
				case <-ctx.Done():
				}
			} else {
				ran.Add(1)
			}
			return link.Outcome{}, nil
		}})
		slow, quick := ui.Do("Slow", "s", act, "slow"), ui.Do("Quick", "q", act, "quick")
		ui.UseCommands(c, slow, quick)
		return ui.Page(nil, ui.Buttons(false, slow, quick), component.Text("Waits: "+strconv.FormatBool(quick.Waits)))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.TabTo("button", "Quick")
	r.Keys("s")
	r.See("It takes a while.")
	r.Keys("y")
	r.See("Waits: true")
	r.Gone("It takes a while.")
	r.Shot("button-waits")
	r.Keys("enter", "q")
	r.Advance(300 * time.Millisecond)
	if r.Focus() != "button Quick" || ran.Load() != 0 {
		t.Fatalf("While another action runs the keyboard is on %s, and the action ran %d times.", r.Focus(), ran.Load())
	}
	close(hold)
	r.See("Waits: false")
	r.Keys("enter")
	r.Until("the action to run", func() bool { return ran.Load() == 1 })
	if r.Focus() != "button Quick" {
		t.Fatalf("The keyboard is on %s.", r.Focus())
	}
}

// TestAFailedReadTakesTheKeyboard comes to a page whose list cannot be read. The keyboard is on the button that reads it again, and goes
// to the list once that worked.
func TestAFailedReadTakesTheKeyboard(t *testing.T) {
	var broken atomic.Bool
	broken.Store(true)
	fruits := component.New(func(c *state.Ctx, items []string) element.Node {
		list := state.UseRef(c, component.ListHandle{})
		ui.UseArrival(c, func() ui.Target { return list.Current })
		return component.List(component.ListProps[string]{Ref: list, Label: "Fruit", Items: items})
	})
	view := component.View(func(c *state.Ctx) element.Node {
		read := link.Load(c, func(context.Context, link.Conn) ([]string, error) {
			if broken.Load() {
				return nil, errors.New("The orchard is closed.")
			}
			return []string{"Apple"}, nil
		})
		return ui.Page(nil, ui.Show(read, func(items []string) element.Node { return fruits(items) }))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See("The orchard is closed.")
	r.Until("the keyboard on the button", func() bool { return r.Focus() == "button Try again" })
	broken.Store(false)
	r.Keys("enter")
	r.Until("the keyboard in the list", func() bool { return r.Focus() == "listbox Fruit" })
}

// TestWrappedButtonsStandTogether gives a narrow place more commands than one row holds. The rows of buttons follow each other with no
// blank row between them.
func TestWrappedButtonsStandTogether(t *testing.T) {
	names := []string{"Alpha one", "Bravo two", "Charlie three", "Delta four", "Echo five", "Foxtrot six", "Golf seven"}
	view := component.View(func(*state.Ctx) element.Node {
		commands := make([]ui.Command, len(names))
		for i, name := range names {
			commands[i] = ui.Can(name, "", func() {})
		}
		return ui.Page(nil, component.Col(component.Props{Width: 40}, ui.Buttons(false, commands...)))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See(names[len(names)-1])
	r.Shot("buttons-wrapped")
	lines := strings.Split(r.Text(), "\n")
	first, last := -1, -1
	for i, line := range lines {
		if strings.Contains(line, names[0]) && first < 0 {
			first = i
		}
		if strings.Contains(line, names[len(names)-1]) {
			last = i
		}
	}
	if first < 0 || last <= first {
		t.Fatalf("The buttons should wrap over several rows, and stand on rows %d to %d:\n%s", first, last, r.Text())
	}
	for i := first; i <= last; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			t.Fatalf("Row %d between the rows of buttons is blank:\n%s", i, r.Text())
		}
	}
}

// TestLongWordsAreWhole shows an address longer than the window in each shape of ui that says something. Its end is on screen, since a part
// that is cut without a sign reads like the whole.
func TestLongWordsAreWhole(t *testing.T) {
	// One has places to break a line at, and one is a single word such as a token in an address.
	address := "/" + strings.Repeat("abcdefgh/", 8) + strings.Repeat("abcdefgh", 24) + "the-end"
	broken := component.View(func(c *state.Ctx) element.Node {
		return ui.Show(link.Load(c, func(context.Context, link.Conn) (string, error) {
			return "", errors.New("Nothing is at " + address + ".")
		}),
			func(string) element.Node { return nil })
	})
	for name, shape := range map[string]func() element.Node{
		"status": func() element.Node { return ui.Status(ui.Failed, "The file "+address) },
		"quiet":  func() element.Node { return ui.Quiet(address, ui.Prose) },
		"sheet": func() element.Node {
			return ui.Sheet(ui.Fact{Label: "Path", Value: address, State: ui.Good})
		},
		"note": func() element.Node {
			return ui.Sheet(ui.Fact{Label: "Path", Value: "short", Notes: []string{address}})
		},
		"failed": func() element.Node {
			return broken()
		},
		"empty": func() element.Node {
			return ui.Empty("Nothing", "Looked in "+address, ui.Can("Look again", "", func() {}))
		},
	} {
		t.Run(name, func(t *testing.T) {
			view := component.View(func(*state.Ctx) element.Node {
				return ui.Page(nil, component.Col(component.Props{Width: 40}, shape()))
			})
			r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
			whole := func() string { return strings.Join(strings.Fields(r.Text()), "") }
			r.Until("the end on screen", func() bool { return strings.Contains(whole(), "the-end") })
			r.Shot("long-" + name)
			for i, line := range strings.Split(r.Text(), "\n") {
				if wide := text.Width(strings.TrimRight(line, " ")); i > 0 && wide > 2+40 {
					t.Errorf("Line %d is %d cells past its column:\n%s", i, wide-2-40, r.Text())
				}
			}
		})
	}
}

// TestNothingIsAllowedUnseen opens an approval whose command does not fit, as one long word and as many lines. Its key allows nothing
// before the end of the command was on screen, and the dialog says how much is not.
func TestNothingIsAllowedUnseen(t *testing.T) {
	model := harness.NewModel(t)
	nowhere := filepath.Join(t.TempDir(), "nothing-here")
	var lines strings.Builder
	for i := range 60 {
		fmt.Fprintf(&lines, "echo step %d\n", i)
	}
	model.On("WORD", harness.Say{Tool: "terminal", Args: map[string]any{"command": "rm -rf " + nowhere + "/" + strings.Repeat("abcdefgh", 260) + "the-end"}}, harness.Say{Text: "It is done."})
	model.On("LINES", harness.Say{Tool: "terminal", Args: map[string]any{"command": "rm -rf " + nowhere + "\n" + lines.String() + "echo the-end"}}, harness.Say{Text: "It is done."})
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	own, held := r.Link.Client().Conn(), 0
	for _, size := range []style.Size{harness.Wide, harness.Small} {
		r.Resize(size)
		for _, kind := range []string{"WORD", "LINES"} {
			made, err := sessionsv1connect.NewSessionServiceClient(own).Create(ctx, &sessionsv1.CreateRequest{Directory: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := agentv1connect.NewAgentServiceClient(own).Send(ctx, &agentv1.SendRequest{SessionId: made.GetSession().GetId(), Text: kind, RequestId: kind + strconv.Itoa(size.W)}); err != nil {
				t.Fatal(err)
			}
			r.See("1 waiting")
			r.Keys("alt+r")
			r.See("rm -rf")
			r.Advance(300 * time.Millisecond)
			r.Shot("unseen-" + strings.ToLower(kind) + "-" + strconv.Itoa(size.W))
			end := func() bool { return strings.Contains(strings.Join(strings.Fields(r.Text()), ""), "the-end") }
			if r.Shows("once you saw") {
				held++
			}
			for pages := 0; r.Shows("once you saw"); pages++ {
				r.Keys("y", "s", "a", "enter")
				if len(r.Root().Read(r.Link.Waiting())) != 1 {
					t.Fatalf("After %d pages the command was allowed unseen.", pages)
				}
				if pages > 60 {
					t.Fatalf("Its end is never reached:\n%s", r.Text())
				}
				r.Keys("space")
			}
			if !end() {
				t.Fatalf("It can be allowed, and its end is not on screen:\n%s", r.Text())
			}
			r.Keys("y")
			r.Until("the answer to arrive", func() bool { return len(r.Root().Read(r.Link.Waiting())) == 0 })
		}
	}
	if held < 3 { // The long word fits a wide window.
		t.Fatalf("Only %d of the commands did not fit, so this proves too little.", held)
	}
}

// TestWhatIsJudgedHasToBeSeen reads an approval to its end and then shows another command under the same key. What was seen of the first does
// not count, a jump to the end does not count for the rows before it, and Read on leads back to them.
func TestWhatIsJudgedHasToBeSeen(t *testing.T) {
	long := func(what string, lines int) string {
		var b strings.Builder
		for i := range lines {
			fmt.Fprintf(&b, "%s step %d\n", what, i)
		}
		return b.String() + "echo end-of-" + what
	}
	var show func(string)
	view := component.View(func(c *state.Ctx) element.Node {
		command, set := state.UseState(c, long("first", 40))
		show = set
		return component.Col(component.Props{Height: 18}, shell.Request(link.Request{Key: "one", Approval: &agentv1.Approval{Id: "1", Command: command,
			Choices: []*agentv1.Choice{{Value: "once", Label: "Allow once"}, {Value: "deny", Label: "Deny"}}}}))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	allows := func() bool {
		for _, host := range r.Find(utility.Query{Role: "button"}) {
			if host.Label() == "Allow once" {
				return host.State()&style.Disabled == 0
			}
		}
		return false
	}
	read := func(end string) {
		t.Helper()
		if allows() {
			t.Fatalf("It can be allowed before %s was on screen:\n%s", end, r.Text())
		}
		for i := 0; !allows(); i++ {
			if i > 40 {
				t.Fatalf("It can never be allowed:\n%s", r.Text())
			}
			r.Keys("space")
		}
		if !r.Shows(end) {
			t.Fatalf("It can be allowed without %s on screen:\n%s", end, r.Text())
		}
	}
	r.See("first step 0")
	read("end-of-first")
	r.Act(func() { show(long("second", 80)) })
	r.See("second step 0")
	read("end-of-second")

	r.Act(func() { show(long("third", 80)) })
	r.See("third step 0")
	for _, host := range r.Find(utility.Query{Label: "What it does"}) {
		host.ScrollTo(style.Point{Y: 1000})
	}
	r.See("end-of-third")
	r.Advance(200 * time.Millisecond)
	if allows() {
		t.Fatalf("A jump to the end counts as having seen all of it:\n%s", r.Text())
	}
	r.Keys("space")
	r.See("third step 20") // The rows that were passed over.
	read("end-of-third")
}

// TestASudoPasswordWaitsForTheWholeCommand shows a command that is longer than the window. Until its end was on screen, the field takes nothing
// and nothing is sent. Another command under the same key starts over, without what was typed for the first.
func TestASudoPasswordWaitsForTheWholeCommand(t *testing.T) {
	long := func(what string) string {
		return "sudo sh -c '" + strings.Repeat("echo "+what+" step; ", 120) + "echo end-of-" + what + "'"
	}
	const sent = "It stopped waiting before your answer came" // The server does not know the request.
	var show func(string)
	view := component.View(func(c *state.Ctx) element.Node {
		command, set := state.UseState(c, long("first"))
		show = set
		return component.Col(component.Props{Height: 18}, shell.Request(link.Request{Key: "one", Sudo: &terminalv1.SudoAsk{Id: "1", Command: command}}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	open := func() bool {
		for _, host := range r.Find(utility.Query{Role: "textbox"}) {
			if host.Label() == "Password" {
				return host.State()&style.Disabled == 0
			}
		}
		return false
	}
	read := func(end string) {
		t.Helper()
		for i := 0; !open(); i++ {
			if i > 40 {
				t.Fatalf("The field never opens:\n%s", r.Text())
			}
			r.Type("frost")
			r.Keys("enter", "space")
		}
		if !strings.Contains(strings.Join(strings.Fields(r.Text()), ""), end) {
			t.Fatalf("The field opens without %s on screen:\n%s", end, r.Text())
		}
		if r.Shows("•") || r.Shows(sent) {
			t.Fatalf("The field took or sent something before the end was on screen:\n%s", r.Text())
		}
	}
	r.See("The password field opens once you saw it.")
	r.Shot("sudo-long-80")
	for _, host := range r.Find(utility.Query{Label: "What it does"}) {
		host.ScrollTo(style.Point{Y: 1000})
	}
	r.Advance(200 * time.Millisecond)
	if open() {
		t.Fatalf("A jump to the end counts as having seen all of it:\n%s", r.Text())
	}
	read("end-of-first")
	r.TabTo("textbox", "Password")
	r.Type("frost")
	r.See("•••••")
	r.Shot("sudo-open-80")
	r.Act(func() { show(long("second")) })
	r.Until("the field to close", func() bool { return !open() })
	r.Keys("enter")
	r.Gone("•")
	read("end-of-second")
	r.TabTo("textbox", "Password")
	r.Type("snow")
	r.Keys("enter")
	r.See(sent)

	r.Act(func() { show("sudo echo \u202eterces") })
	r.See("\\u202e")
	r.See("It holds hidden characters")
	r.Until("the short one to open at once", open)
}

// TestAPlaceCanAskForADecision draws a decision that is no request of the window. It follows the rule of an approval, also when it shows something
// else under the same name, and one that does not say what it is about is refused.
// TestADecisionKeepsWhatItsCallerSwitchedOff gives the card an answer its caller switched off, which grants nothing. It stays off while
// the end of what is judged was not on screen, and after it.
func TestADecisionKeepsWhatItsCallerSwitchedOff(t *testing.T) {
	command := strings.Repeat("echo line\n", 40) + "echo end"
	ran := ""
	view := component.View(func(c *state.Ctx) element.Node {
		install := ui.Can("Install", "i", func() { ran += "install" })
		install.Disabled = true
		return component.Col(component.Props{Height: 18}, shell.Judge(shell.Judged{About: "skill 1\x00" + command, Body: []element.Node{shell.CommandWhole(command)},
			Commands: []ui.Command{ui.Can("Allow", "y", func() { ran += "allow" }), install}, Grants: map[string]bool{"y": true}}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See("It can be allowed once you saw them.")
	r.Keys("i")
	if ran != "" {
		t.Fatalf("An answer its caller switched off ran before the end was on screen: %q.", ran)
	}
	for i := 0; ran == "" && i < 40; i++ {
		r.Keys("space", "i", "y")
	}
	if ran != "allow" {
		t.Fatalf("After reading it, the answers gave %q, and only Allow may run.\n%s", ran, r.Text())
	}
}

func TestAPlaceCanAskForADecision(t *testing.T) {
	long := func(what string) string { return strings.Repeat("echo "+what+"\n", 40) + "echo end-of-" + what }
	var show func(string)
	allowed := ""
	view := component.View(func(c *state.Ctx) element.Node {
		command, set := state.UseState(c, long("first"))
		show = set
		return component.Col(component.Props{Height: 18}, shell.Judge(shell.Judged{About: "room 1\x00" + command, Body: []element.Node{shell.CommandWhole(command)},
			Commands: []ui.Command{ui.Can("Allow", "y", func() { allowed += command[len(command)-6:] }), ui.Can("Deny", "n", func() { allowed += "no" })}, Grants: map[string]bool{"y": true}}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See("It can be allowed once you saw them.")
	r.Keys("y")
	if allowed != "" {
		t.Fatal("It was allowed before its end was on screen.")
	}
	for i := 0; allowed == "" && i < 40; i++ {
		r.Keys("space", "y")
	}
	if allowed != "-first" {
		t.Fatalf("Allowing it after reading it gave %q.\n%s", allowed, r.Text())
	}
	r.Act(func() { show(long("other")) })
	r.See("It can be allowed once you saw them.")
	r.Keys("y")
	if allowed != "-first" {
		t.Fatal("What was seen of the first counts for the second.")
	}
	r.Keys("n")
	if allowed != "-firstno" {
		t.Fatalf("Refusing it does not work at once: %q.", allowed)
	}
	for name, j := range map[string]shell.Judged{
		"without what it is about": {Commands: []ui.Command{ui.Can("Allow", "y", func() {})}, Grants: map[string]bool{"y": true}},
		"with an unknown grant":    {About: "one", Commands: []ui.Command{ui.Can("Allow", "y", func() {})}, Grants: map[string]bool{"a": true}},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("A decision %s is drawn.", name)
				}
			}()
			shell.Judge(j)
		}()
	}
}

// TestAConnectionIsAskedForWhereverThePersonIs has the agent ask for a connection in a conversation of this window while the window shows another
// page. The request waits like every other, and the agent waits for the answer.
func TestAConnectionIsAskedForWhereverThePersonIs(t *testing.T) {
	model := harness.NewModel(t)
	model.On("CONNECT", harness.Say{Tool: "manage_connections", Args: map[string]any{"action": "install", "connectors": []any{"crevasse"}}}, harness.Say{Text: "It is over."})
	catalog := t.TempDir()
	if err := os.MkdirAll(filepath.Join(catalog, "crevasse"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(catalog, "crevasse", "manifest.yaml"), []byte("manifest_version: 1\nname: crevasse\ndescription: Knows ice.\ntransport:\n  type: stdio\n  command: "+filepath.Join(catalog, "missing")+"\nauth:\n  type: none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(func(...element.Node) *element.Element { return component.Text("Another page") }))}}},
		Prepare: func(_ string, conn link.Conn) {
			model.Connect(t, conn)
			value, err := icebath.EncodeValue(catalog)
			if err == nil {
				_, err = configv1connect.NewConfigServiceClient(conn).Set(t.Context(), &configv1.SetRequest{Key: "tools.mcp.catalog_dir", Value: value, Consented: true})
			}
			if err != nil {
				t.Fatal(err)
			}
		}})
	r.See("Another page")
	own := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn())
	begun, err := own.Send(t.Context(), &agentv1.SendRequest{Text: "hello", Surface: icebath.KindTUI})
	if err != nil {
		t.Fatal(err)
	}
	r.Until("the conversation to be the window's and idle", func() bool {
		all := r.Root().Read(r.Link.Ongoing())
		return len(all) == 1 && all[0].GetMine() && !all[0].GetBusy() && len(model.Asked()) > 0
	})
	if _, err := own.Send(t.Context(), &agentv1.SendRequest{SessionId: begun.GetSessionId(), Text: "CONNECT", Surface: icebath.KindTUI}); err != nil {
		t.Fatal(err)
	}
	r.See("1 waiting")
	r.Keys("alt+r")
	r.See("Connect for the agent")
	r.See("crevasse")
	r.Shot("connection-elsewhere")
	r.TabTo("button", "Go on without the rest")
	r.Keys("enter")
	r.Gone("Connect for the agent")
	r.Until("the agent to go on", func() bool { return len(model.Told()) > 0 })
}

// TestAConnectionWaitsForAllItRuns shows a connection whose command is longer than the window. It cannot be connected before the end of it was on
// screen, and it can be skipped at once.
func TestAConnectionWaitsForAllItRuns(t *testing.T) {
	view := component.View(func(*state.Ctx) element.Node {
		return component.Col(component.Props{Height: 20}, shell.Request(link.Request{Key: "one", Connection: &mcpv1.Operation{Id: "1", Targets: []*mcpv1.Target{
			{Name: "glacier", State: "pending", Launch: &mcpv1.Launch{Kind: "stdio", Target: "measure " + strings.Repeat("--deep ", 160) + "--end-of-it", Cwd: "/srv/ice", Env: []string{"GLACIER_TOKEN"}}}}}}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	works := func(label string) bool {
		for _, host := range r.Find(utility.Query{Role: "button"}) {
			if host.Label() == label {
				return host.State()&style.Disabled == 0
			}
		}
		return false
	}
	r.See("It can be connected once you saw all of it.")
	r.Shot("connection-long-80")
	if works("Connect") || !works("Skip") || !works("Go on without the rest") {
		t.Fatalf("It can be connected unseen, or not be skipped:\n%s", r.Text())
	}
	for i := 0; !works("Connect"); i++ {
		if i > 40 {
			t.Fatalf("It can never be connected:\n%s", r.Text())
		}
		r.Keys("space")
	}
	for _, part := range []string{"--end-of-it", "# in /srv/ice", "# with GLACIER_TOKEN"} {
		if !r.Shows(part) {
			t.Errorf("It can be connected without %q on screen:\n%s", part, r.Text())
		}
	}
	r.Shot("connection-seen-80")
}

// TestNothingAPageHoldsCrossesToAnotherProfile opens an item, chooses a row, asks whether to delete it and moves the window to another profile. The page
// starts there from nothing, whenever its data arrives, and has the keyboard. Another language and a lost server change none of it.
func TestNothingAPageHoldsCrossesToAnotherProfile(t *testing.T) {
	var here ui.Trail
	var choose func(string)
	view := component.New(func(c *state.Ctx, v shell.Visit) element.Node {
		here = state.Use(c, ui.Here)
		chosen, set := state.UseState(c, "nothing")
		choose = set
		list := state.UseRef(c, component.ListHandle{})
		ui.UseArrival(c, func() ui.Target { return list.Current })
		return component.Col(component.Props{Style: ui.Fill},
			component.Text(fmt.Sprintf("In %s with item %q, opened for %q, about to delete %s", state.Use(c, state.Use(c, link.Current).Server()).Profile, here.Item, v.Argument, chosen)),
			component.List(component.ListProps[string]{Ref: list, Label: "Fruit", Items: []string{"Apple", "Banana"}}))
	})
	r := harness.Start(t, harness.Options{Joins: true, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", func(v shell.Visit) element.Node { return view(v) })}}}})
	if _, err := profilev1connect.NewProfileServiceClient(r.Conn).Create(t.Context(), &profilev1.CreateRequest{Name: "other"}); err != nil {
		t.Fatal(err)
	}
	first := r.Link.Here().Profile
	r.Act(func() { here.Open("banana", "Banana"); choose("Banana") })
	r.See("In " + first + " with item \"banana\", opened for \"\", about to delete Banana")
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(t.Context(), &configv1.SetRequest{Key: "language.use", Value: "de", Consented: true}); err != nil {
		t.Fatal(err)
	}
	r.Until("the language", func() bool { return r.Link.Here().Language == "de" })
	r.Advance(200 * time.Millisecond)
	r.See("In " + first + " with item \"banana\", opened for \"\", about to delete Banana")
	if err := r.Link.Switch(t.Context(), "other"); err != nil {
		t.Fatal(err)
	}
	r.See("In other with item \"\", opened for \"\", about to delete nothing")
	r.Until("the keyboard in the list", func() bool { return r.Focus() == "listbox Fruit" })
	r.Keys("esc")
	if r.Shows("banana") {
		t.Fatalf("Esc leads back to an item of the first profile:\n%s", r.Text())
	}
}

// TestARequestOfAnotherProfileShows has the server ask for a password in a profile the window does not work in, for a conversation that is on
// screen. The programs do nothing: this sudo only writes down that it ran.
func TestARequestOfAnotherProfileShows(t *testing.T) {
	id := ""
	view := component.View(func(c *state.Ctx) element.Node {
		now, set := state.UseState(c, false)
		link.Session(c, "other", map[bool]string{true: id}[now])
		return ui.Button(ui.Can("Show it", "", func() { set(true) }), false)
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}},
		Prepare: func(_ string, conn link.Conn) {
			if _, err := profilev1connect.NewProfileServiceClient(conn).Create(t.Context(), &profilev1.CreateRequest{Name: "other"}); err != nil {
				t.Fatal(err)
			}
			made, err := sessionsv1connect.NewSessionServiceClient(conn).Create(t.Context(), &sessionsv1.CreateRequest{Profile: "other", Directory: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			id = made.GetSession().GetId()
		}})
	bin := t.TempDir()
	for name, text := range map[string]string{"sudo": "case \"$1\" in -n) echo 'sudo: a password is required' >&2; exit 1;; -k|-K) exit 0;; esac\necho ran >> \"${0%/*}/ran\"\n", "pacman": "exit 1\n"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	r.TabTo("button", "Show it")
	r.Keys("enter")
	over := make(chan error, 1)
	r.Advance(300 * time.Millisecond)
	go func() {
		_, err := agentv1connect.NewAgentServiceClient(r.Conn).Command(t.Context(), &agentv1.CommandRequest{Profile: "other", SessionId: id, Line: "/desktop install"})
		over <- err
	}()
	r.See("1 waiting")
	r.Keys("alt+r")
	r.See("Password for sudo")
	r.Until("the keyboard in the field", func() bool { return r.Focus() == "textbox Password" })
	r.Shot("sudo-other-profile")
	r.TabTo("button", "Do not run it")
	r.Keys("enter")
	r.Gone("Password for sudo")
	select {
	case err := <-over:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Minute):
		t.Fatal("The server still waits for the answer.")
	}
	if _, err := os.Stat(filepath.Join(bin, "ran")); err == nil {
		t.Fatal("It ran although the person declined.")
	}
}

// TestWhatWasNotLaidOutWasNotSeen draws an approval where there is no room for any of it.
func TestWhatWasNotLaidOutWasNotSeen(t *testing.T) {
	view := component.View(func(c *state.Ctx) element.Node {
		return component.Col(component.Props{Height: 1, Overflow: style.OverflowHidden}, component.Text("Above"), shell.Request(link.Request{Key: "one", Approval: &agentv1.Approval{Id: "1", Command: "rm -rf /srv",
			Choices: []*agentv1.Choice{{Value: "once", Label: "Allow once"}, {Value: "deny", Label: "Deny"}}}}))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See("Above")
	r.Advance(300 * time.Millisecond)
	for _, host := range r.Find(utility.Query{Role: "button"}) {
		if host.Label() == "Allow once" && host.State()&style.Disabled == 0 {
			t.Fatalf("A command nobody could see can be allowed:\n%s", r.Text())
		}
	}
}

// TestANoticeLeavesTheFieldFree has a notice arrive while the person writes in the conversation in a small window. The line they write in stays
// whole, and so does the header.
func TestANoticeLeavesTheFieldFree(t *testing.T) {
	view := component.View(func(c *state.Ctx) element.Node { // A conversation has its field at the bottom.
		value, set := state.UseState(c, "")
		return component.Col(component.Props{Style: ui.Fill}, component.Col(component.Props{Style: ui.Fill}, component.Text("Said before")),
			component.Input(component.InputProps{Label: "Message", AutoFocus: true, Value: state.Bind(value, set)}), component.Text("What holds here"))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{{ID: "one", Title: "One", Console: true, View: plain(view)}}}}})
	r.Until("the keyboard in the field", func() bool { return r.Focus() == "textbox Message" })
	words := "a message that is as long as the line it stands in, up to its very end"
	r.Type(words)
	r.See(words)
	header := strings.SplitN(r.Text(), "\n", 2)[0]
	r.Act(func() {
		r.Link.Tell(link.Notice{Tone: link.Warned, Title: "Something happened", Body: "It takes a few words to say what it was, so the notice has more than one line."})
	})
	r.See("Something happened")
	r.Shot("notice-80")
	if !r.Shows(words) || strings.SplitN(r.Text(), "\n", 2)[0] != header {
		t.Fatalf("The notice covers the field or the header:\n%s", r.Text())
	}
}

// TestANoticeLeavesTheDetailFree has a failure arrive on a page with a list and a detail beside it. The name and the state of what the person
// looks at stay whole.
func TestANoticeLeavesTheDetailFree(t *testing.T) {
	view := component.View(func(c *state.Ctx) element.Node {
		return ui.Browse(ui.Browser[string]{Label: "Fruit", Items: []string{"Apple"}, Key: func(s string) string { return s },
			Row: func(s string) ui.Row {
				return ui.Row{State: ui.Failed, Name: s, Status: "It fell from the tree in the night"}
			},
			Detail: func(s string) element.Node { return component.Text("About the apple") }})
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.See("About the apple")
	falls := strings.Count(r.Text(), "It fell from the tree in the night")
	r.Act(func() {
		r.Link.Tell(link.Notice{Tone: link.Broke, Title: "Something broke", Body: "It takes a few words to say what it was, so the notice has more than one line."})
	})
	r.See("Something broke")
	if strings.Count(r.Text(), "It fell from the tree in the night") != falls || !r.Shows("About the apple") {
		t.Fatalf("The notice covers what the page shows:\n%s", r.Text())
	}
}

// TestNoNoticeOverAQuestion has a notice on screen and another arrive while the window asks something in a small window. The question is free of
// both, and both show once it is answered.
func TestNoNoticeOverAQuestion(t *testing.T) {
	ask := "Clear what blocks it, then delete it?"
	why := "A reply is still running in this conversation, and deleting it stops that reply for good."
	view := component.View(func(c *state.Ctx) element.Node {
		act := link.Do(c, link.Act[struct{}]{Name: "Delete", Ask: func(struct{}) *link.Question {
			return &link.Question{Title: ask, Text: why, Yes: "Delete", Danger: true}
		},
			Call: func(context.Context, link.Conn, struct{}) (link.Outcome, error) { return link.Outcome{}, nil }})
		run := ui.Do("Delete", "x", act, struct{}{})
		ui.UseCommands(c, run)
		return ui.Page(nil, ui.Buttons(false, run))
	})
	for name, console := range map[string]bool{"page": false, "conversation": true} {
		t.Run(name, func(t *testing.T) {
			r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{{ID: "one", Title: "One", Console: console, View: plain(view)}}}}})
			tell := func(title string) {
				r.Act(func() {
					r.Link.Tell(link.Notice{Tone: link.Broke, Title: title, Body: "It takes a few words to say what it was, so the notice has more than one line."})
				})
			}
			whole := func(text string) bool { return strings.Contains(strings.Join(strings.Fields(r.Text()), " "), text) }
			tell("The first one")
			r.See("The first one")
			r.Keys("x")
			r.Until("the question, free of the notice", func() bool { return whole(ask) && whole(why) && !r.Shows("The first one") })
			tell("The second one")
			r.Advance(500 * time.Millisecond)
			if !whole(ask) || !whole(why) || r.Shows("The second one") {
				t.Fatalf("A notice covers the question:\n%s", r.Text())
			}
			r.Shot("notice-question-80")
			r.Keys("n")
			// The conversation shows one at a time in a small window, and the next when the person closes it.
			first, second := func() bool { return r.Shows("The first one") }, func() bool { return r.Shows("The second one") }
			r.Until("the notices once the question is gone", func() bool { return !whole(ask) && (first() && second() || console && first() != second()) })
			r.Advance(5 * time.Minute)
			if !first() && !second() || !console && !(first() && second()) {
				t.Fatalf("A failure went away by itself:\n%s", r.Text())
			}
			if console {
				showed := first()
				b := r.Screen()
				for y := range b.H {
					if before, _, found := strings.Cut(b.Row(y), "✕"); found {
						r.ClickAt(style.Point{X: len([]rune(before)), Y: y})
						break
					}
				}
				r.Until("the other one", func() bool { return first() != showed && second() == showed })
			}
		})
	}
}

// TestAFailureThatClosesItsDialogIsSaid has a dialog go away because of the very failure that a notice reports. The notice shows then, and stays
// until it is dismissed.
func TestAFailureThatClosesItsDialogIsSaid(t *testing.T) {
	var fail func()
	view := component.View(func(c *state.Ctx) element.Node {
		l := state.Use(c, link.Current)
		open, show := state.UseState(c, true)
		fail = func() {
			l.Tell(link.Notice{Tone: link.Broke, Title: "The server went away"})
			show(false)
		}
		if !open {
			return component.Text("The page")
		}
		return ui.Dialog(component.DialogProps{Title: "Name it", Open: state.Bind(true, show)}, component.Input(component.InputProps{Label: "Name", AutoFocus: true}))
	})
	r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(view))}}}})
	r.Until("the dialog", func() bool { return r.Focus() == "textbox Name" })
	r.Act(func() { fail() })
	r.See("The server went away")
	r.Gone("Name it")
	r.Advance(5 * time.Minute)
	if !r.Shows("The server went away") {
		t.Fatalf("The failure went away by itself:\n%s", r.Text())
	}
}

// orchard is a Browser over the profiles of the server, whose letters make and remove them, so a letter that was meant as text leaves a
// trace on the server. A bare one shows none of them, as before the first.
var orchard = component.New(func(c *state.Ctx, bare bool) element.Node {
	copying, show := state.UseState(c, "")
	said, say := state.UseState(c, "nothing")
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*profilev1.Profile, error) {
		all, err := profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
		return all.GetProfiles(), err
	})
	create := link.Do(c, link.Act[string]{Name: "Copy", Done: func(string, link.Outcome) { show(""); listed.Reload() }, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		_, err := profilev1connect.NewProfileServiceClient(conn).Create(ctx, &profilev1.CreateRequest{Name: name})
		return link.Outcome{}, err
	}})
	var dialog element.Node
	if copying != "" {
		dialog = ui.Dialog(component.DialogProps{Title: "Copy " + copying, Open: state.Bind(true, func(bool) { show("") })},
			component.Form(component.FormProps[string]{Action: create.Submit, Field: component.Field[string]{Value: state.Default(copying + "-copy")}, Render: func(name state.Binding[string]) element.Node {
				return component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Name", AutoFocus: true}, Value: name}}})
			}}))
	}
	return component.Col(component.Props{Style: ui.Fill}, component.Text("Ran "+said), ui.Show(listed, func(all []*profilev1.Profile) element.Node {
		if bare {
			all = nil
		}
		return ui.Browse(ui.Browser[*profilev1.Profile]{Label: "profiles", Items: all, Key: (*profilev1.Profile).GetName, Row: func(p *profilev1.Profile) ui.Row { return ui.Row{Name: p.GetName()} },
			Detail: func(p *profilev1.Profile) element.Node { return component.Text("All about " + p.GetName()) },
			Commands: func(p *profilev1.Profile) []ui.Command {
				return []ui.Command{ui.Can("Switch", "", func() { say("switch") }), ui.Can("Copy", "c", func() { say("copy"); show(p.GetName()) }), ui.Can("Open", "o", func() { say("open") }),
					ui.Can("Start", "s", func() { say("start") })}
			},
			Page:  []ui.Command{ui.Can("New", "n", func() { say("new"); show("new") })},
			Empty: ui.Empty("No profiles", "There is none yet.", ui.Can("Make the first one", "", func() { say("first"); show("first") }))})
	}), dialog)
})

// TestSlashReachesTheFilterFromAnywhere types / and a name while the keyboard is on a button of the detail, while it is nowhere, and while
// an item is open in a narrow window. The name goes into the filter each time, and none of its letters runs the command it is the key of.
func TestSlashReachesTheFilterFromAnywhere(t *testing.T) {
	prepare := func(_ string, conn link.Conn) {
		if _, err := profilev1connect.NewProfileServiceClient(conn).Create(t.Context(), &profilev1.CreateRequest{Name: "contracts"}); err != nil {
			t.Fatal(err)
		}
	}
	begin := func(t *testing.T, size style.Size) *harness.Rig {
		r := harness.Start(t, harness.Options{Size: size, Prepare: prepare, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", func(shell.Visit) element.Node { return orchard(false) })}}}})
		r.See("contracts")
		r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox profiles" })
		return r
	}
	// typed presses / and types a name with nothing in between, as a person does, and checks where it went.
	typed := func(t *testing.T, r *harness.Rig) {
		t.Helper()
		r.Press("/")
		r.Type("contracts")
		if got := r.Focused(); got == nil || got.Role() != "searchbox" || !strings.Contains(got.Text(), "contracts") {
			t.Fatalf("The name should be in the filter, and the keyboard is on %s:\n%s", r.Focus(), r.Text())
		}
		r.Keys("enter")
		r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox profiles" })
		if rows := r.Find(utility.Query{Role: "option"}); len(rows) != 1 || rows[0].Label() != "contracts" {
			t.Fatalf("The list should show contracts alone, not %d rows:\n%s", len(rows), r.Text())
		}
		if !r.Shows("Ran nothing") || len(r.Find(utility.Query{Role: "dialog"})) > 0 {
			t.Fatalf("A letter of the name ran a command:\n%s", r.Text())
		}
		all, err := profilev1connect.NewProfileServiceClient(r.Conn).List(t.Context(), &profilev1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if len(all.GetProfiles()) != 2 {
			t.Fatalf("The server should have the two profiles it had, not %d.", len(all.GetProfiles()))
		}
	}
	t.Run("button", func(t *testing.T) {
		r := begin(t, harness.Wide)
		r.TabTo("button", "Copy")
		typed(t, r)
	})
	t.Run("nowhere", func(t *testing.T) {
		r := begin(t, harness.Wide)
		r.Act(func() { r.Focused().Blur() })
		if at := r.Focus(); at != "nothing" {
			t.Fatalf("The keyboard should be nowhere, not on %s.", at)
		}
		typed(t, r)
	})
	t.Run("open", func(t *testing.T) {
		r := begin(t, harness.Small)
		r.Keys("enter")
		r.See("All about default")
		typed(t, r)
		// Esc leaves the filter, and then goes back to the item.
		r.Keys("esc", "esc")
		r.See("All about default")
		r.Keys("esc")
		r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox profiles" })
	})
	t.Run("empty", func(t *testing.T) {
		for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
			t.Run(name, func(t *testing.T) {
				r := harness.Start(t, harness.Options{Size: size, Prepare: prepare, Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{
					page("one", "One", func(shell.Visit) element.Node { return orchard(true) })}}}})
				r.Until("the button to have the keyboard", func() bool { return r.Focus() == "button Make the first one" })
				r.Press("/")
				r.Type("new")
				if got := r.Focused(); got == nil || got.Role() != "searchbox" || !strings.Contains(got.Text(), "new") {
					t.Fatalf("The word should be in the filter, and the keyboard is on %s:\n%s", r.Focus(), r.Text())
				}
				if !r.Shows("Ran nothing") || !r.Shows("No profiles") || len(r.Find(utility.Query{Role: "dialog"})) > 0 {
					t.Fatalf("The empty state should stand under the filter, and nothing should have run:\n%s", r.Text())
				}
				all, err := profilev1connect.NewProfileServiceClient(r.Conn).List(t.Context(), &profilev1.ListRequest{})
				if err != nil {
					t.Fatal(err)
				}
				if len(all.GetProfiles()) != 2 {
					t.Fatalf("The server should have the two profiles it had, not %d.", len(all.GetProfiles()))
				}
				r.Keys("esc")
				r.Until("the button to have the keyboard again", func() bool { return r.Focus() == "button Make the first one" })
				if len(r.Find(utility.Query{Role: "searchbox"})) > 0 {
					t.Fatalf("The filter should be gone:\n%s", r.Text())
				}
			})
		}
	})
}

// TestGoingToThePageThatShows picks the page a person is on from the search and from the rail. What had the keyboard has it again, a draft
// and its cursor stay, and Esc goes where it went before.
func TestGoingToThePageThatShows(t *testing.T) {
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("first", "First", plain(chats)),
		page("fruit", "Fruit", plain(fruit)), page("talk", "Talk", func(v shell.Visit) element.Node { return talk(v) })}}}})
	header := func() string { return strings.SplitN(r.Text(), "\n", 2)[0] }
	again := func(title, want string) {
		t.Helper()
		before := r.Focused()
		r.Go(title)
		r.Advance(200 * time.Millisecond)
		if got := r.Focused(); got == nil || got != before {
			t.Fatalf("Going to %s from itself should leave the keyboard on %s, not on %s:\n%s", title, want, r.Focus(), r.Text())
		}
	}
	r.See("Stored:")
	r.Go("Fruit")
	r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Fruit" })
	again("Fruit", "the list")
	r.TabTo("button", "Peel")
	again("Fruit", "the button")
	r.Keys("esc")
	r.Until("the page before", func() bool { return strings.Contains(header(), "First") })

	r.Go("Talk")
	r.Until("the field to have the keyboard", func() bool { return r.Focus() == "textbox Message" })
	r.Type("half a thought")
	r.Keys("left", "left")
	again("Talk", "the field")
	r.Type("X")
	r.See("half a thougXht")

	// From the rail the keyboard goes back into the page.
	field := r.Focused()
	r.Keys("ctrl+o")
	r.Until("the rail to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "tree") })
	r.Keys("enter")
	r.Until("the field to have the keyboard again", func() bool { return r.Focused() == field })
	r.Keys("esc")
	r.Until("the page before", func() bool { return strings.Contains(header(), "First") })
}

// TestSpaceOnTheRailLeavesIt presses Space on the page that shows while the rail has the keyboard and nothing on the page had it yet. The
// keyboard leaves the rail, so the keys of the page work.
func TestSpaceOnTheRailLeavesIt(t *testing.T) {
	ran := ""
	keys := component.View(func(c *state.Ctx) element.Node {
		ui.UseCommands(c, ui.Can("Read on", "space", func() { ran = "read" }))
		return component.Text("Nothing here takes the keyboard")
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("one", "One", plain(keys))}}}})
	r.See("Nothing here takes the keyboard")
	r.Keys("ctrl+o")
	r.Until("the rail to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "tree") })
	r.Keys("space")
	r.Until("the rail to let go of it", func() bool { return !strings.HasPrefix(r.Focus(), "tree") })
	r.Keys("space")
	r.Until("the page to hear its key", func() bool { return ran == "read" })
}

// TestAListThatAppearsBehindADialog has the list of a page appear while the search is open over it. The list gets the keyboard as the
// person goes to that page, and a / after the search was closed puts it in the filter, where it stays.
func TestAListThatAppearsBehindADialog(t *testing.T) {
	var arrive func(bool)
	late := component.View(func(c *state.Ctx) element.Node {
		there, set := state.UseState(c, false)
		arrive = set
		if !there {
			return component.Text("Not yet")
		}
		return fruit()
	})
	open := func(t *testing.T) *harness.Rig {
		r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("fruit", "Fruit", plain(late)), page("other", "Other", plain(chats))}}}})
		r.See("Not yet")
		r.Keys("ctrl+k")
		r.Until("the search to have the keyboard", func() bool {
			return strings.HasPrefix(r.Focus(), "combobox") || strings.HasPrefix(r.Focus(), "searchbox")
		})
		r.Act(func() { arrive(true) })
		r.See("Banana")
		return r
	}
	t.Run("slash", func(t *testing.T) {
		r := open(t)
		r.Keys("esc")
		r.Until("the search to be gone", func() bool { return len(r.Find(utility.Query{Role: "dialog"})) == 0 })
		r.Press("/")
		r.Type("ban")
		if got := r.Focused(); got == nil || got.Role() != "searchbox" || !strings.Contains(got.Text(), "ban") {
			t.Fatalf("The letters should be in the filter, and the keyboard is on %s:\n%s", r.Focus(), r.Text())
		}
		// Another dialog that closes hands the keyboard back to the filter, and not to the list.
		field := r.Focused()
		r.Keys("ctrl+k")
		r.Until("the search to have the keyboard", func() bool { return r.Focused() != field })
		r.Keys("esc")
		r.Until("the filter to have it again", func() bool { return r.Focused() == field })
		r.Advance(time.Second)
		if r.Focused() != field {
			t.Fatalf("The keyboard went on to %s:\n%s", r.Focus(), r.Text())
		}
		// What appears as the person comes to the page later gets the keyboard as ever.
		r.Go("Other")
		r.See("Stored:")
		r.Act(func() { arrive(false) })
		r.Keys("esc")
		r.See("Not yet")
		r.Act(func() { arrive(true) })
		r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Fruit" })
	})
	// A dialog of the page's own, opened by its key before the list was there. Nothing had the keyboard as it opened, so nothing gets it back.
	for name, then := range map[string]func(t *testing.T, r *harness.Rig){
		"own dialog": func(t *testing.T, r *harness.Rig) {
			r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Fruit" })
			r.Keys("down")
			r.See("All about the Banana")
		},
		"own dialog, slash": func(t *testing.T, r *harness.Rig) {
			r.Press("/")
			r.Type("ban")
			if got := r.Focused(); got == nil || got.Role() != "searchbox" || !strings.Contains(got.Text(), "ban") {
				t.Fatalf("The letters should be in the filter, and the keyboard is on %s:\n%s", r.Focus(), r.Text())
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			asks := component.View(func(c *state.Ctx) element.Node {
				opened, show := state.UseState(c, false)
				ui.UseCommands(c, ui.Can("Install", "i", func() { show(true) }))
				return component.Col(component.Props{Style: ui.Fill}, late(), component.Dialog(component.DialogProps{Title: "Install", Open: state.Bind(opened, show)},
					component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Where it is", AutoFocus: true}}}})))
			})
			r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("fruit", "Fruit", plain(asks))}}}})
			r.See("Not yet")
			r.Keys("i")
			r.Until("the dialog to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
			r.Act(func() { arrive(true) })
			r.See("Banana")
			r.Keys("esc")
			r.Until("the dialog to be gone", func() bool { return len(r.Find(utility.Query{Role: "dialog"})) == 0 })
			then(t, r)
		})
	}
	t.Run("the person is in the rail", func(t *testing.T) {
		r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "one", Title: "One", Letter: "o", Pages: []shell.Page{page("fruit", "Fruit", plain(late))}}}})
		r.See("Not yet")
		r.Keys("ctrl+o")
		r.Until("the rail to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "tree") })
		r.Keys("ctrl+k")
		r.Until("the search to have the keyboard", func() bool { return !strings.HasPrefix(r.Focus(), "tree") })
		r.Act(func() { arrive(true) })
		r.See("Banana")
		r.Keys("esc")
		r.Until("the rail to have it again", func() bool { return strings.HasPrefix(r.Focus(), "tree") })
		r.Advance(time.Second)
		if !strings.HasPrefix(r.Focus(), "tree") {
			t.Fatalf("The list took the keyboard from the rail: %s", r.Focus())
		}
	})
	t.Run("go", func(t *testing.T) {
		r := open(t)
		r.Type("fruit")
		r.Until("the page in the search", func() bool {
			_, below, found := strings.Cut(r.Text(), "Pages")
			return found && strings.Contains(below, "Fruit")
		})
		r.Keys("enter")
		r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Fruit" })
	})
}
