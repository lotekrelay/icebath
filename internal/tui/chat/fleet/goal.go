package fleet

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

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

// useControl returns the goal and the automations of the conversation. The conversation's stream tells of a change at once, but only
// while the server runs the session, so they are also read: as the panel opens, after each change the stream told, and every few seconds.
// What arrived last shows.
func useControl(c *state.Ctx) (link.Data[*agentv1.SessionControl], *agentv1.SessionControl) {
	chat := state.Use(c, thread.Current)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.SessionControl, error) {
		if chat.ID == "" {
			return nil, nil
		}
		got, err := agentv1connect.NewAgentServiceClient(conn).Controls(ctx, &agentv1.ControlsRequest{SessionId: chat.ID, Profile: chat.Profile})
		return got.GetControl(), err
	}, chat.ID, chat.Profile)
	state.UseInterval(c, 5*time.Second, read.Reload)
	var live *agentv1.SessionControl
	if talk, has := chat.Now(); has {
		live = talk.Control()
	}
	stored, _ := read.Value()
	last := state.UseRef(c, struct{ live, stored, now *agentv1.SessionControl }{})
	if live != last.Current.live {
		if last.Current.live = live; live != nil {
			last.Current.now = live
		}
	}
	if stored != last.Current.stored {
		last.Current.stored, last.Current.now = stored, stored
	}
	state.UseEffect(c, func() state.Cleanup {
		if live != nil {
			read.Reload() // What was on its way when the change came may be older than it.
		}
		return nil
	}, state.On(live))
	return read, last.Current.now
}

// The groups of the goal panel, which are the headings of its list.
const (
	theGoal   = "Goal"
	theTerms  = "It is reached when"
	criteria  = "It also needs"
	theChecks = "Commands that must pass"
	repeats   = "Repeats in this conversation"
)

// line is a row of the goal panel: the goal, one of its terms, criteria or checks, or an automation.
type line struct {
	key, group string
	at         int // Where it stands in its group.
	goal       *agentv1.Goal
	wait       *agentv1.WaitBarrier
	term       *agentv1.GoalTerm
	criterion  string
	check      *agentv1.GoalGate
	repeat     *agentv1.Automation
}

func linesOf(now *agentv1.SessionControl) []line {
	var all []line
	goal := now.GetGoal()
	if goal != nil {
		all = append(all, line{key: "goal", group: theGoal, goal: goal, wait: now.GetWait()})
	}
	for i, term := range goal.GetContract() {
		all = append(all, line{key: "term " + term.GetTitle(), group: theTerms, at: i, term: term})
	}
	for i, text := range goal.GetSubgoals() {
		all = append(all, line{key: fmt.Sprintf("criterion %d", i), group: criteria, at: i, criterion: text})
	}
	for i, check := range goal.GetGates() {
		all = append(all, line{key: fmt.Sprintf("check %d", i), group: theChecks, at: i, check: check})
	}
	for i, repeat := range now.GetAutomations() {
		all = append(all, line{key: "repeat " + repeat.GetKind(), group: repeats, at: i, repeat: repeat})
	}
	return all
}

// form names what the person is filling in.
type form string

const (
	noForm        form = ""
	goalForm      form = "goal"
	termForm      form = "term"
	criterionForm form = "criterion"
	checkForm     form = "check"
)

var goalView = component.View(func(c *state.Ctx) element.Node {
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
		return goalPanel(room{tall: size.H >= 26, broad: size.W >= 76})
	})
})

// room is what the goal panel has to spare.
type room struct {
	tall  bool // The list has rows enough beside three rows of buttons.
	broad bool // A row holds five buttons.
}

