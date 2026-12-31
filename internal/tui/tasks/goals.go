package tasks

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// goals are what conversations go on for by themselves, turn after turn, until a judge says it is reached and every gate passes.
var goals = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here := state.Use(c, ui.Here)
	at, turn := state.UseState(c, "goals")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if turn("goals"); settingsform.Asked(v) {
			turn(settingsform.ID)
		}
	})
	return ui.Parts("Goals", state.Bind(at, turn), ui.Part{ID: "goals", Label: "Goals", Content: within(here, "goal", goalList())}, settingsform.Part("goals", v))
})

// goalSheet is a form over the page.
type goalSheet struct {
	kind string
	goal *agentv1.Goal
}

// piece is a sub-goal or a gate of a goal, with where the person saw it. The server takes its place in the list, which can change.
type piece struct {
	session, text string
	at            int
	gate          bool
}

// place returns the 1-based place of the piece among all, and 0 when it is gone. The one the person saw counts when two say the same.
func (p piece) place(all []string) int32 {
	if p.at < len(all) && all[p.at] == p.text {
		return int32(p.at + 1)
	}
	return int32(slices.Index(all, p.text) + 1)
}

func gatesOf(g *agentv1.Goal) []string {
	all := make([]string, len(g.GetGates()))
	for i, gate := range g.GetGates() {
		all[i] = gate.GetCommand()
	}
	return all
}

// began is how setting the agent to work on a goal went. The server says after a blank line why it could not begin.
func began(said string) link.Outcome {
	if first, why, held := strings.Cut(said, "\n\n"); held {
		return link.Outcome{Tone: link.Warned, Said: safe(first), Detail: safe(why)}
	}
	return link.Did(safe(said))
}

