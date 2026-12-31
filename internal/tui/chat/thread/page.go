package thread

import (
	"cmp"
	"context"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// panelFrom is the width from which a panel stands beside the transcript.
const panelFrom = 120

// Targets are the server's names for what the panels and controls show, for the page that holds the conversation. "usage", "goals" and
// "model" are left out, since they also name a page of another place. A command sent in this conversation still opens the panel or the
// control for them.
var Targets = []string{Talk, "resume", "search", "reasoning", "personality", "agents", "queue", "rollback", "history", "context",
	"processes", "size", "agent.aliases", "agent.quick_commands", "agent.personalities"}

// lowUnder is the height of the page under which what stands above the message field keeps to one line.
const lowUnder = 30

// Talk is the target that starts or ends voice. The page does nothing for it, and the voice part acts on [Chat.Visit].
const Talk = "talk"

// panels are the panels the server's names open.
var panels = map[string]Panel{"resume": Chats, "search": Chats, "agents": Agents, "goals": Goal, "queue": Queue, "rollback": History,
	"history": History, "context": Context, "usage": Usage, "size": Context, "processes": Processes}

// controls are the server's names for a control of the status row.
var controls = map[string]bool{"model": true, "reasoning": true, "personality": true}

type pageProps struct {
	visit shell.Visit
	body  func() element.Node
	wide  bool
	rows  int
}

// Page follows the conversation the page was opened on and provides it to body. It is the one place that decides which conversation
// shows.
func Page(v shell.Visit, body func() element.Node) element.Node {
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
		return page(pageProps{v, body, size.W >= panelFrom, size.H})
	})
}

// place names a conversation.
type place struct{ profile, id string }

// found is a conversation the server found for a command, to be opened. seq counts them.
type found struct {
	place
	seq int
}

// key names the draft of a conversation. An empty profile is the window's.
func (p place) key(window string) string {
	if p.id == "" {
		return "new"
	}
	return cmp.Or(p.profile, window) + "/" + p.id
}

// drafts holds the draft of every conversation.
type drafts struct {
	count int // Counts changes.
	by    map[string]Draft
}

func (d drafts) with(key string, draft Draft) drafts {
	by := maps.Clone(d.by)
	if by == nil {
		by = map[string]Draft{}
	}
	if by[key] = draft; draft.Empty() && draft.Edits == 0 && draft.Queued == "" && draft.Why == "" {
		delete(by, key)
	}
	return drafts{d.count + 1, by}
}

