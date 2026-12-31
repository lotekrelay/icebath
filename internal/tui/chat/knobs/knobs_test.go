package knobs_test

import (
	"context"
	"flag"
	"os"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/knobs"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// light has every window of the run open on a light terminal, for the pictures.
var light = flag.Bool("light", false, "open every window on a light terminal")

var pictures = os.Getenv("ICEBATH_SHOTS") != ""

// shot takes a picture of the screen, and of the same in a small window when it is a wide one.
func shot(r *harness.Rig, name string) {
	r.T.Helper()
	if !pictures {
		return
	}
	r.Shot(name)
	if r.Screen().W == harness.Wide.W {
		r.Resize(harness.Small)
		r.Advance(200 * time.Millisecond)
		r.Shot(name + "-small")
		r.Resize(harness.Wide)
		r.Advance(200 * time.Millisecond)
	}
}

// other is the conversation Alt+F11 opens. Tests run one after another.
var other string

// desk is the conversation with a plain message field, the row and the panel.
var desk = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	ui.UseArrival(c, func() ui.Target { return chat.Field.Current })
	elsewhere := ui.Can("Elsewhere", "alt+f12", func() { chat.Show(thread.Settings, "shortcuts") })
	open := ui.Can("Another", "alt+f11", func() { chat.Open("", other) })
	attach := ui.Can("Attach an image", "alt+i", func() { chat.Write(thread.Draft{Text: "attached"}) })
	attach.Global = true
	ui.UseCommands(c, elsewhere, open, attach)
	var panel element.Node
	if chat.Panel == thread.Settings {
		panel = component.Col(ui.Filling(component.Props{Label: "Panel", Role: "region"}), knobs.Settings())
	} else if chat.Panel != "" {
		panel = component.Text("The panel " + chat.Panel.Title())
	}
	return component.Col(component.Props{Style: ui.Fill},
		component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}), element.Activity(panel == nil || chat.Wide, component.Col(ui.Filling(component.Props{FlexGrow: 1.4}))), panel),
		component.TextArea(component.TextAreaProps{SubmitOnEnter: true, Rows: 1, MaxRows: 8, TextField: component.TextField{Ref: chat.Field, OnSubmit: func(string) {
			draft := chat.Draft.Get()
			chat.Draft.Set(thread.Draft{})
			chat.Send(thread.Sending{Text: draft.Full()})
		}, Field: component.Field[string]{Props: component.Props{Label: "Message"}, Value: state.Bind(chat.Draft.Get().Text, func(text string) { chat.Draft.Set(thread.Draft{Text: text}) })}}}),
		knobs.Status())
})

func start(t *testing.T, model *harness.Model, o harness.Options) *harness.Rig {
	t.Helper()
	o.Light = o.Light || *light
	o.Places = []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Sheets: map[link.Need]shell.Sheet{link.NeedModel: setup.Needed}, Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return desk() }) }}}},
		{ID: "models", Title: "Models", Letter: "m", Pages: []shell.Page{{ID: "providers", Title: "Providers", View: func(shell.Visit) element.Node { return component.Text("The page of providers") }}}}}
	if fill := o.Prepare; model != nil {
		o.Prepare = func(dir string, conn link.Conn) {
			model.Connect(t, conn)
			if fill != nil {
				fill(dir, conn)
			}
		}
	}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// session waits for the one session of the server and returns its ID.
func session(t *testing.T, r *harness.Rig) string {
	t.Helper()
	id := ""
	r.Until("one session", func() bool {
		listed, err := sessionsv1connect.NewSessionServiceClient(r.Conn).List(background(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeEmpty: true}})
		if err != nil {
			t.Fatal(err)
		}
		if n := len(listed.GetSessions()); n > 1 {
			t.Fatalf("There are %d sessions.", n)
		} else if n == 1 {
			id = listed.GetSessions()[0].GetId()
		}
		return id != ""
	})
	return id
}

