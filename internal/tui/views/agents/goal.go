package agents

import (
	"context"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// goalProps are the props for the tabs about a session's goal.
type goalProps struct {
	at      *desk
	session kit.Session
	control kit.Query[*agentv1.ControlsResponse]
}

// goal returns the session's goal, or nil if the session does not have a goal.
func (p goalProps) goal() *agentv1.Goal {
	return p.control.Value.GetControl().GetGoal()
}

// goalTabs returns the tabs about a session's goal and automations.
func goalTabs(props goalProps) []kit.Tab {
	g := props.goal()
	return []kit.Tab{
		{ID: tabGoal, Label: kit.T("Goal"), Content: goalTab(props)},
		{ID: tabCriteria, Label: kit.T("Criteria"), Badge: count(len(g.GetSubgoals())), Content: criteriaTab(props)},
		{ID: tabGates, Label: kit.T("Gates"), Badge: count(len(g.GetGates())), Content: gatesTab(props)},
		{ID: tabAutomations, Label: kit.T("Automations"), Badge: count(len(props.control.Value.GetControl().GetAutomations())),
			Content: automationsTab(props)},
	}
}

// goalTab shows a session's goal and its progress.
var goalTab = component.New(func(c *state.Ctx, props goalProps) element.Node {
	env, s, g := kit.Use(c), props.session, props.goal()
	set := kit.Action{Label: kit.T("Set a goal"), Key: "e", Primary: true, Do: func() { askGoal(env, s, g, props.control.Reload) }}
	if g != nil {
		set.Label, set.Primary = kit.T("Change the goal"), false
	}
	actions := append([]kit.Action{set}, goalStops(env, s, g, props.control.Reload)...)
	return kit.Body(kit.BodyProps{Plain: true, Actions: append(actions, kit.Action{Label: kit.T("Reload"), Key: "r", Do: props.control.Reload})},
		kit.Load(props.control, func(r *agentv1.ControlsResponse) element.Node {
			if g == nil {
				return kit.Empty(kit.T("This session has no goal. Set a goal, and the agent continues turn after turn until a judge decides that the goal is met."))
			}
			return scroll(goalFacts(g, r.GetControl())...)
		}),
	)
})

// goalFacts shows everything known about a goal except its criteria and gates.
func goalFacts(g *agentv1.Goal, control *agentv1.SessionControl) []element.Node {
	said, tone := goalState(g)
	verdict := kit.Humanize(g.GetLastVerdict())
	all := []element.Node{
		component.Text(g.GetText()),
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
			kit.Fact{Label: kit.T("Why it is paused"), Value: g.GetPausedReason()},
			kit.Fact{Label: kit.T("Waiting for"), Value: kit.Or(g.GetWaiting(), barrier(control.GetWait()))},
			kit.Fact{Label: kit.T("Turns used"), Value: turnsSaid(g)},
			kit.Fact{Label: kit.T("Latest judgment"), Value: verdict},
			kit.Fact{Label: kit.T("Its reason"), Value: g.GetLastReason()},
			kit.Fact{Label: kit.T("Set"), Value: when(g.GetCreated())},
			kit.Fact{Label: kit.T("Changed"), Value: when(g.GetUpdated())},
		),
	}
	if terms := g.GetContract(); len(terms) > 0 {
		facts := make([]kit.Fact, len(terms))
		for i, t := range terms {
			facts[i] = kit.Fact{Label: t.GetTitle(), Value: t.GetText()}
		}
		all = append(all, kit.Section(kit.T("Agreed terms"), kit.Facts(facts...)))
	}
	return all
}

// barrier describes why a goal is waiting.
func barrier(w *agentv1.WaitBarrier) string {
	switch {
	case w == nil:
		return ""
	case w.GetUntil() != nil:
		return kit.T("It continues at %s.", when(w.GetUntil()))
	case w.GetTarget() != "":
		return kit.T("It continues once the process %s has ended.", w.GetTarget())
	}
	return w.GetReason()
}