var page = component.New(func(c *state.Ctx, p pageProps) element.Node {
	l, here := state.Use(c, link.Current), state.Use(c, ui.Here)
	server := state.Use(c, l.Server())

	// What is followed keeps its first ID while the session goes on under others, so its transcript stays.
	shown, show := state.UseState(c, place{})
	// A conversation has its profile by name from the start. The server names it once the first message started one, and everything that is read
	// for the profile would lose what it shows for a moment if it had none before.
	shown.profile = cmp.Or(shown.profile, server.Profile)
	spot, look := state.UseState(c, Spot{})
	talk := link.Session(c, shown.profile, shown.id)
	at := shown
	if now, has := talk.Value(); has && now.Session != "" {
		at.id = now.Session
	}

	all := useDrafts(c, server.Profile, at, shown)
	draft := state.Bind(all.Get().by[at.key(server.Profile)], func(next Draft) {
		all.Update(func(d drafts) drafts { return d.with(at.key(server.Profile), next) })
	})
	start := state.UseBinding(c, state.Default(Start{}))
	folder := startFolder(server)
	state.UseEffect(c, func() state.Cleanup { // The folder of this window means nothing on another computer.
		start.Set(Start{Directory: folder})
		return nil
	}, state.On(server.Join, folder))

	field, log := state.UseRef(c, component.TextHandle{}), state.UseRef(c, Transcript{})
	word, argument, _ := strings.Cut(here.Item, " ")
	chat := Chat{Profile: at.profile, ID: at.id, Talk: talk, Start: start, Draft: draft, Field: field, Log: log, Wide: p.wide, Rows: p.rows, Low: p.rows < lowUnder, Panel: Panel(word), About: argument, At: spot, Visit: p.visit}
	useBar(c, &chat)
	was := chat.State()
	chat.Knobs = link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.ChatResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Chat(ctx, &agentv1.ChatRequest{SessionId: at.id, Profile: at.profile})
	}, at.id, at.profile, was.GetProvider(), was.GetModel(), was.GetReasoningEffort(), was.GetSpeed(), was.GetBusyInputMode(), was.GetMixture(), was.GetAccount()).On(c, "readiness")
	useDefaults(c, at.profile, chat.Knobs.Reload)
	useReady(c, chat.Knobs)

	// A panel can have steps of its own, and closing it goes back over all of them, one with each drawing.
	leaving, leave := state.UseState(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if leaving && here.Item != "" {
			here.Back()
		} else {
			leave(false)
		}
		return nil
	}, state.On(leaving, here.Item))
	chat.hide = func() { leave(here.Item != "") }
	// Closing a panel takes away what had the focus, which then goes back to the message field.
	program, open := state.Use(c, app.Current), state.UseRef(c, chat.Panel)
	state.UseEffect(c, func() state.Cleanup {
		// In a narrow window the transcript comes back into view then. The keyboard goes there only from what was read out of it.
		if open.Current != NoPanel && chat.Panel == NoPanel && (open.Current != Reader || program.Read(app.ActiveElement) == nil) {
			field.Current.Focus()
		}
		open.Current = chat.Panel
		return nil
	}, state.On(chat.Panel))
	chat.show = func(panel Panel, argument string) {
		here.Open(strings.TrimSpace(string(panel)+" "+argument), panel.Title())
	}
	chat.open = func(profile, id string, message int64) {
		show(place{profile, id})
		look(Spot{message, spot.Seq + 1})
		if !p.wide {
			chat.hide()
		}
		field.Current.Focus()
	}
	chat.keep = func(profile, id string, d Draft) {
		all.Update(func(all drafts) drafts { return all.with(place{profile, id}.key(server.Profile), d) })
	}
	want, named := state.UseBinding(c, state.Default(Want{})), state.UseBinding(c, state.Default(found{}))
	chat.Want = want.Get()
	state.UseEffect(c, func() state.Cleanup {
		if f := named.Get(); f.seq > 0 {
			chat.Open(f.profile, f.id)
		}
		return nil
	}, state.On(named.Get().seq))
	resume := link.Do(c, link.Act[string]{Name: "Open the conversation", Call: func(ctx context.Context, conn link.Conn, ref string) (link.Outcome, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: ref, Profile: at.profile, Tip: true})
		switch {
		case connect.CodeOf(err) == connect.CodeNotFound: // It asks for the list, or for a search in it.
			chat.show(Chats, searched(ref))
			return link.Outcome{}, nil
		case err != nil:
			return link.Outcome{}, err
		}
		named.Update(func(f found) found {
			return found{place{got.GetSession().GetProfile(), got.GetSession().GetId()}, f.seq + 1}
		})
		return link.Outcome{}, nil
	}})
	// view shows what the server calls target, and reports whether it is something of this conversation.
	chat.view = func(target, argument string) bool {
		switch {
		case controls[target]:
			want.Update(func(w Want) Want { return Want{target, w.Seq + 1} })
		case target == "resume" && argument != "":
			resume.Run(argument)
		case target == "rollback" && argument == "":
			chat.show(History, "checkpoints")
		case target == "history" && argument != "":
			chat.show(History, "message "+argument)
		case target == "size": // The prompt of a new conversation, also while this one goes on.
			chat.show(Context, "prompt")
		case strings.HasPrefix(target, "agent."): // What the person made for the profile: aliases, quick commands and personalities.
			chat.show(Settings, "shortcuts")
		case panels[target] != "":
			chat.show(panels[target], argument)
		default:
			return false
		}
		return true
	}
	useSending(c, &chat, at, func(to place) {
		all.Update(func(d drafts) drafts {
			return d.with(at.key(server.Profile), Draft{}).with(to.key(server.Profile), d.by[at.key(server.Profile)])
		})
		show(to)
	})

	useFirst(c, &chat, func(d Draft) {
		all.Update(func(all drafts) drafts { return all.with(place{}.key(server.Profile), d) })
	})

	shell.UseVisit(c, p.visit, func(v shell.Visit) {
		switch {
		case v.Target == Talk:
		case panels[v.Target] == "" && settingsform.Asked(v): // A search for "search" is one of the panel, not a setting.
			chat.show(Defaults, "")
		case v.Session != "":
			chat.Open(v.Profile, v.Session)
		case strings.HasSuffix(v.Line, " "):
			chat.Write(Draft{Text: v.Line})
		case v.Line != "":
			chat.Say(v.Line)
		case chat.view(v.Target, v.Argument):
		default: // A visit without a session is a new conversation.
			chat.Open("", "")
		}
	})

	stop := link.Do(c, link.Act[place]{Name: "Stop the reply", Call: func(ctx context.Context, conn link.Conn, at place) (link.Outcome, error) {
		turn := ""
		if now, has := chat.Now(); has {
			turn = now.Turn()
		}
		_, err := agentv1connect.NewAgentServiceClient(conn).Stop(ctx, &agentv1.StopRequest{SessionId: at.id, Profile: at.profile, TurnId: turn, RequestId: key()})
		return link.Outcome{}, err
	}})
	shell.UseInterrupt(c, func(by shell.Interrupt) bool {
		switch {
		case by == shell.CtrlC && !draft.Get().Empty():
			draft.Set(Draft{})
		case chat.Busy():
			stop.Run(at)
		default:
			return false
		}
		return true
	})
	title := ""
	if now, has := chat.Now(); has {
		title = now.Title()
	}
	shell.UseTitle(c, title)
	// The browser opens the same conversation with what is typed here. Only the text goes along: a paste is whole again there.
	shell.UseCarry(c, func() shell.Carry { return shell.Carry{Profile: at.profile, Session: at.id, Draft: draft.Get().Full()} })
	return element.Provide(Current, chat, component.Col(component.Props{Style: ui.Fill}, p.body()))
})