var goalList = component.View(func(c *state.Ctx) element.Node {
	here := state.Use(c, ui.Here)
	nav, l, words := state.Use(c, shell.Current), state.Use(c, link.Current), link.Words(c)
	every, widen := state.UseState(c, false)
	lid, open, shut := useLid[goalSheet](c)
	var over goalSheet
	if lid != nil {
		over = lid.of
	}
	read := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*agentv1.Goal, error) {
		got, err := agentv1connect.NewAgentServiceClient(conn).Goals(ctx, &agentv1.GoalsRequest{All: every})
		return got.GetGoals(), err
	}, every).On(c, link.TopicSessions)
	state.UseInterval(c, readEvery, read.Reload)
	// A turn that starts or ends moves a goal on.
	var stands strings.Builder
	for _, s := range state.Use(c, l.Ongoing()) {
		fmt.Fprint(&stands, s.GetSessionId(), s.GetBusy(), " ")
	}
	useAgain(c, stands.String(), read.Reload)
	done := func(string, link.Outcome) { read.Reload() }

	pause := link.Do(c, link.Act[string]{Name: "Pause the goal", Done: done, Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		said, err := agentv1connect.NewAgentServiceClient(conn).PauseGoal(ctx, &agentv1.PauseGoalRequest{SessionId: id})
		return link.Did(safe(said.GetSaid())), err
	}})
	resume := link.Do(c, link.Act[string]{Name: "Go on with the goal", Done: done, Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		said, err := agentv1connect.NewAgentServiceClient(conn).ResumeGoal(ctx, &agentv1.ResumeGoalRequest{SessionId: id, RequestId: request()})
		return began(said.GetSaid()), err
	}})
	wake := link.Do(c, link.Act[string]{Name: "Go on now", Done: done, Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		said, err := agentv1connect.NewAgentServiceClient(conn).UnwaitGoal(ctx, &agentv1.UnwaitGoalRequest{SessionId: id, RequestId: request()})
		return began(said.GetSaid()), err
	}})
	clear := link.Do(c, link.Act[string]{Name: "Clear the goal", Done: done,
		Ask: func(string) *link.Question {
			return &link.Question{Title: "Clear this goal?", Yes: "Clear", Danger: true, Text: "It ends with its sub-goals and its gates. A reply that runs goes on to its end, and the agent does not go on by itself after it."}
		},
		Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			said, err := agentv1connect.NewAgentServiceClient(conn).ClearGoal(ctx, &agentv1.ClearGoalRequest{SessionId: id})
			return link.Did(safe(said.GetSaid())), err
		}})
	remove := link.Do(c, link.Act[piece]{Name: "Remove it from the goal", Done: func(piece, link.Outcome) { read.Reload() }, Call: func(ctx context.Context, conn link.Conn, p piece) (link.Outcome, error) {
		service := agentv1connect.NewAgentServiceClient(conn)
		now, err := service.Controls(ctx, &agentv1.ControlsRequest{SessionId: p.session})
		if err != nil {
			return link.Outcome{}, err
		}
		all := now.GetControl().GetGoal().GetSubgoals()
		if p.gate {
			all = gatesOf(now.GetControl().GetGoal())
		}
		n := p.place(all)
		if n == 0 {
			return link.Outcome{Tone: link.Warned, Said: "It was removed already."}, nil
		}
		if p.gate {
			said, err := service.RemoveGate(ctx, &agentv1.RemoveGateRequest{SessionId: p.session, Index: n, RequestId: request()})
			return link.Did(safe(said.GetSaid())), err
		}
		said, err := service.RemoveSubgoal(ctx, &agentv1.RemoveSubgoalRequest{SessionId: p.session, Index: n, RequestId: request()})
		return link.Did(safe(said.GetSaid())), err
	}})

	add := ui.Can("New goal", "n", func() { open(goalSheet{kind: "set"}) })
	wide := ui.Can("Show ended ones", "h", func() { widen(!every) })
	if every {
		wide.Label = "Hide ended ones"
	}
	var form element.Node
	p := goalProps{over.goal, shut, read.Reload}
	switch over.kind {
	case "set":
		form = setGoal(p)
	case "sub":
		form = addSub(p)
	case "gate":
		form = addGate(p)
	case "remove":
		var rows []offer
		id := over.goal.GetSessionId()
		for i, text := range over.goal.GetSubgoals() {
			rows = append(rows, offer{"Sub-goal: " + flat(text), "", func() { remove.Run(piece{id, text, i, false}) }})
		}
		for i, text := range gatesOf(over.goal) {
			rows = append(rows, offer{"Gate: " + flat(text), "", func() { remove.Run(piece{id, text, i, true}) }})
		}
		form = menu("Remove from the goal", shut, rows)
	}
	if form != nil {
		form = element.Fragment(form).Key(lid.key)
	}
	return element.Fragment(ui.Show(read, func(all []*agentv1.Goal) element.Node {
		page := []ui.Command{add, wide}
		list := ui.Browse(ui.Browser[*agentv1.Goal]{Label: "Goals", Items: all, Key: (*agentv1.Goal).GetSessionId,
			Text: func(g *agentv1.Goal) string { return strings.Join(slices.Concat(g.GetSubgoals(), gatesOf(g)), " ") },
			Row: func(g *agentv1.Goal) ui.Row {
				at, word := goalStands(words, g)
				return ui.Row{State: at, Name: flat(g.GetText()), About: cmp.Or(flat(g.GetSessionTitle()), "A conversation without a title"), Status: word}
			},
			Page: page,
			Commands: func(g *agentv1.Goal) []ui.Command {
				id := g.GetSessionId()
				commands := []ui.Command{ui.Can("Open its conversation", "", func() { nav.Chat("", id) })}
				open := func(kind string) func() { return func() { open(goalSheet{kind, g}) } }
				switch g.GetStatus() {
				case "active":
					if g.GetWaiting() != "" {
						commands = append(commands, ui.Do("Go on now", "g", wake, id))
					}
					commands = append(commands, ui.Do("Pause", "p", pause, id))
				case "paused":
					commands = append(commands, ui.Do("Go on", "p", resume, id))
				default:
					return append(commands, ui.Can("Set another goal", "e", open("set")))
				}
				commands = append(commands, ui.Can("Add a gate", "t", open("gate")), ui.Can("Add a sub-goal", "s", open("sub")))
				if len(g.GetGates())+len(g.GetSubgoals()) > 0 {
					commands = append(commands, ui.Can("Remove one", "r", open("remove")))
				}
				return append(commands, ui.Can("Change it", "e", open("set")), ui.Do("Clear it", "delete", clear, id))
			},
			Detail: func(g *agentv1.Goal) element.Node { return goalView(words, g) },
			Empty:  ui.Empty("No goals", "With a goal, the agent of a conversation goes on by itself, turn after turn, until a judge says that it is reached and every gate passes.", add)})
		if len(all) == 0 {
			page = page[1:]
		}
		return footed(here, list, page...)
	}), form)
})

