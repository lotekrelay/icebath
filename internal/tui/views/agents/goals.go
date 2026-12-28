package agents

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the goals view. All but the last are about one session, and they also appear on that session's own goal page.
const (
	tabGoal         = "goal"
	tabCriteria     = "criteria"
	tabGates        = "gates"
	tabAutomations  = "automations"
	tabEverySession = "every"
)

// goalsAt is the user's place in the goals view.
type goalsAt struct {
	*desk
	ended *state.Store[bool] // Whether the list includes goals that are done or cleared
}

// newGoalsAt reads the /goal argument, which can select the first tab to show.
func newGoalsAt(arg string) *goalsAt {
	at := &goalsAt{desk: newDesk(tabGoal), ended: state.NewStore(false)}
	verb, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(arg)), " ")
	switch verb {
	case "subgoals", "subgoal", "add", "remove":
		at.tab.Set(tabCriteria)
	case "gate", "gates":
		at.tab.Set(tabGates)
	case "loop", "heartbeat", "automations":
		at.tab.Set(tabAutomations)
	case "all", "list":
		at.tab.Set(tabEverySession)
	}
	return at
}

// useControl returns a session's goal and automations and keeps them current.
func useControl(c *state.Ctx, s kit.Session, marks ...any) kit.Query[*agentv1.ControlsResponse] {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*agentv1.ControlsResponse, error) {
		if s.ID == "" {
			return nil, nil
		}
		return service(env).Controls(ctx, &agentv1.ControlsRequest{SessionId: s.ID, Profile: s.Profile})
	}, append([]any{s.ID, s.Profile}, marks...)...)
}

// goals is the view for goals. It shows the goal for the session open in the chat and the goals for all the profile's sessions.
var goals = component.New(func(c *state.Ctx, at *goalsAt) element.Node {
	env, s := kit.Use(c), kit.UseSession(c)
	beat := usePulse(c, s)
	control := useControl(c, s, beat.goal)
	every := kit.Tab{ID: tabEverySession, Label: kit.T("Every session"), Content: everyGoal(everyProps{at: at, mark: beat.goal})}
	if s.ID == "" {
		start := kit.Tab{ID: tabGoal, Label: kit.T("This session"), Content: kit.Empty(
			kit.T("The chat has no session yet. Give the agent a goal to start a session that works until the goal is met."),
			kit.Action{Label: kit.T("New session with a goal"), Primary: true, Do: func() { startGoal(env) }},
		)}
		return kit.Body(kit.BodyProps{}, tabs(tabsProps{at: at.tab, all: []kit.Tab{start, every}}))
	}
	return kit.Body(kit.BodyProps{}, tabs(tabsProps{at: at.tab, all: append(goalTabs(goalProps{at: at.desk, session: s, control: control}), every)}))
})

// startGoal asks for a goal and starts a session with it in the chat.
func startGoal(env *kit.Env) {
	env.Prompt(kit.Prompt{
		Title: kit.T("New session with a goal"), Label: kit.T("Goal"), Lines: true, Yes: kit.T("Start"),
		Hint: kit.T("Describe the result you want. A line such as \"verify: go test ./...\" says how to check it."),
		Submit: func(_ context.Context, text string) error {
			env.Home()
			env.Send("/goal -- " + text)
			return nil
		},
	})
}

// goalPage shows a session's goal. The session does not have to be open in the chat.
var goalPage = component.New(func(c *state.Ctx, s kit.Session) element.Node {
	at := state.UseMemo(c, func() *desk { return newDesk(tabGoal) }, state.OnMount)
	control := useControl(c, s, useOthers(c))
	return kit.Body(kit.BodyProps{}, tabs(tabsProps{at: at.tab, all: goalTabs(goalProps{at: at, session: s, control: control})}))
})

// everyProps are the props for everyGoal.
type everyProps struct {
	at   *goalsAt
	mark int64
}

// everyGoal lists the goals for all the profile's sessions.
var everyGoal = component.New(func(c *state.Ctx, props everyProps) element.Node {
	env, at := kit.Use(c), props.at
	ended := state.Use(c, at.ended)
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.GoalsResponse, error) {
		return service(env).Goals(ctx, &agentv1.GoalsRequest{All: ended})
	}, ended, props.mark, useOthers(c))
	all := listed.Value.GetGoals()
	selected := useRow(c, at.row("every"), keysOf(all, (*agentv1.Goal).GetSessionId))
	title := func(g *agentv1.Goal) string { return kit.Or(line(g.GetSessionTitle()), kit.T("Untitled session")) }
	open := func(g *agentv1.Goal) { env.Push(title(g), goalPage(kit.Session{ID: g.GetSessionId()})) }
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Show ended goals"), Key: "h", Hidden: ended, Do: func() { at.ended.Set(true) }},
		{Label: kit.T("Hide ended goals"), Key: "h", Hidden: !ended, Do: func() { at.ended.Set(false) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, kit.Load(listed, func(*agentv1.GoalsResponse) element.Node {
		return focused(kit.Table(kit.TableProps[*agentv1.Goal]{
			Label: kit.T("Goals"), Items: all, Key: (*agentv1.Goal).GetSessionId, Selected: selected, Filter: len(all) > 8, OnOpen: open,
			Empty: kit.T("No session in this profile has a goal."),
			Actions: func(g *agentv1.Goal) []kit.Action {
				s := kit.Session{ID: g.GetSessionId()}
				return append([]kit.Action{
					{Label: kit.T("View"), Key: "w", Do: func() { open(g) }},
					{Label: kit.T("Open the session"), Key: "o", Do: func() { env.OpenSession(g.GetSessionId(), "") }},
				}, goalStops(env, s, g, listed.Reload)...)
			},
			Columns: []kit.Column[*agentv1.Goal]{
				{Title: kit.T("State"), Width: 10, Text: func(g *agentv1.Goal) string { said, _ := goalState(g); return said },
					Tone: func(g *agentv1.Goal) style.Tone { _, tone := goalState(g); return tone }},
				{Title: kit.T("Goal"), Width: style.Fr(3), Text: (*agentv1.Goal).GetText},
				{Title: kit.T("Session"), Width: style.Fr(2), Quiet: true, Text: title},
				{Title: kit.T("Turns"), Width: 9, Align: style.End, Text: turnsSaid},
				{Title: kit.T("Changed"), Width: 14, Quiet: true, Text: func(g *agentv1.Goal) string { return short(g.GetUpdated()) }},
			},
		}))
	}))
})

