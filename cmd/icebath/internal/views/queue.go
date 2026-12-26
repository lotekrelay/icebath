package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// queueView lists the messages waiting for the current reply in the active session.
func queueView() View {
	return View{
		Target: "queue", Also: []string{"q"}, Title: "Queued messages",
		About: "Messages waiting for the current reply, and how new messages behave during a reply", Group: GroupSession,
		Words:  "pending waiting held steer busy interrupt later next reorder",
		Render: func(open Open) m.Node { return queuePage(open) },
	}
}

// queueAsked holds the initial selection or dialog parsed from a /queue argument.
type queueAsked struct {
	// id is the message to choose, and place is its 1-based position in the queue
	id    string
	place int
	// edit opens the chosen message for editing, remove asks to take it out, add queues a message, and busy opens the busy-input picker
	edit, remove, add, busy bool
	// text is the replacement text for editing, or the message to add
	text string
}

// queueRead returns what argument asks the view to open on.
func queueRead(argument string) queueAsked {
	raw := strings.TrimSpace(argument)
	head, rest, _ := strings.Cut(raw, " ")
	verb, rest := strings.ToLower(head), strings.TrimSpace(rest)
	words := strings.Fields(rest)
	n := 0
	if len(words) > 0 {
		n, _ = strconv.Atoi(words[0])
	}
	switch {
	case raw == "" || rest == "" && (verb == "list" || verb == "ls" || verb == "show" || verb == "send" || verb == "clear"):
		return queueAsked{}
	case rest == "" && (verb == "busy" || verb == "queue" || verb == "steer" || verb == "interrupt" || verb == "status" || verb == "reset"):
		return queueAsked{busy: true}
	case verb == "add":
		return queueAsked{add: true, text: rest}
	case (verb == "edit" || verb == "set") && n > 0:
		return queueAsked{place: n, edit: true, text: strings.TrimSpace(strings.TrimPrefix(rest, words[0]))}
	case (verb == "rm" || verb == "remove" || verb == "delete" || verb == "del" || verb == "pop" || verb == "drop") && n > 0:
		return queueAsked{place: n, remove: true}
	case (verb == "move" || verb == "steer") && n > 0:
		return queueAsked{place: n}
	}
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		return queueAsked{place: n}
	}
	if !strings.ContainsAny(raw, " \n") {
		return queueAsked{id: raw}
	}
	return queueAsked{add: true, text: raw}
}

