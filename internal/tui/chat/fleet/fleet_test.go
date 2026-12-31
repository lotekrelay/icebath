package fleet_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/fleet"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// next is the conversation F7 opens, empty for a new one. Tests run one after another.
var next string

// goTo opens a conversation.
func goTo(r *harness.Rig, id string) {
	r.T.Helper()
	next = id
	r.Keys("f7")
	r.Until("the conversation", func() bool { return id != "" && r.Shows(id) || id == "" && !r.Shows("local-") })
}

// body stands in for the page of the conversation: a transcript that says which session shows and whether a reply runs, the open panel where the page puts it, and
// a message field that sends.
var body = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	goal := ui.Can("Goal", "f6", func() { chat.Show(thread.Goal, "") })
	goal.Global = true
	other := ui.Can("Another conversation", "f7", func() { chat.Open("", next) })
	other.Global = true
	ui.UseCommands(c, goal, other)
	var panel element.Node
	switch chat.Panel {
	case thread.Agents:
		panel = fleet.Agents()
	case thread.Goal:
		panel = fleet.Goal()
	}
	if panel != nil {
		panel = component.Col(ui.Filling(component.Props{Key: string(chat.Panel), Role: "region", Label: chat.Panel.Title()}), panel)
	}
	said := "Idle"
	if chat.Busy() {
		said = "Replies"
	}
	return component.Col(component.Props{Style: ui.Fill},
		component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}),
			element.Activity(panel == nil || chat.Wide, component.Col(ui.Filling(component.Props{FlexGrow: 1.4}), component.Text(chat.ID, ui.Line), component.Text(said))), panel),
		fleet.Keys(),
		component.TextArea(component.TextAreaProps{TextField: component.TextField{Ref: chat.Field, Field: component.Field[string]{Props: component.Props{Label: "Message", AutoFocus: true},
			Value: chat.Draft.Field(func(d *thread.Draft) *string { return &d.Text })}, OnSubmit: func(text string) {
			chat.Send(thread.Sending{Text: text})
			chat.Draft.Set(thread.Draft{})
		}}, Rows: 2, SubmitOnEnter: true}), ui.Quiet("model-a"))
})

// start opens a window on the conversation, with what stands before the scripted model.
func start(t *testing.T, o harness.Options, before ...func(*testing.T, *harness.Model)) (*harness.Rig, *harness.Model) {
	t.Helper()
	model := harness.NewModel(t)
	for _, stand := range before {
		stand(t, model)
	}
	fill := o.Prepare
	o.Prepare = func(dir string, conn link.Conn) {
		model.Connect(t, conn)
		if fill != nil {
			fill(dir, conn)
		}
	}
	o.Places = []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return body() }) }}}}}
	return harness.Start(t, o), model
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func set(t *testing.T, conn link.Conn, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
		t.Fatal(err)
	}
}

// say sends a message from the message field.
func say(r *harness.Rig, text string) {
	r.T.Helper()
	r.TabTo("textbox", "Message")
	r.Type(text)
	r.Keys("enter")
}

// focused waits until the keyboard is on something.
func focused(r *harness.Rig, on string) {
	r.T.Helper()
	defer func() {
		if r.T.Failed() {
			r.T.Logf("The keyboard is on %s.", r.Focus())
		}
	}()
	r.Until("the keyboard on the "+on, func() bool { return r.Focus() == on })
}

// logs returns what the server logged, by file.
func logs(r *harness.Rig) map[string][]string {
	all := map[string][]string{}
	_ = filepath.WalkDir(r.Dir, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".log") {
			if data, err := os.ReadFile(path); err == nil {
				all[filepath.Base(path)] = strings.Split(strings.TrimSpace(string(data)), "\n")
			}
		}
		return nil
	})
	return all
}

// sending is the step of what has no steps of its own to tell apart.
func sending() string { return "the start" }

// still waits for something that takes the server several steps, from the first call of the model to the last subagent. Each step has the time
// a test waits for one thing, so it is given up once neither step nor what the server logged changes. On a loaded computer a first reply
// alone takes longer than that: the server reads the models, builds the tools and the prompt, asks the model and starts the subagents, each
// in seconds. A failure shows the logs, which name the step it stood at.
func still(r *harness.Rig, what string, step func() string, ok func() bool) {
	r.T.Helper()
	defer func() {
		if r.T.Failed() {
			for name, lines := range logs(r) {
				r.T.Logf("%s ends with\n%s", name, strings.Join(lines[max(len(lines)-40, 0):], "\n"))
			}
		}
	}()
	logged := func() (n int) {
		for _, lines := range logs(r) {
			n += len(lines)
		}
		return n
	}
	for done, end := false, time.Now().Add(100*time.Second); !done; {
		at, lines := step(), logged()
		r.Until(what+" after "+at, func() bool {
			done = ok()
			return done || time.Now().Before(end) && (step() != at || logged() != lines)
		})
	}
}

// keyOf returns the key of a command, empty while it does nothing.
func keyOf(r *harness.Rig, label string) string {
	for _, k := range r.Commands() {
		if k.Label == label && !k.Disabled && len(k.Keys) > 0 {
			return k.Keys[0]
		}
	}
	return ""
}

func can(r *harness.Rig, label string) bool { return keyOf(r, label) != "" }

// do presses the key of a command as soon as it works. What changed can show a moment before the action that changed it is over, and
// until then the commands that share the action wait.
func do(r *harness.Rig, label string) {
	r.T.Helper()
	key := ""
	r.Until("the command "+label, func() bool { key = keyOf(r, label); return key != "" })
	r.Keys(key)
}

// session returns the ID of the session that shows, once there is one.
func session(r *harness.Rig) string {
	r.T.Helper()
	id := ""
	still(r, "a session", sending, func() bool {
		for _, s := range r.Root().Read(r.Link.Ongoing()) {
			id = s.GetSessionId()
		}
		return id != ""
	})
	return id
}

func agent(r *harness.Rig) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(r.Conn)
}

func subagents(r *harness.Rig, id string) *agentv1.SubagentsResponse {
	r.T.Helper()
	got, err := agent(r).Subagents(background(r.T), &agentv1.SubagentsRequest{SessionId: id})
	if err != nil {
		r.T.Fatal(err)
	}
	return got
}

type task map[string]any

func delegate(tasks ...any) harness.Say {
	return harness.Say{Tool: "delegate_task", Args: map[string]any{"tasks": tasks}}
}

func asked(m *harness.Model, words string) bool {
	return strings.Contains(strings.Join(m.Asked(), "\n"), words)
}