// goalPanel is the panel in the room it has.
var goalPanel = component.New(func(c *state.Ctx, has room) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	read, now := useControl(c)
	filling, fill := state.UseState(c, noForm)
	first := state.UseRef(c, false) // The first goal was set in the form, so its list takes the keyboard.
	selected, choose := state.UseState(c, "")
	all := linesOf(now)
	at := max(slices.IndexFunc(all, func(l line) bool { return l.key == selected }), 0)
	goal := now.GetGoal()
	var on line
	if len(all) > 0 {
		on = all[at]
	}
	usePin(c, selected, on.key, true, choose)
	own := useLine(c, on, now, read.Reload)

	set := ui.Can("Set a goal", "n", func() { fill(goalForm) })
	var add []ui.Command
	page := []ui.Command{set}
	if goal != nil {
		add = []ui.Command{ui.Can("Add criterion", "a", func() { fill(criterionForm) }), ui.Can("Add check", "c", func() { fill(checkForm) }),
			ui.Can("Add term", "t", func() { fill(termForm) })}
		page = []ui.Command{ui.Can("New goal", "n", func() { fill(goalForm) })}
	}
	if !slices.ContainsFunc(now.GetAutomations(), func(a *agentv1.Automation) bool { return a.GetKind() == "loop" }) {
		page = append(page, ui.Can("Repeat a prompt", "l", func() { chat.Insert("/loop ") }))
	}
	ui.UseCommands(c, slices.Concat(own, add, page)...)
	rows := slices.DeleteFunc([][]ui.Command{own, add, page}, func(row []ui.Command) bool { return len(row) == 0 })
	if !has.tall && has.broad && goal != nil {
		rows = [][]ui.Command{append(slices.Clone(own), add[:2]...), append(add[2:], page...)} // A row less, for the list.
	}
	forms := element.Fragment(setGoal(setProps{open: filling == goalForm, goal: goal, close: func() { fill(noForm) }, set: func() { first.Current = len(all) == 0 }}), addTerm(addProps{filling == termForm, func() { fill(noForm) }}),
		addCriterion(addProps{filling == criterionForm, func() { fill(noForm) }}), addCheck(addProps{filling == checkForm, func() { fill(noForm) }}))
	return component.Col(component.Props{Style: ui.Fill}, ui.Show(read, func(*agentv1.SessionControl) element.Node {
		if len(all) == 0 {
			return component.Col(component.Props{Gap: 1, AlignItems: style.Start},
				ui.Empty("No goal", "With a goal, the agent goes on by itself reply after reply until a check says that the goal is reached, or its turns are used up.", set),
				component.Col(component.Props{Padding: style.XY(1, 0), Gap: 1, AlignItems: style.Start},
					ui.Quiet("A prompt can also repeat here, on a schedule or whenever the conversation is idle.", ui.Prose), ui.Buttons(false, page[1:]...)))
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), goalLines(goalLinesProps{all, state.Bind(on.key, choose), words, filling != noForm, first}),
			component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, element.Each(rows, func(row []ui.Command) string { return row[0].Label },
				func(_ int, row []ui.Command) element.Node { return ui.Buttons(false, row...) })))
	}), forms)
})

type goalLinesProps struct {
	all      []line
	selected state.Binding[string]
	words    *lang.Language
	filling  bool                   // A form is open over the list.
	first    *state.RefObject[bool] // The list is there since the first goal was set in the form.
}

// goalLines is the list of everything that drives the conversation by itself.
var goalLines = component.New(func(c *state.Ctx, p goalLinesProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	// The form for the first goal was opened from the empty state. That is gone when the form closes, which can be before the list is there
	// or after, so the keyboard goes to the list instead.
	state.UseLayoutEffect(c, func() state.Cleanup {
		if p.first.Current && !p.filling {
			p.first.Current = false
			list.Current.Focus()
		}
		return nil
	}, state.On(p.filling))
	props := component.ListProps[line]{Group: func(l line) string { return l.group },
		Render: func(e component.Entry[line]) element.Node { return e.Item.draw(p.words) }}
	props.Ref, props.Label, props.Items, props.Selected, props.Style = list, "Goal and repeats", p.all, p.selected, ui.Fill
	props.ItemKey = func(l line) string { return l.key }
	return component.List(props)
})

