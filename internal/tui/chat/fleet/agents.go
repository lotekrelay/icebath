package fleet

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// address is what the panel of the subagents is opened for. The zero address is the panel itself.
type address struct {
	id    string // A subagent, of the conversation or of the saved tree.
	saved string // The file of a saved tree, or the place of a reply among the saved ones of the conversation, 1 being the last.
	with  string // The file of the tree that saved is compared with.
	list  bool   // The list of the saved trees.
	every bool   // The list has those of every conversation.
}

// String returns the argument that opens the address. A subagent of the conversation is its ID alone.
func (a address) String() string {
	switch {
	case a.with != "":
		return "compare\n" + a.saved + "\n" + a.with
	case a.saved != "":
		return "saved\n" + a.saved + "\n" + a.id
	}
	return a.id
}

// parse reads the argument the panel was opened for, which is one of String or what /replay was given after the word replay.
func parse(argument string) address {
	if what, asked := strings.CutPrefix(argument, "replay"); asked {
		return replay(strings.TrimSpace(what))
	}
	parts := append(strings.Split(argument, "\n"), "", "")
	switch parts[0] {
	case "compare":
		return address{saved: parts[1], with: parts[2]}
	case "saved":
		return address{saved: parts[1], id: parts[2]}
	}
	return address{id: argument}
}

// replay returns what /replay shows for its argument.
func replay(what string) address {
	switch lower := strings.ToLower(what); {
	case lower == "list", lower == "ls":
		return address{list: true}
	case lower == "all", lower == "list all", lower == "ls all":
		return address{list: true, every: true}
	case strings.HasPrefix(lower, "load"):
		return address{saved: strings.TrimSpace(what[len("load"):])}
	case lower == "", lower == "last":
		return address{saved: "1"}
	}
	return address{saved: what}
}

// shape is how the panel uses its room.
type shape struct {
	beside  bool // The detail stands beside the tree.
	stacked bool // The detail stands under the tree.
	roomy   bool // A row of the tree has room for everything on one line.
}

func shapeOf(size style.Size) shape {
	s := shape{beside: size.W >= 130}
	s.stacked = !s.beside && size.H >= 26
	s.roomy = !s.beside && size.W >= 110 || size.W >= 220
	return s
}

var agentsView = component.View(func(c *state.Ctx) element.Node {
	if state.Use(c, thread.Current).ID == "" {
		return none()
	}
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node { return agents(shapeOf(size)) })
})

// none says how subagents come to be.
var none = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	return ui.Empty("No subagents", "The agent starts subagents when a task has parts that can be done side by side. Each works on its own and "+
		"reports back. Ask for them in your message to be sure.",
		ui.Can("Ask for subagents", "a", func() { chat.Insert("Use subagents to ") }))
})

// agents is the panel of a conversation that has started. What is opened from the tree or the list stands in their place, and Esc goes
// back to them as they were left.
var agents = component.New(func(c *state.Ctx, s shape) element.Node {
	chat := state.Use(c, thread.Current)
	at := parse(chat.About)
	part, show := state.UseState(c, "now")
	every, all := state.UseState(c, false)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if at.list {
			show("earlier")
			all(at.every)
		}
		return nil
	}, state.On(chat.About, chat.Visit.Seq))
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.SubagentsResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Subagents(ctx, &agentv1.SubagentsRequest{SessionId: chat.ID, Profile: chat.Profile})
	}, chat.ID, chat.Profile)
	var fanout []*agentv1.Subagent
	if talk, has := chat.Now(); has {
		fanout = talk.Subagents()
	}
	known, _ := listed.Value()
	found := gather(fanout, known)
	working := 0
	for _, a := range found {
		if a.working() {
			working++
		}
	}
	useReread(c, listed, working)

	var opened element.Node
	switch {
	case at.with != "":
		opened = compare(at).Key(at.String())
	case at.saved != "":
		opened = saved(savedProps{at, s}).Key(at.saved)
	case at.id != "":
		if i := slices.IndexFunc(found, func(a *agent) bool { return a.GetId() == at.id }); i >= 0 {
			opened = reader(readerProps{agent: found[i], session: chat.ID, live: true}).Key(at.id)
		} else {
			opened = ui.Show(listed, func(*agentv1.SubagentsResponse) element.Node {
				return ui.Empty("This subagent is not here", "It belongs to an earlier reply, whose subagents are kept under Earlier replies.",
					ui.Can("Show the earlier replies", "e", func() { show("earlier"); chat.Show(thread.Agents, "") }))
			})
		}
	}
	return component.Col(component.Props{Style: ui.Fill}, element.Activity(opened == nil,
		ui.Parts("Subagents", state.Bind(part, show),
			ui.Part{ID: "now", Label: "Now", Content: ui.Show(listed, func(l *agentv1.SubagentsResponse) element.Node {
				return now(nowProps{shape: s, all: found, listed: l, reload: listed.Reload})
			})},
			ui.Part{ID: "earlier", Label: "Earlier replies", Content: earlier(earlierProps{working, every, all})})), opened)
})