// askAgain is how often the page asks whether a model can answer while none can.
const askAgain = 5 * time.Second

// useReady is a hook that asks again whether a model can answer for as long as none can. The server says so by itself when a setting changes,
// and not when the limit of an account is over, so what waits for that would wait for good.
func useReady(c *state.Ctx, knobs link.Data[*agentv1.ChatResponse]) {
	every := time.Duration(0)
	if now, known := knobs.Value(); known && !now.GetReady() {
		every = askAgain
	}
	state.UseInterval(c, every, knobs.Reload)
}

// behind are the settings that hold for a conversation that says nothing itself.
var behind = []string{"agent.busy_input_mode", "agent.provider", "agent.model", "agent.chat_model", "agent.reasoning_effort", "agent.reasoning_overrides",
	"agent.service_tier", "agent.moa.active_preset"}

// useDefaults is a hook that runs changed each time one of the settings in behind changes, from this window or another.
func useDefaults(c *state.Ctx, profile string, changed func()) {
	count, _ := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(int), opts icebath.FollowOptions) error {
		n := 0
		return w.FollowSettings(ctx, profile, behind, func([]icebath.Change) { n++; emit(n) }, opts)
	}, profile).Value()
	seen := state.UseRef(c, 0)
	state.UseEffect(c, func() state.Cleanup {
		if seen.Current > 0 && count > seen.Current { // The first word says what holds at the start.
			changed()
		}
		seen.Current = count
		return nil
	}, state.On(count))
}

// differs is how long setup and the conversation may disagree about whether a model can answer before the conversation is believed.
const differs = 5 * time.Second