// numbered is a text with its position in a list, starting at 1.
type numbered struct {
	place int
	text  string
}

// goalSaid returns a function that confirms a change to the goal with a toast and reloads the goal.
func goalSaid(env *kit.Env, reload func()) func(words string, err error) error {
	return func(words string, err error) error {
		if err == nil {
			env.Notify(style.Success, kit.T("The goal has changed"), words)
			reload()
		}
		return err
	}
}

// criteriaTab lists the conditions that must be true, besides the goal itself, before the session's goal is met.
var criteriaTab = component.New(func(c *state.Ctx, props goalProps) element.Node {
	env, s, g := kit.Use(c), props.session, props.goal()
	said := goalSaid(env, props.control.Reload)
	all := make([]numbered, len(g.GetSubgoals()))
	for i, text := range g.GetSubgoals() {
		all[i] = numbered{place: i + 1, text: text}
	}
	key := func(n numbered) string { return strconv.Itoa(n.place) }
	selected := useRow(c, props.at.row(tabCriteria), keysOf(all, key))
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("The goal is met only when all its criteria are met too."),
		Actions: []kit.Action{
			{Label: kit.T("Add a criterion"), Key: "a", Primary: g != nil, Disabled: g == nil, Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Add a criterion"), Label: kit.T("Criterion"), Lines: true, Yes: kit.T("Add"),
					Hint: kit.T("Something that must be true at the end, such as \"The README explains the new flag\"."),
					Submit: func(ctx context.Context, text string) error {
						r, err := service(env).AddSubgoal(ctx, &agentv1.AddSubgoalRequest{SessionId: s.ID, Profile: s.Profile, Text: text, RequestId: newRequest()})
						return said(r.GetSaid(), err)
					},
				})
			}},
			{Label: kit.T("Remove all"), Key: "c", Tone: style.Danger, Disabled: len(all) == 0,
				Confirm: kit.T("Remove all criteria from this goal? After that, only the goal itself has to be met."),
				Run: func(ctx context.Context) error {
					r, err := service(env).ClearSubgoals(ctx, &agentv1.ClearSubgoalsRequest{SessionId: s.ID, Profile: s.Profile})
					return said(r.GetSaid(), err)
				}},
		},
	}, kit.Load(props.control, func(*agentv1.ControlsResponse) element.Node {
		if g == nil {
			return kit.Empty(kit.T("This session has no goal. Set a goal first, then add criteria to it."))
		}
		return focused(kit.Table(kit.TableProps[numbered]{
			Label: kit.T("Criteria"), Items: all, Key: key, Selected: selected, NoSort: true, Empty: kit.T("The goal has no criteria."),
			OnOpen: func(n numbered) { env.Show(kit.T("Criterion %d", n.place), component.Text(n.text)) },
			Actions: func(n numbered) []kit.Action {
				return []kit.Action{{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
					Confirm: kit.T("Remove this criterion? The goal no longer has to meet it.\n\n%s", brief(n.text)),
					Run: func(ctx context.Context) error {
						r, err := service(env).RemoveSubgoal(ctx, &agentv1.RemoveSubgoalRequest{
							SessionId: s.ID, Profile: s.Profile, Index: int32(n.place), RequestId: newRequest(),
						})
						return said(r.GetSaid(), err)
					}}}
			},
			Columns: []kit.Column[numbered]{
				{Title: "#", Width: 4, Align: style.End, Text: key},
				{Title: kit.T("Criterion"), Width: style.Fr(1), Text: func(n numbered) string { return n.text }},
			},
		}))
	}))
})

// gate is a command that must succeed, with its position in the list, starting at 1.
type gate struct {
	*agentv1.GoalGate
	place int
}

