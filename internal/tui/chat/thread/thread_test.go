package thread_test

import (
	"context"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// field is a message field and nothing else, and a panel is a list. seen is the chat as it was drawn last.
func start(t *testing.T, seen *thread.Chat, prepare ...func(string, link.Conn)) *harness.Rig {
	list := component.View(func(c *state.Ctx) element.Node {
		ref := state.UseRef(c, component.ListHandle{})
		ui.UseArrival(c, func() ui.Target { return ref.Current })
		return component.List(component.ListProps[string]{Ref: ref, Label: "Panel", Items: []string{"One", "Two"}})
	})
	body := component.View(func(c *state.Ctx) element.Node {
		chat := state.Use(c, thread.Current)
		*seen = chat
		ui.UseArrival(c, func() ui.Target { return chat.Field.Current })
		var panel element.Node
		if chat.Panel != thread.NoPanel {
			panel = list()
		}
		var held element.Node
		if who := thread.UseHolder(c); who != "" {
			held = component.Text("Held: " + who)
		}
		return component.Col(component.Props{Style: ui.Fill}, panel, held, component.Input(component.InputProps{Ref: chat.Field, Label: "Message",
			Value: state.Bind(chat.Draft.Get().Text, func(text string) { chat.Draft.Set(thread.Draft{Text: text}) })}))
	})
	return harness.Start(t, harness.Options{Prepare: func(dir string, conn link.Conn) {
		for _, fill := range prepare {
			fill(dir, conn)
		}
	}, Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat",
		Wide: true, Console: true, Targets: thread.Targets, View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return body() }) }}}}}})
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// TestClosingAPanelReturnsToTheField opens a panel, which takes the keyboard, and closes it with Esc.
func TestClosingAPanelReturnsToTheField(t *testing.T) {
	var chat thread.Chat
	r := start(t, &chat)
	r.Type("half a thought")
	r.Act(func() { chat.Show(thread.Queue, "") })
	r.Until("the panel to have the focus", func() bool { return r.Focus() == "listbox Panel" })
	r.Keys("esc")
	r.Until("the field to have the focus", func() bool { return r.Focus() == "textbox Message" })
	r.Type(" more")
	if got := chat.Draft.Get().Text; got != "half a thought more" {
		t.Fatalf("The draft is %q.", got)
	}
}

// TestAPanelKeepsTheKeyboardItIsOwed ends setup, which gives the keyboard to the message field, while an open panel still waits for its data.
func TestAPanelKeepsTheKeyboardItIsOwed(t *testing.T) {
	var chat thread.Chat
	var arrive func(bool)
	list := component.View(func(c *state.Ctx) element.Node {
		ref := state.UseRef(c, component.ListHandle{})
		ui.UseArrival(c, func() ui.Target { return ref.Current })
		return component.List(component.ListProps[string]{Ref: ref, Label: "Panel", Items: []string{"One", "Two"}})
	})
	body := component.View(func(c *state.Ctx) element.Node {
		here, set := state.UseState(c, false)
		chat, arrive = state.Use(c, thread.Current), set
		var panel element.Node
		if chat.Panel != thread.NoPanel && here {
			panel = list()
		}
		return component.Col(component.Props{Style: ui.Fill}, panel, component.Input(component.InputProps{Ref: chat.Field, Label: "Message"}))
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat",
		Wide: true, Console: true, Targets: thread.Targets, View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return body() }) }}}}}})
	r.Until("setup to be due", func() bool { return chat.First.Due })
	r.Act(func() { chat.Show(thread.Queue, "") })
	r.Until("the panel", func() bool { return chat.Panel == thread.Queue })
	if _, err := setupv1connect.NewSetupServiceClient(r.Conn).Skip(background(t), &setupv1.SkipRequest{}); err != nil {
		t.Fatal(err)
	}
	r.Until("setup to be over", func() bool { return !chat.First.Due })
	r.Act(func() { arrive(true) })
	r.Until("the panel to have the keyboard", func() bool { return r.Focus() == "listbox Panel" })
	r.Keys("esc")
	r.Until("the field to have the keyboard", func() bool { return r.Focus() == "textbox Message" })
}

