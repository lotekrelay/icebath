package runs

import (
	"context"
	"slices"

	"github.com/google/uuid"

	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// everyRun returns the active runs followed by the recently ended runs.
func everyRun(r *runnerv1.ListResponse) []*runnerv1.Run {
	return slices.Concat(r.GetLive(), r.GetRecent())
}

// active reports whether a run has not ended.
func active(r *runnerv1.Run) bool {
	return oneOf(r.GetState(), "waiting", "running", "left")
}

// runTitle returns a run's title, or its source or ID when the title is empty.
func runTitle(r *runnerv1.Run) string {
	return kit.Or(r.GetTitle(), r.GetSourceTitle(), r.GetSource(), r.GetId())
}

// runsProps are the props of runsTab.
type runsProps struct {
	profile string
	runs    kit.Query[*runnerv1.ListResponse]
}

// runsTab is the table of active and recently ended runs.
var runsTab = component.New(func(c *state.Ctx, props runsProps) element.Node {
	env := kit.Use(c)
	open := func(r *runnerv1.Run) {
		env.Push(runTitle(r), runPage(runPageProps{profile: props.profile, id: r.GetId()}))
	}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Scheduled jobs, webhooks, loops and other work the agent does unattended."),
	},
		kit.Load(props.runs, func(r *runnerv1.ListResponse) element.Node {
			all := everyRun(r)
			return fit(func(roomy bool) element.Node {
				columns := []kit.Column[*runnerv1.Run]{
					stateColumn((*runnerv1.Run).GetState),
					{Title: kit.T("Run"), Width: style.Fr(3), Text: runTitle},
					{Title: kit.T("Started by"), Width: style.Fr(2), Text: func(r *runnerv1.Run) string {
						return kit.Or(r.GetSourceTitle(), r.GetSource())
					}},
					{Title: kit.T("Started"), Width: 17, Text: func(r *runnerv1.Run) string { return short(r.GetStarted()) }},
					{Title: kit.T("Took"), Width: 8, Align: style.End, Text: func(r *runnerv1.Run) string {
						return took(r.GetStarted(), r.GetEnded())
					}},
				}
				if roomy {
					columns = append(columns, kit.Column[*runnerv1.Run]{Title: kit.T("Delivers to"), Width: style.Fr(2), Quiet: true,
						Text: (*runnerv1.Run).GetDeliverShown})
				}
				return lead(len(all), kit.Table(kit.TableProps[*runnerv1.Run]{
					Label: kit.T("Runs"), Items: all, Key: (*runnerv1.Run).GetId, Filter: len(all) > 10, NoSort: true,
					Selected: firstRow(all, (*runnerv1.Run).GetId),
					Empty:    kit.T("There are no active or recent unattended runs."),
					Columns:  columns, OnOpen: open,
					Actions: func(r *runnerv1.Run) []kit.Action { return runActions(env, props.profile, r, "") },
				}))
			})
		}))
})

// runActions returns the actions available for a run. The reason is the initial text in the stop dialog.
func runActions(env *kit.Env, profile string, r *runnerv1.Run, reason string) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Stop the run"), Key: "x", Tone: style.Danger, Hidden: !active(r), Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Stop %s", runTitle(r)), Label: kit.T("Reason"), Value: reason, Optional: true, Yes: kit.T("Stop the run"),
				Hint: kit.T("The reason is saved in the run's history. You can leave it empty."),
				Submit: func(ctx context.Context, why string) error {
					answer, err := runner(env).Cancel(ctx, &runnerv1.CancelRequest{
						Profile: profile, Id: r.GetId(), Reason: why, RequestId: uuid.NewString(),
					})
					if err == nil {
						env.Notify(style.Success, runTitle(answer.GetRun()), answer.GetMessage())
					}
					return err
				},
			})
		}},
		openChat(env, profile, r.GetSession()),
	}
}

// openChat returns the action that opens a run's chat. It is hidden when session is empty.
func openChat(env *kit.Env, profile, session string) kit.Action {
	return kit.Action{Label: kit.T("Open the chat"), Key: "o", Hidden: session == "", Do: func() { env.OpenSession(session, profile) }}
}

// showRun returns the action that opens a run's page. It is hidden when run is empty.
func showRun(env *kit.Env, profile, run, title string) kit.Action {
	return kit.Action{Label: kit.T("Show the run"), Key: "g", Hidden: run == "", Do: func() {
		env.Push(kit.Or(title, kit.T("Run")), runPage(runPageProps{profile: profile, id: run}))
	}}
}

// runPageProps are the props of runPage.
type runPageProps struct {
	profile, id string
	reason      string // Initial text in the stop dialog
}

// runPage shows a run live, with its reply, deliveries and attempts.
var runPage component.FC[runPageProps]