// holds reads what holds for a session from the server.
func holds(t *testing.T, r *harness.Rig, id string) *agentv1.ChatResponse {
	t.Helper()
	got, err := agentv1connect.NewAgentServiceClient(r.Conn).Chat(background(t), &agentv1.ChatRequest{SessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// field waits until the message field has the focus, as after every choice.
func field(r *harness.Rig) {
	r.T.Helper()
	r.Until("the focus in the message field", func() bool { return r.Focus() == "textbox Message" })
}

func TestModelBeforeTheFirstMessage(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{})
	r.See("model-a")
	shot(r, "line-new")
	r.Keys("alt+m")
	r.See("model-b")
	shot(r, "model")
	r.Type("model-b")
	r.Keys("enter")
	r.Gone("Type to filter")
	field(r)
	id := session(t, r)
	r.Until("the model on the server", func() bool { return holds(t, r, id).GetModel() == "model-b" && holds(t, r, id).GetOwnModel() })
	r.Type("hello")
	r.Keys("enter")
	r.Until("the reply", func() bool { return len(model.Asked()) > 0 })
	session(t, r)
	r.Until("the row to say so", func() bool { return r.Shows("model-b") })
	shot(r, "line-after")
	r.Keys("alt+m")
	r.See("chosen for this conversation")
	r.Type("default")
	r.Keys("enter")
	r.Until("the default again", func() bool { return holds(t, r, id).GetModel() == "model-a" && !holds(t, r, id).GetOwnModel() })
	field(r)
}

// choose opens a control from the menu, filters it and takes the first row, all by keyboard.
func choose(r *harness.Rig, control, words string) {
	r.T.Helper()
	r.Keys("alt+o")
	r.See("What holds here")
	r.Type(control)
	r.Keys("enter")
	r.See("Type to filter")
	r.Type(words)
	r.Keys("enter")
}

func settled(r *harness.Rig) {
	r.T.Helper()
	r.Gone("Type to filter")
	field(r)
}

func set(t *testing.T, r *harness.Rig, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value}); err != nil {
		t.Fatal(err)
	}
}

func setting(t *testing.T, r *harness.Rig, key string) string {
	t.Helper()
	got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSetting().GetValue()
}

func TestEffortSpeedAndBusy(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{Size: harness.Small})
	r.See("model-a")
	r.Keys("alt+e")
	r.See("Applies to")
	shot(r, "effort-small")
	r.Keys("enter") // Nothing in the list holds, so Enter without a choice changes nothing.
	r.See("Type to filter")
	r.Type("high")
	r.Keys("enter")
	settled(r)
	id := session(t, r)
	r.Until("the effort", func() bool {
		k := holds(t, r, id)
		return k.GetEffort() == "high" && k.GetOwnEffort() && k.GetEffortFrom() == "chat"
	})
	r.See("High")

	// The effort kept for the model outlives this conversation.
	r.Keys("alt+e", "tab", "right", "shift+tab")
	r.Type("low")
	r.Keys("enter")
	settled(r)
	r.Until("the effort of the model", func() bool { return holds(t, r, id).GetModelEffort() == "low" })
	r.Keys("alt+e")
	r.See("chosen for this conversation")
	r.Gone("Reasoning effort for model-a is set") // The notice about the change before makes room.
	r.Type("default")
	r.Keys("enter")
	settled(r)
	r.Until("the model's effort in force", func() bool { k := holds(t, r, id); return k.GetEffort() == "low" && !k.GetOwnEffort() })
	r.Keys("alt+e", "tab", "right", "shift+tab")
	r.Type("forget")
	r.Keys("enter")
	settled(r)
	r.Until("no effort for the model", func() bool { return holds(t, r, id).GetModelEffort() == "" })

	r.Keys("alt+s")
	r.See("Normal")
	shot(r, "speed-small")
	r.Type("ultra")
	r.Keys("enter")
	settled(r)
	r.Until("the speed", func() bool { k := holds(t, r, id); return k.GetSpeed() == "ultrafast" && k.GetOwnSpeed() })
	r.See("Ultrafast")
	r.Keys("alt+s")
	r.Type("default")
	r.Keys("enter")
	settled(r)
	r.Until("the speed again", func() bool { return !holds(t, r, id).GetOwnSpeed() })
	r.Keys("alt+s", "tab", "right", "shift+tab")
	r.Type("fast")
	r.Keys("enter")
	settled(r)
	r.Until("the speed of the profile", func() bool { return setting(t, r, "agent.service_tier") == "fast" })

	choose(r, "steer", "queue")
	settled(r)
	r.Until("the busy handling", func() bool { k := holds(t, r, id); return k.GetBusy() == "queue" && k.GetOwnBusy() })
	choose(r, "steer", "default")
	settled(r)
	r.Until("the busy handling again", func() bool { return !holds(t, r, id).GetOwnBusy() })
}