// TestWorkWaitsForTheSessionOnce asks for the session three times before there is one. One session starts, and each asker hears of it once.
func TestWorkWaitsForTheSessionOnce(t *testing.T) {
	var chat thread.Chat
	r := start(t, &chat)
	var told []string
	r.Act(func() {
		for range 3 {
			chat.Begin(func(id string) { told = append(told, id) })
		}
	})
	r.Until("the session", func() bool { return len(told) >= 3 })
	r.Advance(200 * time.Millisecond)
	if len(told) != 3 || told[0] == "" || told[0] != told[1] || told[1] != told[2] || chat.ID != told[0] {
		t.Fatalf("The askers heard %q, and the chat is in %q.", told, chat.ID)
	}
}

// TestAFailedStartLetsGo starts in a folder that is not there in a worktree of its own, which the server refuses. What waited for the
// session does not run with the next one.
func TestAFailedStartLetsGo(t *testing.T) {
	var chat thread.Chat
	r := start(t, &chat)
	folder := chat.Start.Get()
	r.Act(func() { chat.Start.Set(thread.Start{Directory: t.TempDir(), Worktree: "yes"}) })
	old := false
	r.Act(func() { chat.Begin(func(string) { old = true }) })
	r.Until("the start to begin", func() bool { return chat.Beginning })
	r.Until("the start to fail", func() bool { return !chat.Beginning })
	r.See("Start the conversation failed")
	if chat.ID != "" {
		t.Fatal("A session started all the same.")
	}
	r.Act(func() { chat.Start.Set(folder) })
	fresh := false
	r.Act(func() { chat.Begin(func(string) { fresh = true }) })
	r.Until("the second start", func() bool { return fresh })
	if old {
		t.Fatal("What waited for the failed start ran with the next one.")
	}
}