// useReread reads what no stream tells again, which is the limits, the pause and what waits or failed: when a subagent starts or ends, and
// every few seconds.
func useReread[T any](c *state.Ctx, d link.Data[T], working int) {
	every := 5 * time.Second
	if working > 0 {
		every = 2 * time.Second
	}
	state.UseInterval(c, every, d.Reload)
	was := state.UseRef(c, working)
	state.UseEffect(c, func() state.Cleanup {
		if was.Current != working {
			was.Current = working
			d.Reload()
		}
		return nil
	}, state.On(working))
}

type nowProps struct {
	shape
	all    []*agent
	listed *agentv1.SubagentsResponse
	reload func()
}

// now shows the subagents of the conversation while they work, and those that ended since the conversation was opened.
var now = component.New(func(c *state.Ctx, p nowProps) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	pause := link.Do(c, link.Act[bool]{Name: "Pause new subagents", Done: func(bool, link.Outcome) { p.reload() },
		Call: func(ctx context.Context, conn link.Conn, paused bool) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).Pause(ctx, &agentv1.PauseRequest{SessionId: chat.ID, Profile: chat.Profile, Paused: paused})
			if err == nil && done.GetPaused() != paused {
				return link.Judge(false, "", ""), nil
			}
			return link.Outcome{}, err
		}})
	hold := ui.Do("Stop new ones", "p", pause, true)
	if p.listed.GetPaused() {
		hold = ui.Do("Let new ones start", "p", pause, false)
	}
	ui.UseCommands(c, hold)
	_, tick := state.UseReducer(c, func(n, by int) int { return n + by }, 0)
	var each time.Duration
	if slices.ContainsFunc(p.all, (*agent).working) {
		each = time.Second
	}
	state.UseInterval(c, each, func() { tick(1) }) // The times go on.

	limits := "Up to " + counted(words, p.listed.GetMaxConcurrentChildren(), "%s at once", "%s at once") + ", " +
		counted(words, p.listed.GetMaxSpawnDepth(), "%s level deep", "%s levels deep")
	head := ui.Quiet(limits)
	if p.listed.GetPaused() {
		head = ui.Status(ui.Attention, "New subagents may not start.")
	}
	if len(p.all) == 0 {
		return ui.Page([]element.Node{nil, head, ui.Button(hold, false)}, none())
	}
	return ui.Page([]element.Node{component.Text(totals(words, p.all)), head, ui.Button(hold, false)},
		grove(groveProps{shape: p.shape, all: p.all, session: chat.ID, live: true, address: func(id string) address { return address{id: id} }}))
})

type groveProps struct {
	shape
	all     []*agent
	session string // The conversation the subagents belong to.
	live    bool   // They belong to the conversation on screen and may still work, so they can be steered and stopped.
	address func(id string) address
}

