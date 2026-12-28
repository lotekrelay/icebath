package bots

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// shell shows the page on top, like the full program does.
var shell = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("The chat.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client under test. It records the session that a view opens in the chat.
type window struct {
	*testing.T
	env    *kit.Env
	h      *utility.Harness
	opened atomic.Pointer[string]
}

// start starts a new server and returns a window for it.
func start(t *testing.T, size style.Size) *window {
	t.Helper()
	w := &window{T: t, env: kittest.Start(t, Views()...)}
	w.env.Bind(kit.Hooks{OpenSession: func(id, profile string) {
		at := profile + "/" + id
		w.opened.Store(&at)
	}})
	w.h = kittest.Mount(t, w.env, shell(), size)
	return w
}

// open opens the view with an argument, like a slash command does.
func (w *window) open(arg string) {
	w.Helper()
	w.h.Act(func() { w.env.Open("bots", arg) })
}

// until advances the clock until ok returns true. It fails the test after 20 seconds.
func (w *window) until(what string, ok func() bool) {
	w.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); {
		if time.Now().After(end) {
			w.Fatalf("Timed out waiting for %s. The screen is\n%s", what, w.h.Screen().String())
		}
		time.Sleep(10 * time.Millisecond)
		w.h.Advance(100 * time.Millisecond)
	}
}

// see waits until every text is on the screen.
func (w *window) see(texts ...string) {
	w.Helper()
	for _, want := range texts {
		w.until("the text "+want, func() bool { return kittest.Shows(w.h, want) })
	}
}

// gone waits until a text is not on the screen.
func (w *window) gone(want string) {
	w.Helper()
	w.until("the text to disappear: "+want, func() bool { return !kittest.Shows(w.h, want) })
}

// show writes the screen to the log.
func (w *window) show(what string) {
	w.Helper()
	w.Log(what + "\n" + w.h.Screen().String())
}

// button clicks the topmost button with a label.
func (w *window) button(label string) {
	w.Helper()
	all := w.h.Find(utility.Query{Role: "button", Label: label})
	if len(all) == 0 {
		w.Fatalf("There is no button %s. The screen is\n%s", label, w.h.Screen().String())
	}
	host := all[len(all)-1]
	w.h.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.h.Click(host)
}

// fill types text into the field with a label.
func (w *window) fill(label, text string) {
	w.Helper()
	all := w.h.Find(utility.Query{Role: "textbox", Label: label})
	if len(all) == 0 {
		w.Fatalf("There is no field %s. The screen is\n%s", label, w.h.Screen().String())
	}
	w.h.Act(func() { all[len(all)-1].Focus() })
	w.h.Type(text)
}

// say sends a message from a bot's page.
func (w *window) say(text string) {
	w.Helper()
	w.h.Press("s")
	w.h.Type(text)
	w.h.Press("enter")
}

// calm leaves the message field, so that keys trigger the page's actions again.
func (w *window) calm() {
	w.Helper()
	w.h.Press("escape")
}

// profile creates a profile.
func (w *window) profile(name, description string) {
	w.Helper()
	_, err := profilev1connect.NewProfileServiceClient(w.env.Conn()).Create(context.Background(), &profilev1.CreateRequest{
		Name: name, Description: description, Clone: true,
	})
	if err != nil {
		w.Fatal(err)
	}
}