// draw shows a row: what it is, and under it how it stands.
func (l line) draw(words *lang.Language) element.Node {
	row := func(at ui.State, text string, under ...string) element.Node {
		notes := []element.Node{component.Text(text, ui.Prose)}
		for _, note := range under {
			if note != "" {
				notes = append(notes, ui.Quiet(note, ui.Prose))
			}
		}
		return component.Row(ui.Filling(component.Props{Gap: 1}), ui.Mark(at), component.Col(component.Props{Style: ui.Fill}, notes...))
	}
	switch {
	case l.goal != nil:
		return drawGoal(words, l.goal, l.wait)
	case l.term != nil:
		return row(ui.Plain, l.term.GetTitle()+": "+l.term.GetText())
	case l.check != nil:
		at, how := checked(l.check)
		frozen := ""
		if paths := l.check.GetFrozen(); len(paths) > 0 {
			frozen = "Fails when one of these changes: " + words.List(paths...)
		}
		return row(at, l.check.GetCommand(), how, frozen)
	case l.repeat != nil:
		at, notes := standing(words, l.repeat)
		return row(at, words.Capital(l.repeat.GetKind())+": "+l.repeat.GetPrompt(), notes...)
	}
	return row(ui.Plain, fmt.Sprintf("%d. %s", l.at+1, l.criterion))
}

func drawGoal(words *lang.Language, g *agentv1.Goal, wait *agentv1.WaitBarrier) element.Node {
	at, status := ui.Working, "Active"
	switch {
	case g.GetStatus() == "paused":
		at, status = ui.Attention, "Paused"
		if g.GetPausedReason() != "" {
			status += " because " + strings.TrimSuffix(g.GetPausedReason(), ".")
		}
	case wait != nil || g.GetWaiting() != "":
		at, status = ui.Off, "Waits "+waitsFor(words, g, wait)
	case g.GetStatus() != "active":
		at, status = ui.Plain, words.Capital(g.GetStatus())
	}
	var verdict element.Node
	if g.GetLastVerdict() != "" || g.GetLastReason() != "" {
		said := cmp.Or(map[string]string{"done": "reached", "blocked": "blocked", "continue": "not reached yet", "wait": "has to wait"}[g.GetLastVerdict()], g.GetLastVerdict())
		verdict = ui.Quiet(strings.TrimSpace("Last verdict: "+said+". "+sentence(g.GetLastReason())), ui.Prose)
	}
	return component.Row(ui.Filling(component.Props{Gap: 1}), ui.Mark(at), component.Col(component.Props{Style: ui.Fill},
		component.Text(g.GetText(), ui.Prose, style.Style{Attrs: style.Bold}), component.Text(status+".", ui.Prose),
		component.Row(component.Props{Gap: 1}, component.Progress(component.ProgressProps{Props: component.Props{Style: style.Style{Width: 16, FlexShrink: style.Off}}, Value: float64(g.GetTurnsUsed()), Max: float64(max(g.GetMaxTurns(), 1))}),
			ui.Quiet(fmt.Sprintf("%d of %d turns used", g.GetTurnsUsed(), g.GetMaxTurns()), ui.Line)), verdict))
}

// sentence ends text with a period when it has none.
func sentence(text string) string {
	if text = strings.TrimSpace(text); text == "" || strings.ContainsAny(text[len(text)-1:], ".!?") {
		return text
	}
	return text + "."
}

// waitsFor says what a goal waits for.
func waitsFor(words *lang.Language, g *agentv1.Goal, wait *agentv1.WaitBarrier) string {
	target := "for " + g.GetWaiting()
	switch wait.GetType() {
	case "until":
		target = "until " + words.Clock(wait.GetUntil().AsTime().Local())
	case "process":
		target = "for the process " + wait.GetTarget() + " to end"
	default:
		return target
	}
	if wait.GetReason() != "" {
		target += ": " + strings.TrimSuffix(wait.GetReason(), ".")
	}
	return target
}