// grove is the tree of a fan-out with the subagent under the cursor beside it, under it, or behind Enter, as the room allows.
var grove = component.New(func(c *state.Ctx, p groveProps) element.Node {
	chat := state.Use(c, thread.Current)
	list := state.UseRef(c, component.ListHandle{})
	selected, choose := state.UseState(c, "")
	query, look := state.UseState(c, "")
	all := ordered(grown(p.all))
	shown := matching(all, query)
	// The first one that matches is under the cursor while the chosen one is filtered away.
	at := slices.IndexFunc(all, func(a *agent) bool { return a.GetId() == selected && slices.Contains(shown, a) })
	if at < 0 {
		at = slices.IndexFunc(all, func(a *agent) bool { return a.holds(query) })
	}
	var on *agent
	key := ""
	if at >= 0 {
		on, key = all[at], all[at].GetId()
	}
	usePin(c, selected, key, query == "", choose)
	read := func(a *agent) { chat.Show(thread.Agents, p.address(a.GetId()).String()) }
	commands, dialog := useCommands(c, on, p.session, p.live)
	ui.UseCommands(c, commands...)
	tree := component.Col(ui.Filling(component.Props{Key: "tree", FlexGrow: 2}), forest(forestProps{label: "Subagents", all: all,
		query: state.Bind(query, look), roomy: p.roomy, list: list, selected: state.Bind(key, choose), open: read}))
	room := component.Props{Gap: 1, FlexDirection: style.Column}
	var detail element.Node
	if on != nil {
		buttons := ui.Buttons(false, append([]ui.Command{ui.Can("Read", "enter", func() { read(on) })}, commands...)...)
		if p.beside {
			room.Gap, room.AlignItems, room.FlexDirection = 3, style.Stretch, style.Row
		}
		if p.beside || p.stacked {
			detail = component.Col(ui.Filling(component.Props{Key: "on " + key, Gap: 1, FlexGrow: 3}), heading(on), buttons,
				component.ScrollView(component.ScrollViewProps{Label: on.name(), Style: style.Merge(ui.Fill, style.Style{FlexGrow: 3})}, details(on)),
				component.Col(ui.Filling(component.Props{FlexGrow: 2, MinHeight: 4}), ui.Heading("Transcript"), tail(tailProps{on, p.session, false})))
		} else {
			detail = component.Col(component.Props{Key: "buttons", FlexShrink: style.Off}, buttons)
		}
	}
	return component.Box(ui.Filling(room), tree, detail, dialog)
})

// usePin keeps the cursor on the row it stands on. Before the person moves it, it stands on the first row, and another can come before that
// one at any moment, which must not be what the next key acts on.
func usePin(c *state.Ctx, selected, key string, still bool, choose func(string)) {
	pin := key != "" && key != selected && still
	state.UseLayoutEffect(c, func() state.Cleanup {
		if pin {
			choose(key)
		}
		return nil
	}, state.On(pin, key))
}

// ordered returns a grown tree as a list, each subagent before those it started.
func ordered(top []*agent) []*agent {
	var all []*agent
	for _, a := range top {
		all = append(append(all, a), ordered(a.below)...)
	}
	return all
}

// heading names a subagent and says how it stands.
func heading(a *agent) element.Node {
	at, word := a.mark()
	return component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, ui.Title(a.name(), ui.Line, ui.Fill), component.Col(component.Props{FlexShrink: style.Off}, ui.Status(at, word)))
}

// useCommands returns what can be done with a subagent, and the dialog one of them opens.
func useCommands(c *state.Ctx, a *agent, session string, live bool) ([]ui.Command, element.Node) {
	chat := state.Use(c, thread.Current)
	steering, steer := state.UseState(c, steered{})
	child, open := state.UseState(c, "")
	state.UseEffect(c, func() state.Cleanup {
		if child != "" {
			open("")
			chat.Open(chat.Profile, child)
		}
		return nil
	}, state.On(child))
	stop := link.Do(c, link.Act[string]{Name: "Stop the subagent", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		done, err := agentv1connect.NewAgentServiceClient(conn).Interrupt(ctx, &agentv1.InterruptRequest{SessionId: session, Profile: chat.Profile,
			SubagentId: id, RequestId: request()})
		return stopped(done), err
	}})
	enter := link.Do(c, link.Act[string]{Name: "Open its session", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		got, err := agentv1connect.NewAgentServiceClient(conn).Tail(ctx, &agentv1.TailRequest{SessionId: session, Profile: chat.Profile, SubagentId: id})
		if err == nil && got.GetChildSessionId() == "" {
			return link.Judge(false, "This subagent has no session that can be opened. It has not started yet, or its session was deleted.", ""), nil
		}
		open(got.GetChildSessionId())
		return link.Outcome{}, err
	}})
	if a == nil {
		return nil, nil
	}
	id := a.GetId()
	var all []ui.Command
	if live && a.working() {
		all = append(all, ui.Can("Steer", "s", func() { steer(steered{id, a.name()}) }))
	}
	if live && (a.working() || a.waits != nil) {
		all = append(all, ui.Do("Stop", "x", stop, id))
	}
	all = append(all, ui.Do("Open session", "o", enter, id))
	return all, steerDialog(steerProps{steered: steering, session: session, close: func() { steer(steered{}) }})
}