// queuePage draws the messages that wait in the shown session, in the order the agent reads them, and edits, reorders, steers,
// sends and removes them. It also sets what a message sent during a reply does.
var queuePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown := m.UseStore(c, app.Shown)
	asked := queueRead(open.Argument)
	picked, setPicked := m.UseState(c, asked.id)
	sid := shown.ID
	settled := shown.T != nil && shown.T.Settled()
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.ListQueueResponse, error) {
		if sid == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).ListQueue(ctx, &agentv1.ListQueueRequest{SessionId: sid})
	}, nil, sid)

	messages, why := listed.Value.GetMessages(), listed.Value.GetHeld()
	busy, mode := false, ""
	if settled {
		messages, why = shown.T.Queue().GetMessages(), shown.T.Queue().GetHeld()
	}
	if shown.T != nil {
		busy, mode = shown.T.Busy(), shown.T.State().GetBusyInputMode()
	}
	ready := settled || listed.Ready
	place, slot, slots := map[string]int{}, map[string]int{}, 0
	for n, pending := range messages {
		place[pending.GetId()] = n + 1
		if pending.GetState() != agentv1.PendingState_PENDING_STATE_STEERING {
			slots++
			slot[pending.GetId()] = slots
		}
	}
	choose := picked
	if choose == "" && asked.place > 0 && asked.place <= len(messages) {
		choose = messages[asked.place-1].GetId()
	}

	said := func(text string) {
		if strings.TrimSpace(text) != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Queue"), Text: text, Key: "queue"})
		}
	}
	add := func(text string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Queue a message"), Action: w.As("verb", "Queue"), Close: close,
				About:  w.T("The agent reads it after the current reply finishes. If no reply is running, it is sent immediately."),
				Fields: []kit.Field{{Key: "text", Label: w.T("Message"), Kind: kit.FieldLong, Value: text, Needed: true}},
				Submit: func(ctx context.Context, values map[string]string) error {
					told, err := agentsCommand(ctx, app, "/queue add "+strings.TrimSpace(values["text"]))
					if err == nil {
						said(told)
						listed.Reload()
					}
					return err
				}})
		})
	}
	edit := func(pending *agentv1.Pending, text string) {
		id := pending.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Edit the queued message"), Action: w.T("Save"), Close: close,
				About:  w.T("The agent reads the new text instead of the original message. Attachments stay with the message."),
				Fields: []kit.Field{{Key: "text", Label: w.T("Message"), Kind: kit.FieldLong, Value: cmp.Or(text, pending.GetText()), Needed: true}},
				Submit: func(ctx context.Context, values map[string]string) error {
					_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.EditQueuedResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).EditQueued(ctx, &agentv1.EditQueuedRequest{SessionId: sid, Id: id,
							Text: strings.TrimSpace(values["text"])})
					})
					if err == nil {
						listed.Reload()
					}
					return err
				}})
		})
	}
	remove := func(pending *agentv1.Pending) {
		id := pending.GetId()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Take this message out of the queue?"), Detail: kit.OneLine(pending.GetText()),
				About: w.T("The agent never reads it, and its attachments go with it."), Action: w.T("Remove"), Danger: true, Close: close,
				Run: func(ctx context.Context) error {
					_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.RemoveQueuedResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).RemoveQueued(ctx, &agentv1.RemoveQueuedRequest{SessionId: sid, Id: id,
							RequestId: uuid.NewString()})
					})
					if err == nil {
						listed.Reload()
					}
					return err
				}})
		})
	}
	release := func() {
		run.Do(w.T("Queue"), func(ctx context.Context, conn core.Conn) error {
			told, err := agentv1connect.NewAgentServiceClient(conn).ReleaseQueue(ctx, &agentv1.ReleaseQueueRequest{SessionId: sid,
				RequestId: uuid.NewString()})
			if err == nil {
				said(told.GetSaid())
			}
			return err
		}, listed.Reload)
	}
	empty := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Take every message out of the queue?"), Action: w.T("Clear"), Danger: true, Close: close,
				Detail: w.N(len(messages), "%d message waits", "%d messages wait", len(messages)),
				About:  w.T("The agent never reads them, and their attachments go with them."),
				Run: func(ctx context.Context) error {
					told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.ClearQueueResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).ClearQueue(ctx, &agentv1.ClearQueueRequest{SessionId: sid})
					})
					if err == nil {
						said(told.GetSaid())
						listed.Reload()
					}
					return err
				}})
		})
	}
	choice := func() {
		nav.Ask(func(close func()) m.Node { return queueBusy(queueBusyProps{session: sid, close: close}) })
	}

	once := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if once.Current || !ready || sid == "" {
			return nil
		}
		once.Current = true
		var chosen *agentv1.Pending
		if asked.place > 0 && asked.place <= len(messages) {
			chosen = messages[asked.place-1]
		}
		switch {
		case asked.busy:
			choice()
		case asked.add:
			add(asked.text)
		case asked.edit && chosen != nil:
			edit(chosen, asked.text)
		case asked.remove && chosen != nil:
			remove(chosen)
		}
		return nil
	}, ready, sid)

	page := kit.PageProps{Title: w.T("Queued messages"), Close: open.Close, Busy: run.Busy || (listed.Loading && listed.Ready)}
	if sid == "" {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Title: w.T("No session is open"),
			About:  w.T("Messages wait in a session queue while the agent replies. Open or start a session first."),
			Action: &kit.Action{Title: w.T("Open session"), Run: nav.Home}}))
	}
	notes := make([]string, 0, 2)
	if len(messages) > 0 {
		notes = append(notes, w.N(len(messages), "%d message waiting", "%d messages waiting", len(messages)))
	}
	if words := queueMode(w, mode); words != "" {
		notes = append(notes, words)
	}
	page.Note = strings.Join(notes, ", ")
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("new"), Run: func() { add("") }},
		{Key: "h", Title: w.T("send held"), Off: off(why == "", w.T("No messages are held.")), Run: release},
		{Key: "D", Title: w.T("clear"), Danger: true, Off: off(len(messages) == 0, w.T("No messages are waiting.")), Run: empty},
		{Key: "b", Title: w.T("what new messages do"), Run: choice},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("agent.busy_input_mode") }},
	}
	if !ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}
	return kit.Browse(kit.BrowseProps[*agentv1.Pending]{
		Page: page, ID: "queue", Items: messages, Choose: choose, Wide: true,
		Chosen: func(pending *agentv1.Pending) { setPicked(pending.GetId()) },
		Empty: kit.EmptyProps{Problem: listed.Problem, Title: w.T("No queued messages"),
			About:  w.T("Messages sent while the agent is replying wait here. You can edit, reorder, or steer them into the active reply."),
			Action: &kit.Action{Title: w.T("Queue a message"), Run: func() { add("") }}},
		Row: func(pending *agentv1.Pending) kit.Row {
			// The heading over the row says how far the message is, so the note only says whom it is for or who read it.
			_, tone, group := queueState(w, pending, why)
			note := ""
			switch {
			case pending.GetSubagent() != "":
				note = w.T("for the subagent working on “%s”", kit.OneLine(pending.GetSubagent()))
			case len(pending.GetReached()) > 0:
				note = w.T("read by %s", w.List(pending.GetReached()...))
			}
			badge := ""
			if pending.GetResult() {
				badge = w.T("result")
			}
			return kit.Row{Key: pending.GetId(), Title: kit.OneLine(pending.GetText()), Note: note, Badge: badge, Tone: tone, Group: group}
		},
		Detail: func(pending *agentv1.Pending) m.Node {
			word, tone, _ := queueState(w, pending, why)
			kind := w.T("Your message")
			if pending.GetResult() {
				kind = w.T("A result a background subagent sent")
			}
			reached, because := "", ""
			if len(pending.GetReached()) > 0 {
				reached = w.List(pending.GetReached()...)
			}
			if pending.GetState() == agentv1.PendingState_PENDING_STATE_HELD {
				because = why
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, w.T("Message %d", place[pending.GetId()]), kind),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: word, Tone: tone},
					{Name: w.T("For"), Value: kit.OneLine(pending.GetSubagent())},
					{Name: w.T("Read by"), Value: reached},
					{Name: w.T("Held because"), Value: because},
				}),
				kit.Part(th, w.T("Text"), m.Text(kit.Clean(pending.GetText()), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))),
			)
		},
		Actions: func(pending *agentv1.Pending) []kit.Action {
			id, at := pending.GetId(), slot[pending.GetId()]
			steering := pending.GetState() == agentv1.PendingState_PENDING_STATE_STEERING
			held := pending.GetState() == agentv1.PendingState_PENDING_STATE_HELD
			move := func(to int) {
				run.Do(w.T("Queue"), func(ctx context.Context, conn core.Conn) error {
					_, err := agentv1connect.NewAgentServiceClient(conn).MoveQueued(ctx, &agentv1.MoveQueuedRequest{SessionId: sid, Id: id,
						To: int32(to)})
					return err
				}, listed.Reload)
			}
			primary := kit.Action{Key: "enter", Title: w.T("steer now"), Main: true, Run: func() {
				run.Do(w.T("Queue"), func(ctx context.Context, conn core.Conn) error {
					told, err := agentv1connect.NewAgentServiceClient(conn).SteerQueued(ctx, &agentv1.SteerQueuedRequest{SessionId: sid, Id: id,
						RequestId: uuid.NewString()})
					if err == nil {
						said(told.GetSaid())
					}
					return err
				}, listed.Reload)
			}}
			switch {
			case held:
				primary = kit.Action{Key: "enter", Title: w.T("send now"), Main: true, Run: release}
			case steering:
				primary.Off = w.T("The agent will already read this at its next step.")
			case pending.GetResult():
				primary.Off = w.T("A background result goes in its own reply.")
			case !busy:
				primary.Off = w.T("No reply is running, so it will be sent next.")
			}
			unmoved := w.T("The running reply will read this message at its next step, so it cannot be reordered.")
			text := pending.GetText()
			redirect := kit.Action{Key: "I", Title: w.T("redirect now"),
				Off: cmp.Or(off(pending.GetResult(), w.T("A background result goes in its own reply.")),
					off(!busy, w.T("No reply is running, so it will be sent next."))),
				Run: func() {
					run.Do(w.T("Queue"), func(ctx context.Context, conn core.Conn) error {
						agent := agentv1connect.NewAgentServiceClient(conn)
						told, err := agent.Redirect(ctx, &agentv1.RedirectRequest{SessionId: sid, Text: text, RequestId: uuid.NewString()})
						if err != nil {
							return err
						}
						switch told.GetStatus() {
						case "rejected":
							return errors.New(w.T("No reply is running, so it will be sent next."))
						case "redirected":
							said(w.T("The reply starts over with this message."))
						case "steered":
							said(w.T("The agent reads this message at its next step."))
						case "queued":
							said(w.T("The reply cannot take it yet, so it waits for the next one."))
						}
						_, err = agent.RemoveQueued(ctx, &agentv1.RemoveQueuedRequest{SessionId: sid, Id: id, RequestId: uuid.NewString()})
						return err
					}, listed.Reload)
				}}
			return []kit.Action{
				primary,
				redirect,
				{Key: "e", Title: w.T("edit"), Run: func() { edit(pending, "") },
					Off: cmp.Or(off(pending.GetResult(), w.T("A background result cannot be edited. Send it or remove it.")),
						off(len(pending.GetReached()) > 0, w.T("Subagents have already read this message, so it cannot be edited.")))},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { remove(pending) }},
				{Key: "K", Title: w.T("move up"), Run: func() { move(at - 1) }, Off: cmp.Or(off(steering, unmoved), off(at <= 1, w.T("Already first in the queue.")))},
				{Key: "J", Title: w.T("move down"), Run: func() { move(at + 1) }, Off: cmp.Or(off(steering, unmoved), off(at >= slots, w.T("Already last in the queue.")))},
				{Key: "c", Title: w.T("copy"), Run: func() {
					clip.Copy(pending.GetText())
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Queue"), Text: w.T("Copied to clipboard."), Key: "queue-copy"})
				}},
			}
		},
	})
})