// checked says how a check last went.
func checked(g *agentv1.GoalGate) (ui.State, string) {
	how := fmt.Sprintf("It failed with exit code %d", g.GetExitCode())
	switch {
	case g.ExitCode == nil:
		return ui.Off, "It has not run yet."
	case g.GetExitCode() == 0:
		return ui.Good, "It passed when it last ran."
	case g.GetExitCode() < 0 && len(g.GetFrozen()) > 0:
		how = "Something it keeps as it is changed, or it could not run to its end"
	case g.GetExitCode() < 0:
		how = "It could not run to its end"
	}
	if g.GetAttempts() > g.GetMaxRetries() {
		return ui.Failed, how + ", and it has no attempts left."
	}
	return ui.Failed, fmt.Sprintf("%s, attempt %d of %d.", how, g.GetAttempts(), g.GetMaxRetries())
}

// standing says how an automation stands, one thing per line.
func standing(words *lang.Language, a *agentv1.Automation) (ui.State, []string) {
	at := map[string]ui.State{"active": ui.Good, "paused": ui.Attention}[a.GetStatus()]
	status := words.Capital(a.GetStatus())
	switch {
	case a.GetRunning():
		at, status = ui.Working, "Runs now"
	case a.GetStatus() == "done":
		at, status = ui.Off, "Stopped"
	}
	if reason := strings.TrimSuffix(a.GetReason(), "."); strings.HasPrefix(strings.ToLower(reason), strings.ToLower(status)) {
		status = words.Capital(reason)
	} else if reason != "" {
		status += ", " + reason
	}
	runs := counted(words, a.GetRuns(), "%s run", "%s runs")
	if n := a.GetTimes(); n > 0 {
		runs += " of " + words.Number(n)
		if a.GetBudget() {
			runs += ", then it pauses"
		}
	}
	next := ""
	switch {
	case a.GetDeferredByGoal():
		next = "It rests while the agent works on the goal."
	case a.GetNext() != nil:
		if left := time.Until(a.GetNext().AsTime()); left > 0 {
			next = "Next run in " + span(words, left) + "."
		} else {
			next = "The next run is due."
		}
	case a.GetStatus() == "active" && !a.GetRunning():
		next = "The next run comes once the conversation is idle."
	}
	last := ""
	if a.GetLast() != nil {
		last = "Last run " + words.Ago(time.Since(a.GetLast().AsTime())) + "."
	}
	until := ""
	if a.GetUntil() != "" {
		until = "Until " + a.GetUntil()
	}
	quiet := ""
	if a.GetQuiet() {
		quiet = "A linked chat gets its final reply alone."
	}
	return at, []string{status + ". " + words.Capital(a.GetCadence()) + ", " + runs + ".", strings.TrimSpace(next + " " + last), until, quiet}
}

// part names a criterion or a check by what it says and where the person saw it.
type part struct {
	text string
	at   int
}

// place returns the 1-based position of p among all, and 0 when it is gone. The one the person saw counts when two say the same.
func (p part) place(all []string) int32 {
	if p.at < len(all) && all[p.at] == p.text {
		return int32(p.at + 1)
	}
	return int32(slices.Index(all, p.text) + 1)
}

var gone = link.Outcome{Tone: link.Warned, Said: "It was removed already."}

// went returns how setting the agent to work on the goal again went. The panel shows that by itself, so only what the server adds is said,
// which is why the agent could not begin.
func went(said string) link.Outcome {
	if _, why, held := strings.Cut(said, "\n\n"); held {
		return link.Outcome{Tone: link.Warned, Said: why}
	}
	return link.Outcome{}
}

// change is an action on an automation, with the state of the controls the person saw.
type change struct{ kind, action, revision string }