// stopped says what stopping a subagent did.
func stopped(done *agentv1.InterruptResponse) link.Outcome {
	switch {
	case done.GetOutcome() == "interrupt_requested", done.GetFound():
		return link.Did("The subagent stops at its next step, and what it has goes to the agent.")
	case done.GetOutcome() == "dismissed":
		return link.Did("The subagent does not go on by itself any more.")
	case done.GetOutcome() == "stop_recorded":
		return link.Did("The subagent was about to go on. It stays stopped.")
	}
	return link.Judge(false, "This subagent ended already, so there was nothing to stop.", "")
}

// steered is the subagent an instruction is for. It stays the same while the cursor moves on.
type steered struct{ id, goal string }

type steerProps struct {
	steered
	session string
	close   func()
}

// steerDialog takes an instruction for one subagent. It stays open with what was typed when the server refuses it.
var steerDialog = component.New(func(c *state.Ctx, p steerProps) element.Node {
	chat := state.Use(c, thread.Current)
	steer := link.Do(c, link.Act[string]{Name: "Steer the subagent", Inline: true, Done: func(string, link.Outcome) { p.close() },
		Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).Steer(ctx, &agentv1.SteerRequest{SessionId: p.session, Profile: chat.Profile,
				SubagentId: p.id, Text: text, RequestId: request()})
			return link.Judge(done.GetQueued(), done.GetReason(), ""), err
		}})
	return ask(askProps[string]{title: "Steer the subagent", about: "It reads this at its next step: “" + p.goal + "”", yes: "Send", open: p.id != "", close: p.close,
		submit: steer.Submit, fields: func(text state.Binding[string]) element.Node {
			return component.TextArea(component.TextAreaProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Instruction", AutoFocus: true},
				Value: text, Required: true}}, Rows: 3, MaxRows: 8, SubmitOnEnter: true})
		}})
})

type askProps[T any] struct {
	title, about, yes string
	start             T
	open              bool
	close             func()
	submit            func(context.Context, T) error
	fields            func(state.Binding[T]) element.Node
	busy              bool         // What it sends is still on its way.
	extra             element.Node // What shows under the fields, such as how a call that outlives the form goes.
}

// ask shows a form in a dialog, which stays open until close is called.
func ask[T any](p askProps[T]) element.Node {
	return ui.Dialog(component.DialogProps{Title: p.title, Width: style.Clamp(40, style.Full-4, 76), Open: state.Bind(p.open, func(bool) { p.close() })},
		element.New(renderAsk[T], p))
}

// renderAsk keeps what the person typed until the dialog closes, whatever comes of sending it.
func renderAsk[T any](c *state.Ctx, p askProps[T]) element.Node {
	value := state.UseBinding(c, state.Default(p.start))
	var about element.Node
	if p.about != "" {
		about = ui.Quiet(p.about, ui.Prose, style.Style{MaxHeight: 3})
	}
	return component.Col(component.Props{Gap: 1}, about, component.Form(component.FormProps[T]{Field: component.Field[T]{Value: value}, Action: p.submit,
		Render: func(value state.Binding[T]) element.Node {
			return component.Col(component.Props{Gap: 1}, p.fields(value), p.extra, component.Row(component.Props{Gap: 1}, send(sendProps{p.yes, p.busy})))
		}}))
}

type sendProps struct {
	label string
	busy  bool
}

// send is the button that sends a form.
var send = component.New(func(c *state.Ctx, p sendProps) element.Node {
	form := state.Use(c, component.FormStatus)
	return component.Button(component.ButtonProps{Label: p.label, Submit: true, Material: style.Solid, Tone: style.Primary, State: style.Busy.If(form.Pending || p.busy)})
})

