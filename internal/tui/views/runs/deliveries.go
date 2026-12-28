package runs

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Delivery filters that are not a single state.
const (
	everyDelivery = ""
	notArrived    = "not-arrived"
)

// deliveryStates returns the states a filter includes, or nil for all states.
func deliveryStates(filter string) []string {
	switch filter {
	case everyDelivery:
		return nil
	case notArrived:
		return []string{"waiting", "sending", "failed", "unknown"}
	}
	return []string{filter}
}

// deliveriesProps are the props of deliveriesTab.
type deliveriesProps struct {
	profile  string
	marks    string // Changes when the deliveries may have changed
	run      string // Only this run's deliveries are shown at first. Empty means all runs.
	selected string // Delivery to select at first, by its ID
	inRun    bool   // Set on the run's own page
}

// deliveriesTab lists the results that are on their way to a destination, have arrived or have failed.
var deliveriesTab = component.New(func(c *state.Ctx, props deliveriesProps) element.Node {
	env := kit.Use(c)
	run, setRun := state.UseState(c, props.run)
	filter, setFilter := state.UseState(c, everyDelivery)
	most, setMost := state.UseState(c, 100)
	listed := kit.UseQuery(c, func(ctx context.Context) (*runnerv1.DeliveriesResponse, error) {
		return runner(env).Deliveries(ctx, &runnerv1.DeliveriesRequest{
			Profile: props.profile, Run: run, States: deliveryStates(filter), Limit: int32(most),
		})
	}, props.profile, props.marks, run, filter, most)
	// Deliveries outside of a run can change without any run changing.
	state.UseInterval(c, 10*time.Second, listed.Reload)

	about := kit.T("Results sent to a chat, a file or another destination, and whether they arrived.")
	switch {
	case props.inRun:
		about = ""
	case run != "":
		about = kit.T("Deliveries for run %s.", run)
	}
	actions := []kit.Action{
		{Label: kit.T("Filter"), Key: "f", Do: func() {
			options := slices.Concat([]kit.Choice{
				{Value: anything, Label: kit.T("All deliveries")},
				{Value: notArrived, Label: kit.T("Not arrived")},
			}, choices("waiting", "sending", "delivered", "failed", "unknown"))
			env.Choose(kit.Choosing{Title: kit.T("Filter the deliveries"), Options: options,
				Pick: func(_ context.Context, value string) error {
					setFilter(chosen(value))
					return nil
				}})
		}},
		{Label: kit.T("All runs"), Key: "c", Hidden: props.inRun || run == "", Do: func() { setRun("") }},
		{Label: kit.T("Show more"), Key: "m", Hidden: most >= 500 || len(listed.Value.GetDeliveries()) < most, Do: func() { setMost(500) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}
	shows := kit.T("All states")
	if filter == notArrived {
		shows = kit.T("Not arrived")
	} else if filter != everyDelivery {
		shows = stateOf(filter).word
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: actions},
		kit.Quiet(kit.T("Shown: %s", shows)),
		kit.Load(listed, func(r *runnerv1.DeliveriesResponse) element.Node {
			all := r.GetDeliveries()
			selected := firstRow(all, (*runnerv1.Queued).GetId)
			if props.selected != "" {
				selected = state.Default(props.selected)
			}
			return fit(func(roomy bool) element.Node {
				columns := []kit.Column[*runnerv1.Queued]{
					stateColumn((*runnerv1.Queued).GetState),
					{Title: kit.T("Result"), Width: style.Fr(2), Text: deliveryTitle},
					{Title: kit.T("To"), Width: style.Fr(2), Text: deliveryPlace},
					{Title: kit.T("Tries"), Width: 8, Align: style.End, Text: func(q *runnerv1.Queued) string { return kit.Number(q.GetTries()) }},
					{Title: kit.T("Changed"), Width: 17, Text: func(q *runnerv1.Queued) string { return short(q.GetUpdated()) }},
					{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: func(q *runnerv1.Queued) string {
						return kit.Or(q.GetHeld(), q.GetError())
					}},
				}
				if !roomy {
					columns = without(columns, kit.T("Tries"))
				}
				return lead(len(all), kit.Table(kit.TableProps[*runnerv1.Queued]{
					Label: kit.T("Deliveries"), Items: all, Key: (*runnerv1.Queued).GetId, Selected: selected, Filter: len(all) > 10,
					Empty:   kit.T("There are no matching deliveries."),
					Columns: columns,
					OnOpen:  func(q *runnerv1.Queued) { env.Show(deliveryTitle(q), deliveryFacts(q)) },
					Actions: func(q *runnerv1.Queued) []kit.Action {
						all := deliveryActions(env, props.profile, q, listed.Reload)
						if !props.inRun {
							all = append(all, showRun(env, props.profile, q.GetRun(), q.GetTitle()))
						}
						return all
					},
				}))
			})
		}))
})

// deliveryTitle returns the delivered result's title.
func deliveryTitle(q *runnerv1.Queued) string {
	return kit.Or(q.GetTitle(), q.GetSource(), q.GetId())
}

// deliveryPlace returns a delivery's destination.
func deliveryPlace(q *runnerv1.Queued) string {
	return kit.Or(q.GetShown(), q.GetAddress())
}

// deliveryActions returns the actions available for a delivery.
func deliveryActions(env *kit.Env, profile string, q *runnerv1.Queued, changed func()) []kit.Action {
	again := kit.Action{Label: kit.T("Send again"), Key: "s", Hidden: !q.GetResendable(), Run: func(ctx context.Context) error {
		answer, err := runner(env).Resend(ctx, &runnerv1.ResendRequest{Profile: profile, Id: q.GetId(), RequestId: uuid.NewString()})
		if err == nil {
			env.Notify(style.Success, deliveryPlace(q), answer.GetDone())
			changed()
		}
		return err
	}}
	if q.GetState() == "unknown" && !q.GetKeyed() {
		again.Confirm = kit.T("Send this to %s again? It may have arrived already, so it could end up there twice.", deliveryPlace(q))
	}
	return []kit.Action{again, {
		Label: kit.T("Drop"), Key: "d", Tone: style.Danger, Hidden: !q.GetDroppable(),
		Confirm: kit.T("Drop this delivery to %s? The result will not be sent there.", deliveryPlace(q)),
		Run: func(ctx context.Context) error {
			answer, err := runner(env).Drop(ctx, &runnerv1.DropRequest{Profile: profile, Id: q.GetId(), RequestId: uuid.NewString()})
			if err == nil {
				env.Notify(style.Success, deliveryPlace(q), answer.GetDone())
				changed()
			}
			return err
		},
	}}
}

// deliveryFacts shows everything known about a delivery.
func deliveryFacts(q *runnerv1.Queued) element.Node {
	holds, twice := kit.T("The result"), kit.T("Sending it again may deliver it twice.")
	if q.GetFailure() {
		holds = kit.T("A notice that the run failed")
	}
	if q.GetKeyed() {
		twice = kit.T("Sending it again never delivers it twice.")
	}
	s := stateOf(q.GetState())
	return component.Selectable(component.SelectableProps{}, kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: s.word, Tone: s.tone},
		kit.Fact{Label: kit.T("Paused"), Value: q.GetHeld(), Tone: style.Warning},
		kit.Fact{Label: kit.T("Error"), Value: q.GetError(), Tone: style.Danger},
		kit.Fact{Label: kit.T("To"), Value: deliveryPlace(q)},
		kit.Fact{Label: kit.T("Address"), Value: q.GetAddress()},
		kit.Fact{Label: kit.T("Content"), Value: holds},
		kit.Fact{Label: kit.T("Tries"), Value: kit.Number(q.GetTries())},
		kit.Fact{Label: kit.T("Next try"), Value: when(q.GetNext())},
		kit.Fact{Label: kit.T("Queued"), Value: when(q.GetCreated())},
		kit.Fact{Label: kit.T("Changed"), Value: when(q.GetUpdated())},
		kit.Fact{Label: kit.T("Duplicates"), Value: twice},
		kit.Fact{Label: kit.T("Started by"), Value: q.GetSource()},
		kit.Fact{Label: kit.T("Origin"), Value: q.GetOrigin()},
		kit.Fact{Label: kit.T("Run"), Value: q.GetRun()},
		kit.Fact{Label: kit.T("ID"), Value: q.GetId()},
	))
}