// goalState describes a goal's status.
func goalState(g *agentv1.Goal) (string, style.Tone) {
	switch g.GetStatus() {
	case "active":
		if g.GetWaiting() != "" {
			return kit.T("Waiting"), style.Warning
		}
		return kit.T("Active"), style.Primary
	case "paused":
		return kit.T("Paused"), style.Warning
	case "done":
		return kit.T("Done"), style.Success
	case "cleared":
		return kit.T("Cleared"), style.Neutral
	}
	return kit.Humanize(g.GetStatus()), style.Neutral
}

// turnsSaid returns how many turns a goal has used, followed by its limit, if any.
func turnsSaid(g *agentv1.Goal) string {
	if g.GetMaxTurns() <= 0 {
		return kit.Number(g.GetTurnsUsed())
	}
	return kit.Number(g.GetTurnsUsed()) + "/" + kit.Number(g.GetMaxTurns())
}

// goalStops returns the actions to pause or resume a goal, to stop its wait, and to clear it.
func goalStops(env *kit.Env, s kit.Session, g *agentv1.Goal, reload func()) []kit.Action {
	client := service(env)
	said := func(words string, err error) error {
		if err == nil {
			env.Notify(style.Success, kit.T("The goal has changed"), words)
			reload()
		}
		return err
	}
	open := g != nil && g.GetStatus() != "done" && g.GetStatus() != "cleared"
	return []kit.Action{
		{Label: kit.T("Pause"), Key: "p", Hidden: g.GetStatus() != "active", Run: func(ctx context.Context) error {
			r, err := client.PauseGoal(ctx, &agentv1.PauseGoalRequest{SessionId: s.ID, Profile: s.Profile})
			return said(r.GetSaid(), err)
		}},
		{Label: kit.T("Resume"), Key: "p", Primary: true, Hidden: g.GetStatus() != "paused", Run: func(ctx context.Context) error {
			r, err := client.ResumeGoal(ctx, &agentv1.ResumeGoalRequest{SessionId: s.ID, Profile: s.Profile, RequestId: newRequest()})
			return said(r.GetSaid(), err)
		}},
		{Label: kit.T("Stop waiting"), Key: "u", Hidden: !open || g.GetWaiting() == "", Run: func(ctx context.Context) error {
			r, err := client.UnwaitGoal(ctx, &agentv1.UnwaitGoalRequest{SessionId: s.ID, Profile: s.Profile, RequestId: newRequest()})
			return said(r.GetSaid(), err)
		}},
		{Label: kit.T("Clear the goal"), Key: "c", Tone: style.Danger, Hidden: !open,
			Confirm: kit.T("Clear this goal? The session stops working toward it, and its criteria and gates are removed."),
			Run: func(ctx context.Context) error {
				r, err := client.ClearGoal(ctx, &agentv1.ClearGoalRequest{SessionId: s.ID, Profile: s.Profile})
				return said(r.GetSaid(), err)
			}},
	}
}

// askGoal asks for a session's goal. If the session already has a goal, the form starts with its text.
func askGoal(env *kit.Env, s kit.Session, g *agentv1.Goal, reload func()) {
	title := kit.T("Set the goal")
	request := &agentv1.SetGoalRequest{SessionId: s.ID, Profile: s.Profile}
	only := []string{"text", "draft"}
	if g != nil {
		title = kit.T("Change the goal")
		request.Text, request.Keep = g.GetText(), true
		only = append(only, "keep")
	}
	env.Ask(title, kit.FormProps{
		Message: request, Only: only, Yes: title,
		Labels: map[string]string{
			"text": kit.T("Goal"), "draft": kit.T("Work out the details first"), "keep": kit.T("Keep the criteria and gates"),
		},
		Hints: map[string]string{
			"text":  kit.T("Describe the result you want. A line such as \"verify: go test ./...\" says how to check it. The agent starts right away."),
			"draft": kit.T("A model turns your text into a description of the result, how to check it, and what to leave alone."),
			"keep":  kit.T("Otherwise the new goal starts without criteria or gates."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			r, err := service(env).SetGoal(ctx, m.(*agentv1.SetGoalRequest))
			if err == nil {
				env.Notify(style.Success, kit.T("The goal is set"), r.GetSaid())
				reload()
			}
			return err
		},
	})
}