// details are the facts about a subagent.
var details = component.New(func(c *state.Ctx, a *agent) element.Node { return ui.Sheet(facts(link.Words(c), a)...) })

func facts(words *lang.Language, a *agent) []ui.Fact {
	at, word := a.mark()
	status := ui.Fact{Label: "Status", Value: word, State: at}
	for _, why := range []string{sentence(capital(a.waits.GetNote())), a.GetFailureWords(), a.lost.GetError()} {
		if why != "" && !slices.Contains(status.Notes, why) {
			status.Notes = append(status.Notes, why)
		}
	}
	all := []ui.Fact{status}
	if len(a.name()) > 40 || a.name() != a.GetGoal() { // The heading cuts it.
		all = append(all, ui.Fact{Label: "Goal", Value: a.GetGoal()})
	}
	add := func(label, value string, notes ...string) {
		if value != "" {
			all = append(all, ui.Fact{Label: label, Value: value, Notes: notes})
		}
	}
	if a.working() {
		add("Now", a.doing())
	}
	add("Report", a.report())
	add("Model", a.GetModel())
	add("Role", map[string]string{"leaf": "Works alone", "orchestrator": "May start subagents of its own"}[a.GetRole()])
	if a.tokens() > 0 {
		note := words.Number(a.GetInputTokens()) + " read, " + words.Number(a.GetOutputTokens()) + " written"
		if n := a.GetReasoningTokens(); n > 0 {
			note += ", " + words.Number(n) + " of them thinking"
		}
		add("Tokens", words.Number(a.tokens()), note)
	}
	if a.GetApiCalls() > 0 || a.GetToolCount() > 0 {
		var calls []string
		if n := a.GetApiCalls(); n > 0 {
			calls = append(calls, words.Number(n)+" to the model")
		}
		if n := a.GetToolCount(); n > 0 {
			calls = append(calls, counted(words, n, "%s to a tool", "%s to tools"))
		}
		add("Calls", strings.Join(calls, ", "))
	}
	if at, known := a.began(); known {
		add("Started", words.When(at))
	}
	if a.took() > 0 {
		add("Time", span(words, a.took()))
	}
	if a.GetCost() > 0 {
		add("Cost", money(a.GetCost()))
	}
	files := func(label string, names []string) {
		if len(names) > 0 {
			add(label, counted(words, len(names), "%s file", "%s files"), names...)
		}
	}
	files("Read", a.GetFilesRead())
	files("Changed", a.GetFilesWritten())
	if tail := a.GetOutputTail(); len(tail) > 0 {
		last := ui.Fact{Label: "Last results", Value: counted(words, len(tail), "%s result", "%s results")}
		for _, o := range tail {
			row := ui.Fact{Label: o.GetTool(), Value: cmp.Or(flat(o.GetPreview()), "No output")}
			if o.GetError() {
				row.State = ui.Failed
			}
			last.Rows = append(last.Rows, row)
		}
		all = append(all, last)
	}
	return all
}

type tailProps struct {
	agent   *agent
	session string
	whole   bool // It has the panel to itself, so it takes the keyboard and can be searched.
}

// tail is the transcript of a subagent. It follows the end while the subagent works, until the person scrolls up.
var tail = component.New(func(c *state.Ctx, p tailProps) element.Node {
	chat := state.Use(c, thread.Current)
	id := p.agent.GetId()
	got := link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.TailResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Tail(ctx, &agentv1.TailRequest{SessionId: p.session, Profile: chat.Profile, SubagentId: id})
	}, p.session, chat.Profile, id)
	text, _ := got.Value()
	var every time.Duration
	if p.agent.working() || text.GetRunning() {
		every = time.Second
	}
	state.UseInterval(c, every, got.Reload)
	was := state.UseRef(c, p.agent.status())
	state.UseEffect(c, func() state.Cleanup {
		if was.Current != p.agent.status() {
			was.Current = p.agent.status()
			got.Reload() // Its last lines.
		}
		return nil
	}, state.On(p.agent.status()))
	return ui.Show(got, func(t *agentv1.TailResponse) element.Node { return written(p, t) })
})

