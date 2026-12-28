package agents

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// Terminal sizes for the tests.
var (
	wide  = style.Size{W: 120, H: 40}
	usual = style.Size{W: 100, H: 30}
	small = style.Size{W: 80, H: 24}
)

// shell shows the page on top, the same way the program around the views does.
var shell = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	if len(open) == 0 {
		return component.Text("The chat.")
	}
	top := open[len(open)-1]
	return component.Col(component.Props{Key: top.Key, Style: kit.Fill}, top.Node)
})

// window is a client under test. It records what the views ask the chat to do.
type window struct {
	*testing.T
	env    *kit.Env
	h      *utility.Harness
	opened atomic.Pointer[string]
	sent   atomic.Pointer[string]
}

// start returns a window on a new server. The reply function answers for the model. If it is nil, the server does not have a
// model.
func start(t *testing.T, size style.Size, reply func(kittest.Asked) kittest.Reply) *window {
	t.Helper()
	w := &window{T: t, env: kittest.Start(t, Views()...)}
	w.env.Bind(kit.Hooks{
		OpenSession: func(id, _ string) { w.opened.Store(&id) },
		Send:        func(text string) { w.sent.Store(&text) },
	})
	if reply != nil {
		kittest.Model(t, w.env, reply)
	}
	w.h = kittest.Mount(t, w.env, shell(), size)
	return w
}

// begin creates a session and opens it in the chat.
func (w *window) begin() string {
	w.Helper()
	made, err := sessionsv1connect.NewSessionServiceClient(w.env.Conn()).Create(context.Background(),
		&sessionsv1.CreateRequest{Title: "Garden plans", Directory: w.TempDir()})
	if err != nil {
		w.Fatal(err)
	}
	id := made.GetSession().GetId()
	w.env.SetSession(kit.Session{ID: id, Title: "Garden plans"})
	return id
}

// send sends a message to the chat's session.
func (w *window) send(text string) {
	w.Helper()
	if _, err := service(w.env).Send(context.Background(), &agentv1.SendRequest{SessionId: w.env.Session().ID, Text: text, RequestId: newRequest()}); err != nil {
		w.Fatal(err)
	}
}

// rest waits until the chat's session has been idle for a while, because its subagents' results start more replies.
func (w *window) rest() {
	w.Helper()
	idle := time.Now()
	w.until("the session to rest", func() bool {
		r, err := service(w.env).Events(context.Background(), &agentv1.EventsRequest{SessionId: w.env.Session().ID})
		if err != nil || r.GetBusy() {
			idle = time.Now()
		}
		return time.Since(idle) > time.Second
	})
}

// open opens a view.
func (w *window) open(target, arg string) {
	w.Helper()
	w.h.Act(func() { w.env.Open(target, arg) })
}

// back closes the page on top.
func (w *window) back() {
	w.Helper()
	w.h.Act(func() { w.env.Back() })
}

// see waits until a text shows. It also advances the clock, so that timers fire and toasts disappear.
func (w *window) see(want string) {
	w.Helper()
	w.until("the text "+want, func() bool { return kittest.Shows(w.h, want) })
}

// gone waits until a text disappears.
func (w *window) gone(want string) {
	w.Helper()
	w.until("no text "+want, func() bool { return !kittest.Shows(w.h, want) })
}