// useFirst joins first-run setup to the conversation. Setup has the keyboard while its steps show, and the message field otherwise. back puts
// a draft into the field of a new conversation.
func useFirst(c *state.Ctx, chat *Chat, back func(Draft)) {
	here := state.Use(c, ui.Here)
	send := chat.send
	// What waits is also kept on this computer, so a window that closes before a model answers does not take it along.
	kept, waits := link.Keep(c, "chat.held", Draft{}), state.UseRef(c, Sending{})
	// An open panel is owed the keyboard, also while its data is on the way, so nothing takes it for the field then.
	field := func() ui.Target { return chat.Field.Current }
	if chat.Panel != NoPanel {
		field = nil
	}
	// The field has the keyboard from the first moment, since a person writes as soon as the window is there and the server takes a while to say
	// whether setup is due. This claims nothing, so a panel or the steps of setup still get what they are owed.
	program, begun := state.Use(c, app.Current), state.UseRef(c, false)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if !begun.Current && chat.Panel == NoPanel && !ui.InDialog(program.Read(app.ActiveElement)) { // The header has it until a page takes it.
			chat.Field.Current.Focus()
		}
		begun.Current = true
		return nil
	}, state.OnMount)
	owed := state.UseRef(c, false) // A message waits. It goes out once, whoever says first that a model answers.
	out := func(text string) {
		if !owed.Current {
			return
		}
		owed.Current = false
		s := waits.Current
		if s.Text != text { // More than one message waited, and they go as one.
			s = Sending{Key: key(), Profile: chat.Profile, ID: chat.ID, Start: chat.Start.Get(), Text: text}
		}
		waits.Current = Sending{}
		kept.Set(Draft{})
		send(s)
	}
	chat.First = setup.Use(c, setup.Chat{Field: field, Send: out})
	first := chat.First
	// Setup and the conversation each say whether a model can answer, and they can say different things for long: setup keeps an answer from
	// while an account was at its limit. A message that can go out does. While the person is still choosing a model setup says that one is ready,
	// and lets the message go once they chose.
	knobs, _ := chat.Knobs.Value()
	ready := knobs.GetReady()
	after := time.Duration(-1)
	if ready && !first.Ready && first.Held != "" {
		after = differs
	}
	state.UseTimeout(c, after, func() {
		first.Give()
		out(first.Held)
	})
	chat.hold = func(s Sending) bool {
		if ready || s.Way != Plain || s.Quiet || s.ID != "" || strings.HasPrefix(s.Text, "/") || !first.Take(s.Text) {
			return false
		}
		waits.Current, owed.Current = s, true
		held := kept.Get()
		if held.Empty() {
			held = Draft{Text: s.Words(), Folds: s.folds()}
		} else {
			held.Text, held.Folds = held.Text+"\n"+s.Words(), append(slices.Clone(held.Folds), s.folds()...)
		}
		kept.Set(held)
		return true
	}
	chat.back = func() Draft {
		if first.Give() == "" {
			return Draft{}
		}
		held := kept.Get()
		waits.Current, owed.Current = Sending{}, false
		kept.Set(Draft{})
		return held
	}
	restore := state.UseEffectEvent(c, func() {
		if left := kept.Get(); first.Held == "" && !left.Empty() {
			left.Why = "This message waited for a model when the window closed."
			kept.Set(Draft{})
			back(left)
		}
	})
	state.UseEffect(c, func() state.Cleanup { restore(); return nil }, state.OnMount)
	// The steps show only before the first message, so in a conversation the field has the keyboard also while setup wants something.
	going := first.Due && chat.ID != "" && chat.Panel == NoPanel
	state.UseLayoutEffect(c, func() state.Cleanup {
		if going && here.Take() {
			chat.Field.Current.Focus()
		}
		return nil
	}, state.On(going))
}

// startFolder returns the folder this window was started in when the server is on this computer.
func startFolder(server link.Server) string {
	if server.Remote() {
		return ""
	}
	folder, err := os.Getwd()
	if err != nil {
		return ""
	}
	return folder
}