func TestMixtureAndPersonality(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{Prepare: nil})
	set(t, r, "agent.moa.presets", "{council: {provider: "+holds(t, r, "").GetProvider()+", model: model-a, reference_models: ['"+holds(t, r, "").GetProvider()+":model-b'], enabled: true}}")
	r.See("model-a")
	choose(r, "mixture", "council")
	settled(r)
	id := session(t, r)
	r.Until("the mixture", func() bool { k := holds(t, r, id); return k.GetMixture() == "council" && k.GetOwnMixture() })
	r.See("Mixture council")
	shot(r, "line-mixture")
	choose(r, "mixture", "default")
	settled(r)
	r.Until("no mixture", func() bool { k := holds(t, r, id); return k.GetMixture() == "" && !k.GetOwnMixture() })

	choose(r, "personality", "pirate")
	settled(r)
	r.Until("a personality of the profile", func() bool {
		return setting(t, r, "agent.prompt.personality") != "''" && setting(t, r, "agent.prompt.personality") != ""
	})
}

func policy(t *testing.T, r *harness.Rig, id string) string {
	t.Helper()
	got, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Resolve(background(t), &sessionsv1.ResolveRequest{Ref: id})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSession().GetModelConfig()
}

// TestApprovals turns the requests off for the conversation and on again. What the person chose last has to hold once the conversation has
// settled, also when the server was still loading it.
func TestApprovals(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	r.See("Ask before commands: always")
	choose(r, "yolo", "never")
	r.See("Let the agent do more")
	r.See("Skip approval requests in this session")
	shot(r, "approvals-ask")
	r.Keys("esc")
	r.Gone("Let the agent do more")
	mode := func(id string) *approvalsv1.ListResponse {
		got, err := approvalsv1connect.NewApprovalsServiceClient(r.Conn).List(background(t), &approvalsv1.ListRequest{Session: id})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	id := session(t, r)
	if mode(id).GetSkipped() {
		t.Fatal("The approvals went off without the person's word.")
	}
	r.Keys("enter")
	r.See("Let the agent do more")
	r.Keys("y")
	settled(r)
	r.Until("the approvals off", func() bool { return mode(id).GetSkipped() && mode(id).GetSessionMode() == "off" })
	r.See("Approvals are off")
	shot(r, "line-off")
	r.Resize(harness.Small)
	r.See("Approvals")
	shot(r, "line-off-small")
	r.Resize(harness.Wide)
	choose(r, "yolo", "same as")
	settled(r)
	r.Until("the profile's mode again", func() bool { return !mode(id).GetSkipped() && mode(id).GetSessionMode() == "" })
	r.See("% of")
	r.See("Ask before commands: always")
	r.Advance(time.Second)
	if now := mode(id); now.GetSkipped() || now.GetSessionMode() != "" {
		t.Fatalf("The approvals went off again by themselves: the mode of the session is %q.", now.GetSessionMode())
	}
}

func TestEdits(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	r.See("Ask before edits: outside writable")
	choose(r, "edit", "always")
	settled(r)
	id := session(t, r)
	r.Until("the policy for edits", func() bool { return strings.Contains(policy(t, r, id), `"tools.edit_approval":"ask"`) })
	r.See("Ask before edits: always")
	choose(r, "edit", "protected")
	r.See("Let the agent do more")
	r.Keys("y")
	settled(r)
	r.Until("the wider policy", func() bool { return strings.Contains(policy(t, r, id), `"tools.edit_approval":"session"`) })
	r.See("Ask before edits: protected files")
	choose(r, "edit", "default")
	settled(r)
	r.See("Ask before edits: outside writable")
}