// goalStands says how a goal is doing.
func goalStands(words *lang.Language, g *agentv1.Goal) (ui.State, string) {
	switch g.GetStatus() {
	case "active":
		if g.GetWaiting() != "" {
			return ui.Off, "waits"
		}
		return ui.Working, fmt.Sprintf("turn %d of %d", g.GetTurnsUsed(), g.GetMaxTurns())
	case "paused":
		return ui.Attention, "paused"
	case "done":
		return ui.Good, "reached"
	}
	return ui.Off, flat(g.GetStatus())
}

// gateStands says how the command of a gate last went.
func gateStands(g *agentv1.GoalGate) (ui.State, string) {
	tries := ""
	if g.GetMaxRetries() > 0 {
		tries = fmt.Sprintf(", attempt %d of %d", g.GetAttempts(), g.GetMaxRetries())
	}
	switch {
	case g.ExitCode == nil:
		return ui.Off, "It has not run yet."
	case g.GetExitCode() == 0:
		return ui.Good, "It passed."
	case g.GetExitCode() < 0 && len(g.GetFrozen()) > 0:
		return ui.Failed, "Something it keeps as it is changed, or it could not run to its end" + tries + "."
	case g.GetExitCode() < 0:
		return ui.Failed, "It could not run to its end" + tries + "."
	}
	return ui.Failed, fmt.Sprintf("It failed with exit code %d%s.", g.GetExitCode(), tries)
}

func goalView(words *lang.Language, g *agentv1.Goal) element.Node {
	var parts []element.Node
	add := func(node element.Node) { parts = append(parts, node) }
	add(component.Text(safe(g.GetText()), ui.Prose))
	switch {
	case g.GetWaiting() != "":
		add(ui.Status(ui.Off, "It waits for "+flat(g.GetWaiting())+"."))
	case g.GetStatus() == "paused" && g.GetPausedReason() != "":
		add(ui.Status(ui.Attention, "It is paused: "+sentence(words, flat(g.GetPausedReason()))))
	}
	if g.GetLastReason() != "" {
		add(section("What the judge said last", component.Text(safe(g.GetLastReason()), ui.Prose)))
	}
	var gates, subs, terms []element.Node
	for _, gate := range g.GetGates() {
		at, how := gateStands(gate)
		var frozen element.Node
		if len(gate.GetFrozen()) > 0 {
			frozen = ui.Quiet("Must stay as they are: "+flat(strings.Join(gate.GetFrozen(), ", ")), ui.Prose)
		}
		gates = append(gates, component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(at), component.Col(component.Props{Style: ui.Fill}, component.Text(safe(gate.GetCommand())), ui.Quiet(how, ui.Prose), frozen)))
	}
	if len(gates) == 0 {
		gates = append(gates, ui.Quiet("None. A gate is a command that has to pass before the goal is reached.", ui.Prose))
	}
	for _, text := range g.GetSubgoals() {
		subs = append(subs, component.Text("- "+safe(text), ui.Prose))
	}
	for _, term := range g.GetContract() {
		terms = append(terms, component.Text(flat(term.GetTitle())+": "+safe(term.GetText()), ui.Prose))
	}
	add(section("Gates", gates...))
	add(section("Sub-goals", subs...))
	add(section("It is reached when", terms...))
	add(ui.Sheet(ui.Fact{Label: "Turns", Value: fmt.Sprintf("%d of %d used", g.GetTurnsUsed(), g.GetMaxTurns())}, ui.Fact{Label: "Set", Value: ago(words, g.GetCreated())}, ui.Fact{Label: "Last change", Value: ago(words, g.GetUpdated())}))
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

type goalProps struct {
	goal  *agentv1.Goal
	shut  func()
	again func()
}

// goalForm is a goal for a conversation.
type goalForm struct {
	session, text string
	draft, keep   bool
}