// gatesTab lists the commands that must succeed before the session's goal is met.
var gatesTab = component.New(func(c *state.Ctx, props goalProps) element.Node {
	env, s, g := kit.Use(c), props.session, props.goal()
	said := goalSaid(env, props.control.Reload)
	all := make([]gate, len(g.GetGates()))
	for i, one := range g.GetGates() {
		all[i] = gate{GoalGate: one, place: i + 1}
	}
	key := func(g gate) string { return strconv.Itoa(g.place) }
	selected := useRow(c, props.at.row(tabGates), keysOf(all, key))
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("A gate is a command that must succeed before the goal counts as met. It runs without asking you each time the agent thinks the goal is done."),
		Actions: []kit.Action{
			{Label: kit.T("Add a gate"), Key: "a", Primary: g != nil, Disabled: g == nil, Do: func() { askGate(env, s, said) }},
			{Label: kit.T("Remove all"), Key: "c", Tone: style.Danger, Disabled: len(all) == 0,
				Confirm: kit.T("Remove all gates from this goal? After that, no command checks the work."),
				Run: func(ctx context.Context) error {
					r, err := service(env).ClearGates(ctx, &agentv1.ClearGatesRequest{SessionId: s.ID, Profile: s.Profile})
					return said(r.GetSaid(), err)
				}},
		},
	}, kit.Load(props.control, func(*agentv1.ControlsResponse) element.Node {
		if g == nil {
			return kit.Empty(kit.T("This session has no goal. Set a goal first, then add gates to it."))
		}
		return focused(kit.Table(kit.TableProps[gate]{
			Label: kit.T("Gates"), Items: all, Key: key, Selected: selected, NoSort: true, Empty: kit.T("The goal has no gates."),
			OnOpen: func(g gate) {
				words, tone := gateState(g)
				env.Show(kit.T("Gate %d", g.place), component.Col(component.Props{Gap: 1},
					component.CodeBlock(component.CodeBlockProps{Code: g.GetCommand(), Language: "bash"}),
					kit.Facts(
						kit.Fact{Label: kit.T("Last run"), Value: words, Tone: tone},
						kit.Fact{Label: kit.T("Failed attempts"), Value: triesSaid(g)},
						kit.Fact{Label: kit.T("Protected files"), Value: strings.Join(g.GetFrozen(), "\n")},
					)))
			},
			Actions: func(g gate) []kit.Action {
				return []kit.Action{{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
					Confirm: kit.T("Remove this gate? The command no longer checks the work.\n\n%s", brief(g.GetCommand())),
					Run: func(ctx context.Context) error {
						r, err := service(env).RemoveGate(ctx, &agentv1.RemoveGateRequest{
							SessionId: s.ID, Profile: s.Profile, Index: int32(g.place), RequestId: newRequest(),
						})
						return said(r.GetSaid(), err)
					}}}
			},
			Columns: []kit.Column[gate]{
				{Title: "#", Width: 4, Align: style.End, Text: key},
				{Title: kit.T("Command"), Width: style.Fr(2), Text: func(g gate) string { return g.GetCommand() }},
				{Title: kit.T("Last run"), Width: 20, Text: func(g gate) string { said, _ := gateState(g); return said },
					Tone: func(g gate) style.Tone { _, tone := gateState(g); return tone }},
				{Title: kit.T("Tries"), Width: 7, Align: style.End, Text: triesSaid},
				{Title: kit.T("Protected files"), Width: style.Fr(1), Quiet: true, Text: func(g gate) string { return strings.Join(g.GetFrozen(), ", ") }},
			},
		}))
	}))
})

// gateState describes a gate's last run.
func gateState(g gate) (string, style.Tone) {
	switch {
	case g.ExitCode == nil:
		return kit.T("Has not run"), style.Neutral
	case g.GetExitCode() == 0:
		return kit.T("Passed"), style.Success
	}
	return kit.T("Failed with code %d", g.GetExitCode()), style.Danger
}