// queueState says how far along a waiting message is: a few words, its mark's tone, and the heading it goes under.
func queueState(w *lang.Language, pending *agentv1.Pending, why string) (string, core.Tone, string) {
	switch pending.GetState() {
	case agentv1.PendingState_PENDING_STATE_STEERING:
		return w.T("read at the next step"), core.ToneGood, w.T("Read at the next step")
	case agentv1.PendingState_PENDING_STATE_HELD:
		if why != "" {
			return w.T("held"), core.ToneWarn, w.T("Held because %s", why)
		}
		return w.T("held"), core.ToneWarn, w.T("Held")
	}
	return w.T("sent after this reply"), core.ToneInfo, w.T("Sent after this reply")
}

// queueModes lists what a message sent during a reply can do, each by the value SetBusy takes.
func queueModes(w *lang.Language) []kit.Option {
	return []kit.Option{
		{Value: "queue", Title: w.T("Wait in the queue"), About: w.T("It waits until the reply ends.")},
		{Value: "steer", Title: w.T("Steer the reply"), About: w.T("The agent reads it at its next step.")},
		{Value: "interrupt", Title: w.T("Interrupt the reply"), About: w.T("It stops the reply and goes next.")},
	}
}

// queueMode says in a few words what a message sent during a reply does in mode. It returns nothing when the client does not know
// the mode.
func queueMode(w *lang.Language, mode string) string {
	switch mode {
	case "queue":
		return w.T("new messages wait")
	case "steer":
		return w.T("new messages steer the reply")
	case "interrupt":
		return w.T("new messages interrupt the reply")
	}
	return ""
}