// useDrafts keeps the drafts on this computer. A draft moves along when the conversation goes on in another session.
func useDrafts(c *state.Ctx, window string, at, shown place) state.Binding[drafts] {
	kept := link.Keep(c, "chat.drafts", map[string]Draft{})
	all := state.UseBinding(c, state.Default(drafts{by: kept.Get()}))
	last := state.UseRef(c, struct{ shown, at place }{shown, at})
	state.UseLayoutEffect(c, func() state.Cleanup {
		if was := last.Current; was.shown == shown && was.at != at && shown.id != "" {
			all.Update(func(d drafts) drafts {
				moved := d.by[was.at.key(window)]
				return d.with(was.at.key(window), Draft{}).with(at.key(window), moved)
			})
		}
		last.Current = struct{ shown, at place }{shown, at}
		return nil
	}, state.On(shown, at))

	saved := state.UseRef(c, 0)
	save := state.UseEffectEvent(c, func() {
		if now := all.Get(); now.count != saved.Current {
			saved.Current = now.count
			kept.Set(now.by)
		}
	})
	still := state.UseDebounce(c, all.Get().count, 500*time.Millisecond)
	state.UseEffect(c, func() state.Cleanup { save(); return nil }, state.On(still))
	state.UseEffect(c, func() state.Cleanup { return save }, state.OnMount)
	return all
}

// searched returns the words /resume was asked to search for, as in "search the garden" or "all find the garden", empty for the whole list.
func searched(argument string) string {
	words := strings.Fields(argument)
	for i, word := range words {
		if word = strings.ToLower(word); word == "search" || word == "find" {
			return strings.Join(words[i+1:], " ")
		}
	}
	return ""
}

// EnterDoes says what Enter does with the draft right now.
func (h Chat) EnterDoes() string {
	draft := h.Draft.Get()
	knobs, known := h.Knobs.Value()
	switch {
	case known && !knobs.GetReady() && h.First.Due && !strings.HasPrefix(draft.Text, "/") && !strings.HasPrefix(draft.Text, "!"):
		return "keeps it until a model answers"
	case known && !knobs.GetReady() && !strings.HasPrefix(draft.Text, "/") && !strings.HasPrefix(draft.Text, "!"):
		return "connects a model"
	case draft.Queued != "":
		return "saves the change"
	case draft.Edits != 0:
		return "sends it again from there"
	case strings.HasPrefix(draft.Text, "/"):
		return "runs the command"
	case strings.HasPrefix(draft.Text, "!"):
		return "runs the line"
	case !h.Busy():
		return "sends"
	}
	switch h.Handling() {
	case "steer":
		return "steers the reply"
	case "interrupt":
		return "stops the reply and sends"
	}
	return "queues it"
}

// useKeyboard is a hook that says where the keyboard is: "Message", "Transcript", or empty for anywhere else.
func useKeyboard(c *state.Ctx) string {
	return state.Use(c, state.Select(app.ActiveElement, func(at *element.Host) string {
		switch {
		case at != nil && at.Role() == "textbox" && at.Label() == "Message", at != nil && at.Role() == "listbox" && at.Label() == "Transcript":
			return at.Label()
		}
		return ""
	}))
}

// EnterDoes says what Enter does right now, empty while the keyboard is not in the message field.
func EnterDoes(c *state.Ctx) string {
	h := state.Use(c, Current)
	if useKeyboard(c) != "Message" {
		return ""
	}
	return h.EnterDoes()
}

// EscDoes says what Esc does right now, empty when nothing.
func EscDoes(c *state.Ctx) string {
	h, nav, at := state.Use(c, Current), state.Use(c, shell.Current), useKeyboard(c)
	draft := h.Draft.Get()
	switch {
	case at == "Transcript":
		return "goes to the message"
	case at == "Message" && (draft.Edits != 0 || draft.Queued != ""):
		return "leaves the message as it was"
	case h.Panel != NoPanel && nav.Behind() != h.Panel.Title(): // Else it is a step inside the panel.
		return "closes " + h.Panel.Title()
	case nav.Behind() != "":
		return "goes back to " + nav.Behind()
	case h.Busy():
		return "stops the reply"
	}
	return ""
}