// triesSaid returns how often a gate has been tried, followed by its limit, if any.
func triesSaid(g gate) string {
	if g.GetMaxRetries() <= 0 {
		return kit.Number(g.GetAttempts())
	}
	return kit.Number(g.GetAttempts()) + "/" + kit.Number(g.GetMaxRetries())
}

// askGate asks for a command that must succeed before the goal is met.
func askGate(env *kit.Env, s kit.Session, said func(string, error) error) {
	env.Ask(kit.T("Add a gate"), kit.FormProps{
		Message: &agentv1.AddGateRequest{SessionId: s.ID, Profile: s.Profile}, Only: []string{"command", "freeze"}, Yes: kit.T("Add"),
		Labels: map[string]string{"command": kit.T("Command"), "freeze": kit.T("Protected files")},
		Hints: map[string]string{
			"command": kit.T("A shell command such as \"go test ./...\". It runs in the session's folder and must exit with code 0."),
			"freeze":  kit.T("Files or folders in the session's folder, one per line. The gate fails if any of them changes, so the agent cannot pass it by editing the tests."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			r, err := service(env).AddGate(ctx, m.(*agentv1.AddGateRequest))
			return said(r.GetSaid(), err)
		},
	})
}

// automationsTab lists a session's loops and heartbeats.
var automationsTab = component.New(func(c *state.Ctx, props goalProps) element.Node {
	env := kit.Use(c)
	control := props.control.Value.GetControl()
	all := control.GetAutomations()
	selected := useRow(c, props.at.row(tabAutomations), keysOf(all, (*agentv1.Automation).GetKind))
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Loops and heartbeats wake the session repeatedly. Start them with the commands /loop and /heartbeat."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: props.control.Reload}},
	}, kit.Load(props.control, func(*agentv1.ControlsResponse) element.Node {
		return focused(kit.Table(kit.TableProps[*agentv1.Automation]{
			Label: kit.T("Automations"), Items: all, Key: (*agentv1.Automation).GetKind, Selected: selected, NoSort: true,
			Empty:  kit.T("This session has no automations."),
			OnOpen: func(a *agentv1.Automation) { env.Show(automationName(a), automationFacts(a)) },
			Actions: func(a *agentv1.Automation) []kit.Action {
				var out []kit.Action
				for _, name := range a.GetActions() {
					out = append(out, automationAction(env, props, a, name, control.GetRevision()))
				}
				return out
			},
			Columns: []kit.Column[*agentv1.Automation]{
				{Title: kit.T("Kind"), Width: 12, Text: automationName},
				{Title: kit.T("State"), Width: 14, Text: func(a *agentv1.Automation) string { said, _ := automationState(a); return said },
					Tone: func(a *agentv1.Automation) style.Tone { _, tone := automationState(a); return tone }},
				{Title: kit.T("Prompt"), Width: style.Fr(2), Text: (*agentv1.Automation).GetPrompt},
				{Title: kit.T("How often"), Width: style.Fr(1), Text: (*agentv1.Automation).GetCadence},
				{Title: kit.T("Runs"), Width: 9, Align: style.End, Text: runsSaid},
				{Title: kit.T("Next"), Width: 14, Text: func(a *agentv1.Automation) string { return short(a.GetNext()) }},
			},
		}))
	}))
})

// automationName returns a label for an automation's kind.
func automationName(a *agentv1.Automation) string {
	switch a.GetKind() {
	case "loop":
		return kit.T("Loop")
	case "heartbeat":
		return kit.T("Heartbeat")
	}
	return kit.Humanize(a.GetKind())
}

// automationState describes an automation's status.
func automationState(a *agentv1.Automation) (string, style.Tone) {
	switch {
	case a.GetRunning():
		return kit.T("Running"), style.Primary
	case a.GetStatus() == "active" && a.GetDeferredByGoal():
		return kit.T("After the goal"), style.Warning
	case a.GetStatus() == "active":
		return kit.T("Active"), style.Success
	case a.GetStatus() == "paused":
		return kit.T("Paused"), style.Warning
	case a.GetStatus() == "done":
		return kit.T("Done"), style.Neutral
	}
	return kit.Humanize(a.GetStatus()), style.Neutral
}