// useLine returns what can be done with the row under the cursor.
//
// An automation changes through Control with the revision the person saw, so an action never lands on one that changed since. The goal
// and its parts change through their own calls: each turn of a working goal makes a new revision, which would refuse nearly every one of
// them, and what matters is that the goal and the part are still the ones the person meant, which is read just before.
func useLine(c *state.Ctx, on line, now *agentv1.SessionControl, reload func()) []ui.Command {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	id, profile := chat.ID, chat.Profile
	current := func(ctx context.Context, conn link.Conn) (*agentv1.Goal, error) {
		got, err := agentv1connect.NewAgentServiceClient(conn).Controls(ctx, &agentv1.ControlsRequest{SessionId: id, Profile: profile})
		return got.GetControl().GetGoal(), err
	}
	pause := link.Do(c, link.Act[string]{Name: "Pause the goal", Done: func(string, link.Outcome) { reload() }, Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
		_, err := agentv1connect.NewAgentServiceClient(conn).PauseGoal(ctx, &agentv1.PauseGoalRequest{SessionId: id, Profile: profile})
		return link.Outcome{}, err
	}})
	resume := link.Do(c, link.Act[string]{Name: "Resume the goal", Done: func(string, link.Outcome) { reload() }, Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
		done, err := agentv1connect.NewAgentServiceClient(conn).ResumeGoal(ctx, &agentv1.ResumeGoalRequest{SessionId: id, Profile: profile, RequestId: request()})
		return went(done.GetSaid()), err
	}})
	unwait := link.Do(c, link.Act[string]{Name: "Go on now", Done: func(string, link.Outcome) { reload() }, Call: func(ctx context.Context, conn link.Conn, _ string) (link.Outcome, error) {
		done, err := agentv1connect.NewAgentServiceClient(conn).UnwaitGoal(ctx, &agentv1.UnwaitGoalRequest{SessionId: id, Profile: profile, RequestId: request()})
		return went(done.GetSaid()), err
	}})
	end := link.Do(c, link.Act[string]{Name: "Clear the goal", Done: func(string, link.Outcome) { reload() },
		Ask: func(text string) *link.Question {
			return &link.Question{Title: "Clear this goal?", Yes: "Clear", Danger: true,
				Text: "“" + text + "” ends here, with its terms, criteria and checks. A reply that runs goes on to its end, and the agent does not go on by itself after it."}
		},
		Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
			goal, err := current(ctx, conn)
			if err != nil {
				return link.Outcome{}, err
			}
			if goal != nil && goal.GetText() != text {
				return link.Judge(false, "Another goal took the place of this one in the meantime, so nothing was cleared.", ""), nil
			}
			_, err = agentv1connect.NewAgentServiceClient(conn).ClearGoal(ctx, &agentv1.ClearGoalRequest{SessionId: id, Profile: profile})
			return link.Outcome{}, err
		}})
	criterion := link.Do(c, link.Act[part]{Name: "Remove the criterion", Done: func(part, link.Outcome) { reload() }, Call: func(ctx context.Context, conn link.Conn, p part) (link.Outcome, error) {
		goal, err := current(ctx, conn)
		if err != nil {
			return link.Outcome{}, err
		}
		n := p.place(goal.GetSubgoals())
		if n == 0 {
			return gone, nil
		}
		_, err = agentv1connect.NewAgentServiceClient(conn).RemoveSubgoal(ctx, &agentv1.RemoveSubgoalRequest{SessionId: id, Profile: profile, Index: n, RequestId: request()})
		return link.Outcome{}, err
	}})
	noCriteria := link.Do(c, link.Act[int]{Name: "Remove every criterion", Done: func(int, link.Outcome) { reload() },
		Ask: func(n int) *link.Question {
			return &link.Question{Title: "Remove every criterion?", Yes: "Remove", Danger: true, Text: "The goal no longer needs " + counted(words, n, "the %s criterion", "any of the %s criteria") + " it has."}
		},
		Call: func(ctx context.Context, conn link.Conn, _ int) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).ClearSubgoals(ctx, &agentv1.ClearSubgoalsRequest{SessionId: id, Profile: profile})
			return link.Outcome{}, err
		}})
	check := link.Do(c, link.Act[part]{Name: "Remove the check", Done: func(part, link.Outcome) { reload() }, Call: func(ctx context.Context, conn link.Conn, p part) (link.Outcome, error) {
		goal, err := current(ctx, conn)
		if err != nil {
			return link.Outcome{}, err
		}
		n := p.place(commandsOf(goal))
		if n == 0 {
			return gone, nil
		}
		_, err = agentv1connect.NewAgentServiceClient(conn).RemoveGate(ctx, &agentv1.RemoveGateRequest{SessionId: id, Profile: profile, Index: n, RequestId: request()})
		return link.Outcome{}, err
	}})
	noChecks := link.Do(c, link.Act[int]{Name: "Remove every check", Done: func(int, link.Outcome) { reload() },
		Ask: func(n int) *link.Question {
			return &link.Question{Title: "Remove every check?", Yes: "Remove", Danger: true, Text: "The goal can then be reached without " + counted(words, n, "the %s command", "any of the %s commands") + " that must pass now."}
		},
		Call: func(ctx context.Context, conn link.Conn, _ int) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).ClearGates(ctx, &agentv1.ClearGatesRequest{SessionId: id, Profile: profile})
			return link.Outcome{}, err
		}})
	term := useRemoveTerm(c, reload)
	control := link.Do(c, link.Act[change]{Name: "The change", Done: func(change, link.Outcome) { reload() },
		Ask: func(p change) *link.Question {
			if p.action != "remove" {
				return nil
			}
			return &link.Question{Title: "Remove this " + p.kind + "?", Text: "It is deleted with its prompt and its runs. Stop keeps it, so it can be resumed.", Yes: "Remove", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p change) (link.Outcome, error) {
			_, err := agentv1connect.NewAgentServiceClient(conn).Control(ctx, &agentv1.ControlRequest{SessionId: id, Profile: profile, Action: p.kind + "." + p.action,
				ExpectedRevision: p.revision, RequestId: request()})
			if connect.CodeOf(err) == connect.CodeAborted {
				reload()
				return link.Judge(false, "What repeats here changed since it was read, so nothing was done.", "It shows as it is now, so you can try again."), nil
			}
			return link.Outcome{}, err
		}})

	goal := now.GetGoal()
	switch {
	case on.goal != nil:
		var all []ui.Command
		if goal.GetStatus() == "paused" {
			all = append(all, ui.Do("Resume with "+counted(words, goal.GetMaxTurns(), "%s turn", "%s turns"), "r", resume, goal.GetText()))
		} else {
			if on.wait != nil || goal.GetWaiting() != "" {
				all = append(all, ui.Do("Go on now", "g", unwait, goal.GetText()))
			}
			all = append(all, ui.Do("Pause", "p", pause, goal.GetText()))
		}
		return append(all, ui.Do("Clear", "x", end, goal.GetText()))
	case on.term != nil:
		return []ui.Command{ui.Do("Remove", "x", term, on.term.GetTitle())}
	case on.check != nil:
		return []ui.Command{ui.Do("Remove", "x", check, part{on.check.GetCommand(), on.at}), ui.Do("Remove all", "shift+x", noChecks, len(goal.GetGates()))}
	case on.repeat != nil:
		var all []ui.Command
		keys := map[string]string{"pause": "p", "resume": "r", "stop": "s", "remove": "x"}
		for _, action := range on.repeat.GetActions() {
			all = append(all, ui.Do(words.Capital(action), keys[action], control, change{on.repeat.GetKind(), action, now.GetRevision()}))
		}
		return all
	case on.criterion != "":
		return []ui.Command{ui.Do("Remove", "x", criterion, part{on.criterion, on.at}), ui.Do("Remove all", "shift+x", noCriteria, len(goal.GetSubgoals()))}
	}
	return nil
}

// commandsOf returns the commands of a goal's checks.
func commandsOf(g *agentv1.Goal) []string {
	all := make([]string, len(g.GetGates()))
	for i, check := range g.GetGates() {
		all[i] = check.GetCommand()
	}
	return all
}
