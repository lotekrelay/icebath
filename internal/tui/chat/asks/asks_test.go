package asks_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/asks"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// TestMain also runs this binary as the MCP server that the tests of connections have the agent connect.
func TestMain(m *testing.M) {
	if os.Getenv(served) != "" {
		serve()
		return
	}
	debug.SetGCPercent(400) // Each test runs a whole server, which spends a third of its time collecting garbage otherwise.
	harness.Main(m)
}

// shown is the conversation on screen, for a test that moves to another one as the list of conversations does.
var shown thread.Chat

// paged counts how often the key of the page was pressed. It is one of the page and not of a request, and works while the person types.
var paged int

// behind presses the key of the page while a request is open over it, and fails the test when it does anything.
func behind(r *harness.Rig) {
	r.T.Helper()
	was := paged
	r.Keys("alt+j")
	if paged != was {
		r.T.Fatal("A key of the page worked behind a request.\n", r.Text())
	}
}

// ahead presses the key of the page while nothing is over it.
func ahead(r *harness.Rig) {
	r.T.Helper()
	was := paged
	r.Keys("alt+j")
	if paged != was+1 {
		r.T.Fatal("The key of the page does not work.\n", r.Text())
	}
}

// console is the conversation around the parts under test: what it sees of the session, and a message field.
var console = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	shown = chat
	page := ui.Can("A key of the page", "alt+j", func() { paged++ })
	page.Global = true
	ui.UseCommands(c, page)
	words := "No conversation"
	if now, has := chat.Now(); has {
		words = "Session " + chat.ID
		for _, e := range now.Entries() {
			if e.Message.GetText() != "" {
				words += "\n" + e.Message.GetRole().String() + ": " + e.Message.GetText()
			}
			if e.Notice != "" {
				words += "\nNOTICE: " + e.Notice
			}
		}
		if now.Busy() {
			words += "\nA reply runs"
		}
	}
	draft := chat.Draft.Get()
	for _, out := range chat.Out {
		words += "\nON ITS WAY: " + out.Text
	}
	if draft.Why != "" {
		words += "\nNOT SENT: " + draft.Why
	}
	return component.Col(component.Props{FlexGrow: 1, MinHeight: style.Zero},
		component.ScrollView(component.ScrollViewProps{FollowEnd: true, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, component.Text(words)),
		component.Col(component.Props{Key: "edge", FlexShrink: style.Off}, asks.Trouble(), asks.Asks()),
		component.TextArea(component.TextAreaProps{Label: "Message", AutoFocus: true, Ref: chat.Field, Rows: 1, MaxRows: 4, SubmitOnEnter: true,
			Value: state.Bind(draft.Text, func(text string) { chat.Draft.Set(thread.Draft{Text: text}) }),
			OnSubmit: func(text string) {
				chat.Send(thread.Sending{Text: text})
				chat.Draft.Set(thread.Draft{})
			}}),
		ui.Quiet("The status line"))
})

// page is the conversation as the one place of a window.
func page() []shell.Place {
	return []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return console() }) }}}}}
}

func start(t *testing.T, model *harness.Model, o harness.Options) *harness.Rig {
	t.Helper()
	fill := o.Prepare
	o.Prepare = func(dir string, conn link.Conn) {
		if model != nil {
			model.Connect(t, conn)
		}
		if fill != nil {
			fill(dir, conn)
		}
	}
	o.Places = append(page(), o.Places...)
	return harness.Start(t, o)
}

// look saves the state on screen at each size and with each background, and leaves the window as it was.
func look(r *harness.Rig, name string) {
	r.T.Helper()
	if os.Getenv("ICEBATH_SHOTS") == "" {
		return
	}
	r.Shot(name + "-80")
	r.Resize(harness.Wide)
	r.Advance(200 * time.Millisecond)
	r.Shot(name + "-144")
	r.Keys("alt+t")
	r.Advance(200 * time.Millisecond)
	r.Shot(name + "-light")
	r.Keys("alt+t")
	r.Resize(harness.Small)
	r.Advance(500 * time.Millisecond)
}

// afresh leaves the conversation for a new one.
func afresh(r *harness.Rig) {
	r.T.Helper()
	r.Act(func() { shown.Open("", "") })
	r.See("No conversation")
	focused(r)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// send types a message and sends it. The first one of a conversation has the server prepare the session, which takes longer than a reply on
// a busy computer, so it waits until the message is in the conversation, or kept, or back with a reason.
func send(r *harness.Rig, text string) {
	r.T.Helper()
	first := shown.ID == ""
	r.Type(text)
	r.Keys("enter")
	began := time.Now()
	for first && time.Since(began) < 90*time.Second {
		if now, has := shown.Now(); has && len(now.Entries()) > 0 || shown.First.Held != "" || shown.Draft.Get().Why != "" {
			break
		}
		r.Advance(50 * time.Millisecond)
		time.Sleep(10 * time.Millisecond)
	}
	if took := time.Since(began); took > 10*time.Second {
		r.T.Logf("The first message took %s.", took.Round(time.Second))
	}
}

// ready waits until the front request takes answers.
func ready(r *harness.Rig) { r.Advance(500 * time.Millisecond) }

// told waits for a tool result at the model that holds words.
func told(r *harness.Rig, model *harness.Model, words string) {
	r.T.Helper()
	r.Until("the tool result "+words+" at the model", func() bool { return strings.Contains(strings.Join(model.Told(), "\n"), words) })
}

// waiting returns the approvals that wait on the server.
func waiting(r *harness.Rig) (all []*agentv1.Approval) {
	for _, w := range r.Root().Read(r.Link.Waiting()) {
		if w.Approval != nil {
			all = append(all, w.Approval)
		}
	}
	return all
}

// victim makes a folder and returns it with the command that removes it.
func victim(t *testing.T) (dir, command string) {
	dir = filepath.Join(t.TempDir(), "victim")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, "rm -rf " + dir
}

// over waits until the agent said words and no reply runs.
func over(r *harness.Rig, words string) {
	r.T.Helper()
	r.See(words)
	r.Gone("A reply runs")
}

func gone(dir string) bool { _, err := os.Stat(dir); return os.IsNotExist(err) }

func run(command string) harness.Say {
	return harness.Say{Tool: "terminal", Args: map[string]any{"command": command}}
}

// focused fails the test when the message field does not have the keyboard.
func focused(r *harness.Rig) {
	r.T.Helper()
	if at := r.Focus(); at != "textbox Message" {
		r.T.Fatalf("The keyboard is at %s.\n%s", at, r.Text())
	}
}