// until waits for something.
func (w *window) until(what string, ok func() bool) {
	w.Helper()
	for end := time.Now().Add(30 * time.Second); !ok(); {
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
	// A dialog comes after the view behind it.
	host := all[len(all)-1]
	w.h.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	// A toast may cover the button until its time has passed.
	w.h.Advance(15 * time.Second)
	w.h.Click(host)
}

// tab goes to a tab.
func (w *window) tab(label string) {
	w.Helper()
	w.h.Advance(15 * time.Second)
	w.h.Click(w.h.Get(utility.Query{Role: "tab", Label: label}))
}

// fill types into a text field.
func (w *window) fill(label, text string) {
	w.Helper()
	w.until("the field "+label, func() bool { return len(w.h.Find(utility.Query{Role: "textbox", Label: label})) > 0 })
	host := w.h.Get(utility.Query{Role: "textbox", Label: label})
	w.h.Act(func() { host.ScrollIntoView(style.AlignAuto) })
	w.h.Click(host)
	w.h.Type(text)
}

// said returns the latest message in a request, in lower case.
func said(a kittest.Asked) string {
	_, text := a.Last()
	return strings.ToLower(text)
}

// eachSize runs a test in a terminal with the usual size and in a small terminal.
func eachSize(t *testing.T, test func(t *testing.T, size style.Size)) {
	for _, size := range []style.Size{usual, small} {
		t.Run(fmt.Sprintf("%dx%d", size.W, size.H), func(t *testing.T) { test(t, size) })
	}
}

func TestWithoutSession(t *testing.T) {
	eachSize(t, func(t *testing.T, size style.Size) {
		w := start(t, size, nil)
		for _, v := range Views()[:3] {
			w.open(v.ID, "")
			w.see("The chat has no session yet")
			w.show(v.Title)
		}
		w.open("goals", "")
		w.see("New session with a goal")
		w.show("Goals")
		w.button("New session with a goal")
		w.fill("Goal", "Plant the roses")
		w.button("Start")
		w.until("the goal in the chat", func() bool { got := w.sent.Load(); return got != nil && *got == "/goal -- Plant the roses" })
		w.open("session", "")
		w.see("The chat has no session yet")
		w.tab("Ask")
		w.see("stay out of the chat's conversation")
		w.show("Ask")
		w.tab("Methods")
		w.see("No running extension provides a method")
		w.show("Methods")
		w.tab("Leaving")
		w.see("no open session and has not sent any messages")
		w.show("Leaving")
		w.tab("Server")
		w.see("The server's battery")
		w.h.Press("e")
		w.see("Changed variables")
		w.show("Server")
		w.open("agents", "replay")
		w.see("no earlier replies")
		w.show("Replay")
	})
}

func TestQueue(t *testing.T) {
	hold := make(chan struct{})
	var once sync.Once
	w := start(t, usual, func(a kittest.Asked) kittest.Reply {
		if strings.Contains(said(a), "keep busy") {
			<-hold
		}
		return kittest.Reply{Text: "Done with that."}
	})
	// The server waits for the model's reply before it stops, so the model must be released first.
	t.Cleanup(func() { once.Do(func() { close(hold) }) })
	id := w.begin()
	w.open("queue", "")
	w.see("No messages are waiting")
	w.show("An empty queue")
	w.send("Keep busy")
	add := func(text string) {
		w.h.Press("a")
		w.fill("Message", text)
		w.button("Add")
		w.gone("Add a message to the queue")
		w.see(text)
	}
	w.until("the reply", func() bool {
		r, err := service(w.env).Events(context.Background(), &agentv1.EventsRequest{SessionId: id})
		return err == nil && r.GetBusy()
	})
	add("Water the roses")
	add("Cut the hedge")
	add("Sweep the path")
	w.show("Three queued messages")

	order := func(want ...string) {
		w.Helper()
		w.until("the order "+strings.Join(want, ", "), func() bool {
			r, err := service(w.env).ListQueue(context.Background(), &agentv1.ListQueueRequest{SessionId: id})
			if err != nil || len(r.GetMessages()) != len(want) {
				return false
			}
			for i, m := range r.GetMessages() {
				if m.GetText() != want[i] {
					return false
				}
			}
			return true
		})
	}
	w.h.Press("n")
	order("Cut the hedge", "Water the roses", "Sweep the path")
	w.until("the new place on the screen", func() bool {
		return strings.Index(w.h.Screen().String(), "Cut the hedge") < strings.Index(w.h.Screen().String(), "Water the roses")
	})
	w.h.Press("m")
	w.see("Move the message")
	w.h.Press("backspace")
	w.h.Type("3")
	w.button("Move")
	order("Cut the hedge", "Sweep the path", "Water the roses")

	w.open("queue", "edit 1")
	w.see("Cut the hedge")
	w.h.Press("e")
	w.see("Edit the message")
	w.h.Press("end")
	w.h.Type(" and the lawn")
	w.button("Save")
	w.gone("Edit the message")
	order("Cut the hedge and the lawn", "Sweep the path", "Water the roses")
	w.see("Cut the hedge and the lawn")
	w.h.Press("d")
	w.see("It will never be sent")
	w.h.Press("y")
	order("Sweep the path", "Water the roses")
	w.gone("Cut the hedge")
	w.h.Press("s")
	w.see("Read at next step")
	w.show("A steering message")
	w.h.Press("c")
	w.see("never be sent")
	w.h.Press("y")
	order()
	w.see("No messages are waiting")

	// A steering message that was not read before the reply stopped is held until the user sends it.
	add("Rake the leaves")
	w.h.Press("s")
	w.see("Read at next step")
	if _, err := service(w.env).Stop(context.Background(), &agentv1.StopRequest{SessionId: id, RequestId: newRequest()}); err != nil {
		t.Fatal(err)
	}
	once.Do(func() { close(hold) })
	w.see("Messages are held because you stopped the reply")
	w.show("A held queue")
	w.h.Press("g")
	w.see("No messages are waiting")
}

func TestSubagents(t *testing.T) {
	hold := make(chan struct{})
	var once sync.Once
	w := start(t, wide, func(a kittest.Asked) kittest.Reply {
		text, all := said(a), strings.ToLower(fmt.Sprint(a.Messages))
		role, _ := a.Last()
		switch {
		case role == "user" && strings.Contains(text, "ask the experts"):
			return kittest.Reply{Tool: "delegate_task", Args: `{"tasks":[{"goal":"Study the roses in winter","context":"slow"},{"goal":"Study the hedge in spring","context":"slow"}]}`}
		case role == "user" && strings.Contains(text, "ask one more"):
			return kittest.Reply{Tool: "delegate_task", Args: `{"goal":"Study the lawn"}`}
		case strings.Contains(all, "study the roses in winter") && !strings.Contains(all, "ask the experts"):
			<-hold
			return kittest.Reply{Text: "Roses last through the winter."}
		case strings.Contains(all, "study the hedge in spring") && !strings.Contains(all, "ask the experts"):
			<-hold
			return kittest.Reply{Text: "The hedge grows in spring."}
		}
		return kittest.Reply{Text: "That is everything."}
	})
	// The server waits for the model's reply before it stops, so the model must be released first.
	t.Cleanup(func() { once.Do(func() { close(hold) }) })
	id := w.begin()
	w.open("agents", "")
	w.see("No subagents are running")
	w.show("No subagents")
	w.send("Ask the experts")
	w.see("Study the roses in winter")
	w.see("Study the hedge in spring")
	w.see("Working")
	w.show("Running subagents")
	w.h.Press("p")
	w.see("New subagents are paused until you allow them again")
	w.h.Press("p")
	w.see("New subagents may start")
	w.h.Press("s")
	w.see("Steer the subagent")
	w.fill("Message", "Mind the frost")
	w.button("Steer")
	w.gone("Steer the subagent")
	w.h.Press("w")
	w.see("Transcript")
	w.see("Search")
	w.show("A running subagent")
	w.tab("Details")
	w.see("Transcript file")
	w.show("The subagent's details")
	w.back()
	w.see("New subagents may start")
	w.tab("Latest reply")
	w.see("Total")
	w.show("The latest reply")
	w.tab("Worktrees")
	w.see("using a worktree")
	w.show("Worktrees")
	w.tab("Running")
	w.see("New subagents may start")
	w.h.Press("x")
	w.see("Its running tools are canceled")
	w.h.Press("y")
	once.Do(func() { close(hold) })
	w.see("No subagents are running")

	saved := func(n int) {
		w.Helper()
		w.until("the saved subagents", func() bool {
			r, err := service(w.env).Trees(context.Background(), &agentv1.TreesRequest{SessionId: id})
			return err == nil && len(r.GetTrees()) == n
		})
	}
	saved(1)
	w.rest()
	w.send("Ask one more")
	saved(2)
	w.open("agents", "replay list")
	w.see("Study the lawn")
	w.see("Study the roses in winter")
	w.h.Press("b")
	w.see("(marked)")
	w.show("Earlier replies")
	w.h.Press("down")
	w.h.Press("c")
	w.see("Measure")
	w.see("First: Study the lawn")
	w.show("Reply comparison")
	w.h.Press("t")
	w.see("compared:")
	w.h.Press("esc")
	w.back()
	w.see("(marked)")
	w.h.Press("v")
	w.see("Compare two replies")
	w.button("Compare")
	w.see("Second: Study the lawn")
	w.back()
	w.h.Press("a")
	w.see("Show this session only")
	w.h.Press("n")
	w.fill("At most", "1")
	w.button("Show")
	w.gone("Study the roses in winter")

	w.open("agents", "replay 2")
	w.see("Outcomes")
	w.see("Study the roses in winter")
	w.see("Stopped")
	w.show("The reply before the last")
	w.h.Press("w")
	w.see("Result")
	w.show("A saved subagent")
	w.back()
	w.h.Press("b")
	w.see("Mark to compare")
	r, err := service(w.env).Trees(context.Background(), &agentv1.TreesRequest{SessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	w.open("agents", "replay load "+r.GetTrees()[0].GetPath())
	w.see("Outcomes")
	w.open("agents", "replay 9")
	w.see("Pick a reply from 1 to 2")
	w.open("agents", "replay list")
	w.see("Mark to compare")
	w.h.Press("l")
	w.fill("Path", r.GetTrees()[1].GetPath())
	w.button("Open")
	w.see("Outcomes")
	w.see("Study the hedge in spring")
}

func TestContext(t *testing.T) {
	eachSize(t, func(t *testing.T, size style.Size) {
		w := start(t, size, func(kittest.Asked) kittest.Reply { return kittest.Reply{Text: "Roses are red."} })
		w.begin()
		w.send("Say something about roses")
		w.open("context", "")
		w.see("tokens are in use")
		w.see("Share")
		w.show("The context")
		w.tab("Context files")
		w.see("SOUL.md")
		w.show("Context files")
		w.tab("Tools")
		w.see("were counted together")
		w.h.Press("a")
		w.see("Toolset")
		w.show("Tools")
		w.tab("Skills")
		w.see("Skill")
		w.show("Skills")
		w.h.Press("t")
		w.see("Room left")
		w.h.Press("esc")
		w.open("context", "all")
		w.see("Count the parts only")
	})
}

func TestGoals(t *testing.T) {
	hold := make(chan struct{})
	w := start(t, usual, func(kittest.Asked) kittest.Reply {
		<-hold
		return kittest.Reply{Text: "Working on it."}
	})
	// The server waits for the model's reply before it stops, so the model must be released first.
	t.Cleanup(func() { close(hold) })
	w.begin()
	w.open("goals", "")
	w.see("This session has no goal")
	w.show("No goal")
	w.h.Press("e")
	w.fill("Goal", "Plant the roses")
	w.show("The goal form")
	w.button("Set the goal")
	w.see("Turns used")
	w.see("Active")
	w.show("A goal")
	w.h.Press("p")
	w.see("Paused")
	w.h.Press("p")
	w.see("Active")
	w.tab("Criteria")
	w.see("The goal has no criteria")
	for _, text := range []string{"They are red", "They are watered"} {
		w.h.Press("a")
		w.fill("Criterion", text)
		w.button("Add")
		w.gone("Something that must be true")
		w.see(text)
	}
	w.show("Criteria")
	w.h.Press("d")
	w.see("no longer has to meet it")
	w.h.Press("y")
	w.gone("They are red")
	w.h.Press("c")
	w.see("Remove all criteria")
	w.h.Press("y")
	w.see("The goal has no criteria")
	w.tab("Gates")
	w.see("The goal has no gates")
	w.h.Press("a")
	w.fill("Command", "true")
	w.button("Add")
	w.see("Has not run")
	w.show("Gates")
	w.h.Press("d")
	w.see("no longer checks the work")
	w.h.Press("y")
	w.see("The goal has no gates")
	if _, err := w.env.Command(context.Background(), "/loop 1h Look at the roses"); err != nil {
		t.Fatal(err)
	}
	w.open("goals", "loop")
	w.see("Look at the roses")
	w.show("Automations")
	w.h.Press("p")
	w.see("Paused")
	w.h.Press("d")
	w.see("Remove this automation for good")
	w.h.Press("y")
	w.see("This session has no automations")
	w.tab("Every session")
	w.see("Garden plans")
	w.show("Every session")
	w.h.Press("w")
	w.see("Turns used")
	w.h.Press("c")
	w.see("Clear this goal")
	w.h.Press("y")
	w.see("This session has no goal")
	w.back()
	w.see("No session in this profile has a goal")
	w.h.Press("h")
	w.see("Hide ended goals")
}

func TestSessionTools(t *testing.T) {
	var held atomic.Pointer[chan struct{}]
	w := start(t, usual, func(a kittest.Asked) kittest.Reply {
		role, _ := a.Last()
		text := said(a)
		switch {
		case strings.Contains(text, "which color"):
			return kittest.Reply{Text: "They are **red**."}
		case strings.Contains(text, "count the pots"):
			return kittest.Reply{Text: "There are nine pots."}
		case strings.Contains(text, "pick a flower"):
			return kittest.Reply{Text: "Tulip."}
		case role == "user" && strings.Contains(text, "make a plan"):
			return kittest.Reply{Tool: "todo_list", Args: `{"todos":[{"id":"1","content":"Dig the bed","status":"completed"},{"id":"2","content":"Plant the roses","status":"in_progress"}]}`}
		case strings.Contains(text, "take your time"):
			if c := held.Load(); c != nil {
				<-*c
			}
		}
		return kittest.Reply{Text: "The plan is made."}
	})
	id := w.begin()
	w.send("Make a plan")
	w.open("session", "")
	w.see("Working folder")
	w.see("including 1 from you")
	w.show("Overview")
	w.h.Press("h")
	w.see("Nothing to repair")
	w.h.Press("f")
	w.see("Nothing to follow")
	w.h.Press("t")
	w.fill("From", "2020-01-01 10:00")
	w.button("Summarize")
	w.see("From ")
	w.see("the end")
	w.h.Press("w")
	w.see("The whole session")
	w.tab("Events")
	w.see("Newest event")
	w.show("Events after a plan")
	w.tab("Tasks")
	w.see("Plant the roses")
	w.see("1 of 2 tasks are left")
	w.show("Tasks")

	w.tab("Ask")
	w.h.Press("b")
	w.fill("Question", "Which color are they?")
	w.button("Ask")
	w.gone("A model that has read the session")
	w.see("They are")
	w.h.Press("g")
	w.fill("Task", "Count the pots")
	w.button("Start")
	w.gone("in a separate session")
	w.see("There are nine pots")
	w.h.Press("q")
	w.fill("Input", "Pick a flower")
	w.show("The single question form")
	w.button("Ask")
	w.see("Tulip.")
	w.show("An answer")
	w.back()
	w.h.Press("u")
	w.see("Where to send the message")
	w.show("Session choices for a run")
	w.h.Press("enter")
	w.fill("Message", "Pick a flower")
	w.show("The run form")
	w.button("Run")
	w.see("The reply is finished")
	w.show("The run's log")
	w.button("Close")
	w.see("Background task")
	w.show("Everything asked")
	w.h.Press("i")
	w.fill("Sender", "Weather station")
	w.fill("Message", "It rains.")
	w.button("Send")
	w.gone("knows that it is not from you")

	c := make(chan struct{})
	held.Store(&c)
	w.send("Take your time")
	w.until("a reply to correct", func() bool {
		return !w.h.Get(utility.Query{Role: "button", Label: "Correct the reply"}).State().Has(style.Disabled)
	})
	w.h.Press("c")
	w.fill("Correction", "Hurry up")
	w.button("Correct")
	w.gone("restarts its current step")
	close(c)

	w.tab("React")
	w.see("Make a plan")
	w.h.Press("n")
	w.see("Well done")
	w.h.Press("enter")
	w.gone("Well done")
	w.see("👍 You")
	w.show("Reactions")
	w.tab("Events")
	w.see("Newest event")
	w.show("Events")
	w.h.Press("k")
	w.see("Limit per session")
	w.h.Press("esc")
	w.h.Press("n")
	w.fill("After number", "3")
	w.button("Show")
	w.see("Show all events")

	w.tab("Methods")
	w.h.Press("n")
	w.fill("Extension", "nobody")
	w.fill("Method", "nothing")
	w.button("Call")
	w.see("nobody is not installed")
	w.show("A refused call")
	w.h.Press("esc")

	w.tab("Server")
	w.h.Press("h")
	w.fill("Command", "new")
	w.button("Tell the hooks")
	w.gone("The text typed after the name")
	w.h.Press("c")
	w.see("Ask to confirm a command")
	w.fill("Command", "quit --delete")
	w.button("Ask")
	w.see("The question is in the chat")
	w.until("the question", func() bool {
		r, err := service(w.env).Events(context.Background(), &agentv1.EventsRequest{SessionId: id})
		if err != nil || len(r.GetApprovals().GetPending()) == 0 {
			return false
		}
		_, err = service(w.env).Approve(context.Background(), &agentv1.ApproveRequest{
			SessionId: id, Id: r.GetApprovals().GetPending()[0].GetId(), RequestId: newRequest(),
		})
		return err == nil
	})
	w.see("The command may go ahead")
	w.show("A confirmed command")
	w.button("Close")

	w.tab("Leaving")
	w.see("Garden plans")
	w.show("Leaving")
	w.h.Press("w")
	w.see("Since this window's first message")
	w.back()
	w.see("When you leave")
	w.h.Press("x")
	w.see("The session stays open")
	w.show("The end hooks form")
	w.button("Run the hooks")
	w.see("The end hooks have run")
}