// bot adds a profile to the roster as a bot.
func (w *window) bot(name string) {
	w.Helper()
	if _, err := service(w.env).Add(context.Background(), &botsv1.AddRequest{Name: name}); err != nil {
		w.Fatal(err)
	}
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                              {Tab: tabRoster},
		"list":                          {Tab: tabRoster},
		"remove helper":                 {Tab: tabRoster},
		"@helper":                       {Bot: "@helper"},
		"show helper":                   {Bot: "helper"},
		`title "Release bot" Shipper`:   {Bot: "Release bot"},
		"send --wait 30 helper Hello":   {Bot: "helper"},
		"dm --wait=30 helper it's done": {Bot: "helper"},
		"messages":                      {Tab: tabMessages},
		"messages helper":               {Tab: tabMessages, Bot: "helper"},
		"resend abc":                    {Tab: tabMessages},
		"message abc":                   {Message: "abc"},
		"stop abc":                      {Message: "abc"},
		"deliveries helper":             {Tab: tabDeliveries, Bot: "helper"},
		"waiting":                       {Tab: tabDeliveries},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

func TestRoster(t *testing.T) {
	w := start(t, style.Size{W: 100, H: 30})
	w.profile("helper", "Looks after the releases. Knows every changelog.")
	w.open("")
	w.see("There are no bots here yet")
	w.show("An empty roster")

	w.h.Press("a")
	w.see("The profile that answers")
	w.fill("Title", "Front desk")
	w.show("Adding a bot")
	w.button("Add")
	w.see("Front desk", "@icebath")
	w.bot("helper")
	w.see("@helper")
	w.h.Press("r")
	w.show("The roster")
	w.h.Resize(style.Size{W: 80, H: 24})
	w.show("The roster in a small terminal")
	w.h.Resize(style.Size{W: 100, H: 30})

	w.h.Press("t")
	w.see("instead of the handle")
	w.fill("Title", " two")
	w.button("Save")
	w.see("Front desk two")

	// Without a model provider, the message fails and can be sent again.
	w.open("show icebath")
	w.see("There are no messages with @icebath yet")
	w.show("A bot page")
	w.say("Is anyone there?")
	w.see("Is anyone there?", "Send again")
	w.show("A message that failed")
	w.calm()
	w.h.Press("g")
	w.until("two messages", func() bool { return strings.Count(w.h.Screen().String(), "Is anyone there?") >= 2 })
	w.h.Press("i")
	w.see("Everything the server knows")
	w.h.Press("escape")
	w.gone("Everything the server knows")

	w.h.Press("m")
	w.see("Any status", "Is anyone there?")
	w.show("The message list for a bot")
	w.h.Act(func() { w.env.Back() })
	w.see("Is anyone there?", "All messages")
	w.h.Press("d")
	w.see("Remove @icebath from the roster?")
	w.h.Press("y")
	w.gone("Front desk two")
	w.see("@helper")

	w.open("show nobody")
	w.see("No bot matches")
	w.show("A bot that does not exist")
}

func TestConversation(t *testing.T) {
	w := start(t, style.Size{W: 100, H: 30})
	slow := make(chan struct{})
	t.Cleanup(func() { close(slow) })
	kittest.Model(t, w.env, func(asked kittest.Asked) kittest.Reply {
		_, text := asked.Last()
		if strings.Contains(text, "slowly") {
			select {
			case <-slow:
			case <-time.After(15 * time.Second):
			}
		}
		return kittest.Reply{Text: "The **release** is ready."}
	})
	w.bot("default")
	w.open("@icebath")
	w.see("There are no messages with @icebath yet")
	w.say("How is the release?")
	w.see("The release is ready.")
	w.show("A conversation")

	w.calm()
	w.h.Press("s")
	w.h.Type("Count slowly")
	w.h.Press("enter")
	w.see("Stop reply")
	w.show("A reply in progress")
	w.calm()
	w.h.Press("x")
	w.see("Stop this message to @icebath?")
	w.h.Press("y")
	w.see("Stopped.")
	w.show("A stopped reply")

	made, err := service(w.env).Messages(context.Background(), &botsv1.MessagesRequest{Limit: 2})
	if err != nil || len(made.GetMessages()) != 2 {
		t.Fatal(made, err)
	}
	w.open("message " + made.GetMessages()[1].GetId())
	w.see("How is the release?", "Reply", "Answered")
	w.show("A message page")
	w.h.Press("c")
	w.until("the session in the chat", func() bool { return w.opened.Load() != nil })
	first := *w.opened.Swap(nil)

	w.open("show icebath")
	w.see("How is the release?")
	w.h.Press("c")
	w.until("the session in the chat", func() bool { return w.opened.Load() != nil })
	if again := *w.opened.Swap(nil); again != first || !strings.HasPrefix(again, "default/") {
		t.Fatalf("The bot's chat opened session %s, but its message ran in %s", again, first)
	}

	w.open("show icebath")
	w.see("How is the release?")
	w.h.Press("f")
	w.see("Archive the session for @icebath?")
	w.h.Press("y")
	w.see("@icebath will start over")
	w.h.Press("c")
	w.until("the session in the chat", func() bool { return w.opened.Load() != nil })
	if fresh := *w.opened.Load(); fresh == first {
		t.Fatal("The bot still has its old session")
	}
}

func TestDeliveries(t *testing.T) {
	w := start(t, style.Size{W: 100, H: 30})
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	kittest.Model(t, w.env, func(asked kittest.Asked) kittest.Reply {
		role, text := asked.Last()
		switch {
		case role == "tool":
			return kittest.Reply{Text: "I asked the helper."}
		case strings.Contains(text, "Ask the helper"):
			return kittest.Reply{Tool: "message_agent", Args: `{"target":"helper","message":"Is the changelog done?"}`}
		case strings.Contains(text, "changelog"):
			select {
			case <-hold:
			case <-time.After(15 * time.Second):
			}
		}
		return kittest.Reply{Text: "Fine."}
	})
	w.profile("helper", "Looks after the releases.")
	w.bot("default")
	w.bot("helper")
	w.open("deliveries")
	w.see("No messages from @icebath are waiting for an answer.")
	if _, err := service(w.env).Send(context.Background(), &botsv1.SendRequest{Bot: "icebath", Text: "Ask the helper"}); err != nil {
		t.Fatal(err)
	}
	w.see("Is the changelog done?", "Stop message")
	w.show("A delivery in progress")
	w.h.Press("x")
	w.see("Stop this message to @helper?")
	w.h.Press("y")
	w.see("Stopped", "Send again")
	w.show("A stopped delivery")
}

// taken returns the ID for the only taken message that has no answer yet.
func taken(t *testing.T, env *kit.Env) string {
	t.Helper()
	answer, err := service(env).Messages(context.Background(), &botsv1.MessagesRequest{Statuses: []string{statusRunning}})
	if err != nil || len(answer.GetMessages()) != 1 {
		t.Fatal(answer, err)
	}
	return answer.GetMessages()[0].GetId()
}

func TestRelay(t *testing.T) {
	w := start(t, style.Size{W: 100, H: 30})
	w.bot("default")
	w.open("")
	w.see("@icebath")
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Other connections"}))
	w.see("The relay does not reach any bots yet.")
	w.show("A relay without bots")

	w.h.Press("a")
	w.see("Remote profile")
	w.fill("Remote profile", "builder")
	w.fill("Connection ID", "not a name")
	w.button("Save")
	w.see("need a name with up to 64 letters")
	w.fill("Connection ID", "")
	w.h.Press("end")
	for range "not a name" {
		w.h.Press("backspace")
	}
	w.h.Type("laptop")
	w.show("Adding a bot elsewhere")
	w.button("Save")
	w.see("@builder", "laptop")

	send := func(text string) {
		if _, err := service(w.env).Send(context.Background(), &botsv1.SendRequest{Bot: "builder", Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	send("Build the release")
	w.see("1 message is waiting to be taken.")
	w.h.Press("t")
	w.see("Taken but not answered", "Build the release")
	w.show("A taken message")
	w.h.Press("g")
	w.see("The bot's answer")
	w.fill("Reply", "The build is green.")
	w.button("Record")
	w.gone("Taken but not answered")
	w.see("No messages are waiting for another connection.")

	w.h.Click(w.h.Get(utility.Query{Role: "switch"}))
	send("Sign the release")
	w.see("Taken but not answered", "Sign the release")
	w.h.Resize(style.Size{W: 80, H: 24})
	w.show("The relay in a small terminal")
	w.h.Resize(style.Size{W: 100, H: 30})
	if _, err := service(w.env).Stop(context.Background(), &botsv1.StopRequest{Id: taken(t, w.env)}); err != nil {
		t.Fatal(err)
	}
	w.see("1 has a stop request from its sender.")
	w.h.Press("p")
	w.see("Kind of problem")
	w.fill("What happened", "The laptop is asleep.")
	w.show("Reporting a problem")
	w.button("Record")
	w.gone("Taken but not answered")
	w.gone("Kind of problem") // The page's keys work again after the dialog closes.

	w.h.Press("i")
	w.see("Sender's handle")
	w.fill("Message", "The build is done")
	w.fill("Sender's handle", "builder")
	w.fill("Sender's connection", "laptop")
	w.button("Deliver")
	w.see("The build is done", "Everything the server knows")
	w.show("A message from another connection")

	w.open("builder")
	w.see("The build is green.", "The laptop is asleep.")
	w.show("A conversation with a bot elsewhere")

	w.open("")
	w.see("@builder")
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: "Other connections"}))
	w.see("Handle here", "builder")
	w.h.Press("d")
	w.see("Remove @builder from the list?")
	w.h.Press("y")
	w.see("The relay does not reach any bots yet.")
}