// setGoal gives a conversation a goal, or another one in the place of the one it has.
var setGoal = component.New(func(c *state.Ctx, p goalProps) element.Node {
	l := state.Use(c, link.Current)
	set := link.Do(c, link.Act[goalForm]{Name: "Set the goal", Done: func(_ goalForm, out link.Outcome) { p.again(); p.shut(); say(l, "Set the goal", true, out) },
		Call: func(ctx context.Context, conn link.Conn, f goalForm) (link.Outcome, error) {
			if f.session == "" {
				return link.Outcome{Tone: link.Broke, Said: "Choose the conversation that works on it."}, nil
			}
			done, err := agentv1connect.NewAgentServiceClient(conn).SetGoal(ctx, &agentv1.SetGoalRequest{SessionId: f.session, Text: strings.TrimSpace(f.text), Draft: f.draft, Keep: f.keep, RequestId: request()})
			return link.Did(safe(done.GetSaid())), err
		}})
	title := "New goal"
	if p.goal != nil {
		title = "Change the goal"
	}
	return dialog(dialogProps[goalForm]{title: title, about: "The agent goes on by itself until the goal is reached. It starts at once.", yes: "Set the goal", start: goalForm{session: p.goal.GetSessionId(), text: p.goal.GetText(), keep: p.goal != nil}, shut: p.shut, submit: set.Submit,
		fields: func(f state.Binding[goalForm]) element.Node {
			var which, keep element.Node
			if p.goal == nil {
				which = conversation(conversationProps{label: "Conversation", first: true, value: f.Field(func(f *goalForm) *string { return &f.session })})
			} else {
				keep = flag("Keep its sub-goals and gates", "", f.Field(func(f *goalForm) *bool { return &f.keep }))
			}
			return component.Col(component.Props{Gap: 1}, which,
				entry{label: "What has to be reached", hint: "A line such as verify: go test ./... says how it is checked.", first: p.goal != nil, needed: true}.prose(f.Field(func(f *goalForm) *string { return &f.text }), 3),
				flag("Have the judge write down when it counts as reached", "", f.Field(func(f *goalForm) *bool { return &f.draft })), keep)
		}})
})

// addSub adds something that has to be true as well.
var addSub = component.New(func(c *state.Ctx, p goalProps) element.Node {
	add := link.Do(c, link.Act[string]{Name: "Add the sub-goal", Done: func(string, link.Outcome) { p.again(); p.shut() }, Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
		_, err := agentv1connect.NewAgentServiceClient(conn).AddSubgoal(ctx, &agentv1.AddSubgoalRequest{SessionId: p.goal.GetSessionId(), Text: strings.TrimSpace(text), RequestId: request()})
		return link.Outcome{}, err
	}})
	return dialog(dialogProps[string]{title: "Add a sub-goal", about: "The goal is reached only once this is true as well.", yes: "Add it", shut: p.shut, submit: add.Submit, fields: func(text state.Binding[string]) element.Node {
		return entry{label: "Sub-goal", example: "The README explains the new option", first: true, needed: true}.draw(text)
	}})
})

// gateForm is a command that has to pass.
type gateForm struct{ command, frozen string }

var addGate = component.New(func(c *state.Ctx, p goalProps) element.Node {
	add := link.Do(c, link.Act[gateForm]{Name: "Add the gate", Done: func(gateForm, link.Outcome) { p.again(); p.shut() }, Call: func(ctx context.Context, conn link.Conn, f gateForm) (link.Outcome, error) {
		_, err := agentv1connect.NewAgentServiceClient(conn).AddGate(ctx, &agentv1.AddGateRequest{SessionId: p.goal.GetSessionId(), Command: strings.TrimSpace(f.command), Freeze: linesOf(f.frozen), RequestId: request()})
		return link.Outcome{}, err
	}})
	return dialog(dialogProps[gateForm]{title: "Add a gate", about: "The command runs in the folder of the conversation after each turn. The goal is reached only once it passes.", yes: "Add it", shut: p.shut, submit: add.Submit, fields: func(f state.Binding[gateForm]) element.Node {
		return component.Col(component.Props{Gap: 1}, entry{label: "Command", example: "go test ./...", first: true, needed: true}.draw(f.Field(func(f *gateForm) *string { return &f.command })),
			entry{label: "Files that must stay as they are", hint: "One on each line. The gate fails when one changes, so the agent cannot rewrite its own test."}.prose(f.Field(func(f *gateForm) *string { return &f.frozen }), 2))
	}})
})