// runsSaid returns how often an automation has run, followed by its limit, if any.
func runsSaid(a *agentv1.Automation) string {
	if a.GetTimes() <= 0 {
		return kit.Number(a.GetRuns())
	}
	return kit.Number(a.GetRuns()) + "/" + kit.Number(a.GetTimes())
}

// automationFacts shows everything known about an automation.
func automationFacts(a *agentv1.Automation) element.Node {
	said, tone := automationState(a)
	limit := ""
	if a.GetTimes() > 0 {
		limit = kit.T("It ends after %s runs.", kit.Number(a.GetTimes()))
		if a.GetBudget() {
			limit = kit.T("It pauses after %s runs, the profile's limit.", kit.Number(a.GetTimes()))
		}
	}
	pace := ""
	if a.GetMode() == "paced" {
		pace = kit.T("The agent sets the pace.")
	}
	delay := ""
	if a.GetDelaySeconds() > 0 {
		delay = kit.Span(time.Duration(a.GetDelaySeconds() * float64(time.Second)).Round(time.Second))
	}
	quiet := ""
	if a.GetQuiet() {
		quiet = kit.T("Only the final reply is sent to a linked chat.")
	}
	return component.Col(component.Props{Gap: 1}, component.Text(a.GetPrompt()), kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
		kit.Fact{Label: kit.T("Why it stopped"), Value: a.GetReason()},
		kit.Fact{Label: kit.T("How often"), Value: a.GetCadence()},
		kit.Fact{Label: kit.T("Pace"), Value: pace},
		kit.Fact{Label: kit.T("Wait between runs"), Value: delay},
		kit.Fact{Label: kit.T("Runs so far"), Value: kit.Number(a.GetRuns())},
		kit.Fact{Label: kit.T("Limit"), Value: limit},
		kit.Fact{Label: kit.T("Stops when"), Value: a.GetUntil()},
		kit.Fact{Label: kit.T("In chat apps"), Value: quiet},
		kit.Fact{Label: kit.T("Last run"), Value: when(a.GetLast())},
		kit.Fact{Label: kit.T("Next run"), Value: when(a.GetNext())},
		kit.Fact{Label: kit.T("Started"), Value: when(a.GetCreated())},
	))
}

// automationAction returns an action for an automation. The revision comes from the list on the screen. The server refuses the
// action if the session's automations have changed since then.
func automationAction(env *kit.Env, props goalProps, a *agentv1.Automation, name, revision string) kit.Action {
	action := kit.Action{Label: kit.Humanize(name), Run: func(ctx context.Context) error {
		r, err := service(env).Control(ctx, &agentv1.ControlRequest{
			SessionId: props.session.ID, Profile: props.session.Profile, Action: a.GetKind() + "." + name, ExpectedRevision: revision,
			RequestId: newRequest(),
		})
		props.control.Reload()
		if err == nil {
			env.Notify(style.Success, automationName(a), r.GetSaid())
		}
		return err
	}}
	switch name {
	case "pause":
		action.Label, action.Key = kit.T("Pause"), "p"
	case "resume":
		action.Label, action.Key, action.Primary = kit.T("Resume"), "p", true
	case "stop":
		action.Label, action.Key, action.Tone = kit.T("Stop"), "x", style.Danger
		action.Confirm = kit.T("Stop this automation? It does not wake the session again until you resume it.")
	case "remove":
		action.Label, action.Key, action.Tone = kit.T("Remove"), "d", style.Danger
		action.Confirm = kit.T("Remove this automation for good? Its prompt and schedule are lost.")
	}
	return action
}