// queueBusyProps configure the choice of what a message sent during a reply does.
type queueBusyProps struct {
	// session is the session the choice applies to
	session string
	// close closes the dialog
	close func()
}

// queueBusy lets the user choose what a message sent during a reply does in the session, or let it follow the profile's setting.
var queueBusy = m.Component(func(c *m.Ctx, p queueBusyProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	chat := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.ChatResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Chat(ctx, &agentv1.ChatRequest{SessionId: p.session})
	}, nil, p.session)
	options := queueModes(w)
	for n := range options {
		if options[n].Value == chat.Value.GetBusy() {
			options[n].Badge = w.T("in use")
		}
	}
	options = append(options, kit.Option{Value: "default", Title: w.T("Follow profile setting"), About: w.T("Uses the profile's default setting.")})
	current := "default"
	if chat.Value.GetOwnBusy() {
		current = chat.Value.GetBusy()
	}
	return kit.Pick(kit.PickProps{Title: w.T("What should a message sent during a reply do?"), Options: options, Current: current,
		About:   w.T("Applies to this session only."),
		Loading: !chat.Ready && chat.Problem == "", Problem: chat.Problem, Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			request := &agentv1.SetBusyRequest{SessionId: p.session, Mode: value}
			if value == "default" {
				request = &agentv1.SetBusyRequest{SessionId: p.session, Clear: true}
			}
			told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.SetBusyResponse, error) {
				return agentv1connect.NewAgentServiceClient(conn).SetBusy(ctx, request)
			})
			if err == nil && strings.TrimSpace(told.GetSaid()) != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Queue"), Text: told.GetSaid(), Key: "busy"})
			}
			return err
		}})
})