// TestDraftsStayWithTheirConversation writes in two conversations and an empty one, and opens a third with a draft.
func TestDraftsStayWithTheirConversation(t *testing.T) {
	var chat thread.Chat
	r := start(t, &chat)
	var ids []string
	for range 3 {
		made, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Create(background(t), &sessionsv1.CreateRequest{Directory: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, made.GetSession().GetId())
	}
	holds := func(want string) {
		t.Helper()
		r.Until("the draft "+want, func() bool { return chat.Draft.Get().Text == want && r.Focus() == "textbox Message" })
	}
	r.Type("for a new one")
	r.Act(func() { chat.Open("", ids[0]) })
	holds("")
	r.Type("for the first")
	r.Act(func() { chat.Open("default", ids[1]) })
	holds("")
	r.Type("for the second")
	r.Act(func() { chat.Open("default", ids[0]) }) // The same conversation, with its profile named.
	holds("for the first")
	r.Act(func() { chat.OpenWith("", ids[2], thread.Draft{Text: "brought along"}) })
	holds("brought along")
	r.Act(func() { chat.Open("", ids[1]) })
	holds("for the second")
	r.Act(func() { chat.Open("", "") })
	holds("for a new one")
}

// TestOpeningLeavesEveryStepOfAPanel opens a conversation from the third step of a panel in a narrow window. The panel is gone, and Esc
// has nothing of it to go back to.
func TestOpeningLeavesEveryStepOfAPanel(t *testing.T) {
	var chat thread.Chat
	r := start(t, &chat)
	r.Resize(harness.Small)
	for _, argument := range []string{"", "one", "two"} {
		r.Act(func() { chat.Show(thread.Agents, argument) })
	}
	r.Until("the third step", func() bool { return chat.Panel == thread.Agents && chat.About == "two" })
	r.Act(func() { chat.Open("", "") })
	r.Until("the panel to be gone", func() bool { return chat.Panel == thread.NoPanel && r.Focus() == "textbox Message" })
	r.Act(func() { chat.Show(thread.Agents, "again") })
	r.Until("the panel once more", func() bool { return chat.About == "again" })
	r.Keys("esc")
	r.Until("one step back", func() bool { return chat.Panel == thread.NoPanel })
}

// TestCommandsOpenWhatTheyShow sends commands in a conversation. Each opens its panel or control here, also one whose view shares its name
// with a page elsewhere, and /resume with an ID opens that conversation.
func TestCommandsOpenWhatTheyShow(t *testing.T) {
	var chat thread.Chat
	r := start(t, &chat, func(_ string, conn link.Conn) { harness.NewModel(t).Connect(t, conn) })
	var made *sessionsv1.CreateResponse
	for _, title := range []string{"Garden in spring", "Garden in autumn"} {
		var err error
		if made, err = sessionsv1connect.NewSessionServiceClient(r.Conn).Create(background(t), &sessionsv1.CreateRequest{Directory: t.TempDir(), Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	r.Act(func() { chat.Begin(func(string) {}) })
	r.Until("the conversation", func() bool { return chat.ID != "" })
	first := chat.ID
	for _, one := range []struct {
		line  string
		panel thread.Panel
		about string
	}{{"/usage", thread.Usage, ""}, {"/context", thread.Context, ""}, {"/goal", thread.Goal, ""}, {"/history", thread.History, ""}, {"/rollback", thread.History, "checkpoints"},
		{"/agents", thread.Agents, ""}, {"/processes", thread.Processes, ""}, {"/queue", thread.Queue, ""}, {"/resume search garden", thread.Chats, "garden"}, {"/resume all", thread.Chats, ""}} {
		r.Act(func() { chat.Say(one.line) })
		r.Until("the panel of "+one.line, func() bool { return chat.Panel == one.panel && chat.About == one.about })
		r.Act(func() { chat.Hide() })
		r.Until("the panel to close", func() bool { return chat.Panel == thread.NoPanel })
	}
	for i, control := range []string{"model", "reasoning", "personality"} {
		r.Act(func() { chat.Say("/" + control) })
		r.Until("the control "+control, func() bool { return chat.Want == thread.Want{Control: control, Seq: i + 1} })
	}
	if chat.ID != first {
		t.Fatalf("The conversation changed to %s.", chat.ID)
	}
	r.Act(func() { chat.Say("/resume " + made.GetSession().GetId()) })
	r.Until("the other conversation", func() bool { return chat.ID == made.GetSession().GetId() })
	if chat.Panel != thread.NoPanel {
		t.Fatalf("The panel %s opened with it.", chat.Panel)
	}
}

// TestAHeldConversationNamesWhoHoldsIt opens a conversation that another client began and holds. The window may not write to it and says who has it,
// as far as the server tells. Its own conversation it may write to, before the server runs it and after.
func TestAHeldConversationNamesWhoHoldsIt(t *testing.T) {
	var chat thread.Chat
	theirs := ""
	r := start(t, &chat, func(_ string, conn link.Conn) {
		harness.NewModel(t).Connect(t, conn)
		done, err := agentv1connect.NewAgentServiceClient(conn).Send(background(t), &agentv1.SendRequest{Text: "theirs", Surface: icebath.KindTUI})
		if err != nil {
			t.Fatal(err)
		}
		theirs = done.GetSessionId()
	})
	r.Act(func() { chat.Open("", theirs) })
	r.Until("the conversation held by the other client", func() bool { _, has := chat.Now(); return has && !chat.Mine() })
	r.See("Held: Another window")
	r.Act(func() { chat.Open("", "") })
	r.Act(func() { chat.Say("/status") })
	r.Until("a conversation of its own", func() bool { return chat.ID != "" && chat.ID != theirs && chat.State().GetMine() && chat.Mine() })
	r.Gone("Held: ")
}