// written shows what a subagent wrote, or says why there is nothing.
func written(p tailProps, t *agentv1.TailResponse) element.Node {
	if !t.GetAvailable() {
		why := "Its transcript is not kept any more. Its session may still have it."
		switch {
		case p.agent.working():
			why = "It has written nothing yet."
		case t.GetChildSessionId() == "":
			why = "It left no transcript."
		}
		return silent(silentProps{why, whole(p.whole)})
	}
	var cut element.Node
	if t.GetTruncated() {
		cut = ui.Status(ui.Attention, "This is the end of the transcript. Its session has all of it.")
	}
	return component.Col(component.Props{Style: ui.Fill}, cut, tape(tapeProps{"Transcript of " + p.agent.name(), t.GetText(), whole(p.whole)}))
}

type tapeProps struct {
	label, text string
	whole
}

// tape shows the lines of a transcript.
var tape = component.New(func(c *state.Ctx, p tapeProps) element.Node {
	log := state.UseRef[*element.Host](c, nil)
	stream := component.StreamProps{Content: lines(p.text), Search: component.Filter{Show: bool(p.whole), Placeholder: "Find in the transcript"}}
	stream.Label, stream.Ref, stream.Style, stream.TextWrap = p.label, log, ui.Fill, style.WrapWord
	return component.Col(component.Props{Style: ui.Fill}, component.Stream(stream), p.claim(log))
})

type silentProps struct {
	why string
	whole
}

// silent says why there is no transcript.
var silent = component.New(func(c *state.Ctx, p silentProps) element.Node {
	host := state.UseRef[*element.Host](c, nil)
	return component.Col(component.Props{Style: ui.Fill}, component.Col(component.Props{Ref: host, Label: "Transcript", Role: "region", Focusable: bool(p.whole)}, ui.Quiet(p.why, ui.Prose)),
		p.claim(host))
})

// whole says that a transcript has the panel to itself.
type whole bool

func (w whole) claim(host *state.RefObject[*element.Host]) element.Node {
	if w {
		return claim(host)
	}
	return nil
}

// claim gives what is before it the keyboard as the person comes. It draws nothing.
var claim = component.New(func(c *state.Ctx, host *state.RefObject[*element.Host]) element.Node {
	ui.UseArrival(c, func() ui.Target { return host.Current })
	return nil
})

// lines splits a transcript into its lines, without the heading that says in the file what the panel shows already.
func lines(text string) []string {
	if _, body, found := strings.Cut(text, strings.Repeat("=", 40)+"\n"); found {
		text = body
	}
	return strings.Split(strings.TrimRight(text, "\n"), "\n")
}

// useReturn hands the keyboard back when the person leaves what was opened from a tree or a list, wherever in it the keyboard was.
func useReturn(c *state.Ctx) *state.RefObject[*element.Host] {
	here, whole := state.Use(c, ui.Here), state.UseRef[*element.Host](c, nil)
	state.UseLayoutEffect(c, func() state.Cleanup {
		host := whole.Current
		return func() {
			if host.State()&style.FocusWithin != 0 {
				here.Come()
			}
		}
	}, state.OnMount)
	return whole
}

type readerProps struct {
	agent   *agent
	session string
	live    bool
}

// reader shows one subagent in the whole panel: its transcript from the start, and everything known about it.
var reader = component.New(func(c *state.Ctx, p readerProps) element.Node {
	part, show := state.UseState(c, "transcript")
	commands, dialog := useCommands(c, p.agent, p.session, p.live)
	ui.UseCommands(c, commands...)
	return component.Col(ui.Filling(component.Props{Gap: 1, Ref: useReturn(c)}),
		component.Col(component.Props{FlexShrink: style.Off}, heading(p.agent), ui.Buttons(false, commands...)),
		ui.Parts(p.agent.name(), state.Bind(part, show),
			ui.Part{ID: "transcript", Label: "Transcript", Content: tail(tailProps{p.agent, p.session, true})},
			ui.Part{ID: "facts", Label: "About it", Content: component.ScrollView(component.ScrollViewProps{Label: "About it", Style: ui.Fill}, details(p.agent))}), dialog)
})