// runPage is assigned in init because it links to other pages that link back to it. A plain initial value would be an initialization
// cycle.
func init() {
	runPage = component.New(func(c *state.Ctx, props runPageProps) element.Node {
		runs := useRuns(c, props.profile)
		return kit.Load(runs, func(r *runnerv1.ListResponse) element.Node {
			marks := pulse(r)
			deliveries := deliveriesTab(deliveriesProps{profile: props.profile, marks: marks, run: props.id, inRun: true})
			attempts := attemptsTab(attemptsProps{profile: props.profile, marks: marks, run: props.id, inRun: true})
			for _, run := range everyRun(r) {
				if run.GetId() != props.id {
					continue
				}
				return component.Col(component.Props{Key: "run", Style: style.Merge(kit.Fill, style.Style{Gap: 1, Padding: style.XY(1, 0)})},
					heading(runTitle(run), stateOf(run.GetState()), kit.Or(run.GetSourceTitle(), run.GetSource())),
					tabs("",
						kit.Tab{ID: "overview", Label: kit.T("Overview"), Content: runOverview(runViewProps{runPageProps: props, run: run})},
						kit.Tab{ID: "deliveries", Label: kit.T("Deliveries"), Badge: count(len(run.GetSent())), Content: deliveries},
						kit.Tab{ID: "attempts", Label: kit.T("Attempts"), Content: attempts},
					))
			}
			return component.Col(component.Props{Key: "ledger", Style: style.Merge(kit.Fill, style.Style{Gap: 1, Padding: style.XY(1, 0)})},
				kit.Quiet(kit.T("The run %s is not in the recent list. Its remaining history is shown here.", props.id)),
				tabs("",
					kit.Tab{ID: "attempts", Label: kit.T("Attempts"), Content: attempts},
					kit.Tab{ID: "deliveries", Label: kit.T("Deliveries"), Content: deliveries},
				))
		})
	})
}

// runViewProps are the props of runOverview.
type runViewProps struct {
	runPageProps
	run *runnerv1.Run
}

// runOverview shows a run's status and the start of its reply.
var runOverview = component.New(func(c *state.Ctx, props runViewProps) element.Node {
	env, r := kit.Use(c), props.run
	attempt, where := "", ""
	if r.GetAttempt() > 1 {
		attempt = kit.T("%d, after icebath restarted", r.GetAttempt())
	}
	if r.GetElsewhere() {
		where = kit.T("Another icebath process")
	}
	facts := []kit.Fact{
		{Label: kit.T("Failure"), Value: r.GetFailure(), Tone: style.Danger},
		{Label: kit.T("Started"), Value: when(r.GetStarted())},
		{Label: kit.T("Ended"), Value: when(r.GetEnded())},
		{Label: kit.T("Took"), Value: took(r.GetStarted(), r.GetEnded())},
		{Label: kit.T("Attempt"), Value: attempt},
		{Label: kit.T("Runs in"), Value: where},
		{Label: kit.T("Delivers to"), Value: r.GetDeliverShown()},
	}
	for _, s := range r.GetSent() {
		words, tone := sendingWords(s)
		facts = append(facts, kit.Fact{Label: kit.Or(s.GetShown(), s.GetAddress()), Value: words, Tone: tone})
	}
	facts = append(facts, kit.Fact{Label: kit.T("Session"), Value: r.GetSession()}, kit.Fact{Label: kit.T("ID"), Value: r.GetId()})
	var reply element.Node
	if r.GetReply() != "" {
		reply = kit.Section(kit.T("Reply"), component.Selectable(component.SelectableProps{},
			component.Markdown(component.MarkdownProps{Content: r.GetReply()})))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This run"), Actions: runActions(env, props.profile, r, props.reason)},
		scroll(kit.Facts(facts...), reply))
})

// sendingWords describes a result's delivery status for one address.
func sendingWords(s *runnerv1.Sending) (string, style.Tone) {
	tries := kit.N(s.GetTries(), "%d try", "%d tries", s.GetTries())
	switch {
	case s.GetDelivered() && s.GetError() != "":
		return kit.T("Partly delivered. %s", s.GetError()), style.Warning
	case s.GetDelivered():
		return kit.T("Delivered"), style.Success
	case s.GetUnknown():
		return kit.T("It is not known whether this arrived. %s", s.GetError()), style.Warning
	case s.GetHeld() != "":
		return kit.T("Paused. %s", s.GetHeld()), style.Warning
	case s.GetNext() != nil:
		return kit.T("Next try at %s, after %s. %s", kit.When(local(s.GetNext())), tries, s.GetError()), style.Warning
	case s.GetError() != "":
		return kit.T("Failed after %s. %s", tries, s.GetError()), style.Danger
	}
	return kit.T("Waiting"), style.Secondary
}
