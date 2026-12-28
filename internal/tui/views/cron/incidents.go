package cron

import (
	"context"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// incidentsProps are the props for incidentsTab.
type incidentsProps struct {
	job   *cronv1.Job            // Job to list incidents for. Nil means all jobs.
	marks string                 // Changes when the incidents may have changed
	open  func(*cronv1.Incident) // Opens an incident's job. Nil if that job is already open.
}

// incidentsTab lists the incidents for one job or for all jobs. An incident is a series of failures with the same kind of error, and it
// is reported once.
var incidentsTab = component.New(func(c *state.Ctx, props incidentsProps) element.Node {
	env := kit.Use(c)
	open, setOpen := state.UseState(c, false)
	listed := kit.UseQuery(c, func(ctx context.Context) (*cronv1.IncidentsResponse, error) {
		return service(env).Incidents(ctx, &cronv1.IncidentsRequest{Job: props.job.GetId(), Open: open})
	}, props.marks, props.job.GetId(), open)
	toggle := kit.Action{Label: kit.T("Show only open incidents"), Key: "f", Do: func() { setOpen(!open) }}
	if open {
		toggle.Label = kit.T("Show all incidents")
	}
	acknowledge := func(i *cronv1.Incident) kit.Action {
		return kit.Action{Label: kit.T("Acknowledge"), Key: "k", Disabled: i.GetState() != "detected" && i.GetState() != "alerted",
			Run: func(ctx context.Context) error {
				err := ack(ctx, env, i.GetId())
				if err == nil {
					listed.Reload()
				}
				return err
			}}
	}
	return kit.Body(kit.BodyProps{
		Plain:   true,
		About:   kit.T("Repeated failures with the same kind of error count as one incident. An acknowledged incident is not reported again until the error changes."),
		Actions: []kit.Action{toggle, health(env), {Label: kit.T("Reload"), Key: "r", Do: listed.Reload}},
	},
		kit.Load(listed, func(r *cronv1.IncidentsResponse) element.Node {
			empty := kit.T("There are no incidents.")
			if open {
				empty = kit.T("There are no open incidents.")
			}
			var ledger element.Node
			if n := r.GetFailedRuns(); n > 0 {
				ledger = kit.Quiet(kit.N(n, "%d run has failed, most recently %s.", "%d runs have failed, most recently %s.",
					n, ago(r.GetLastFailedRun())))
			}
			columns := []kit.Column[*cronv1.Incident]{
				{Title: kit.T("State"), Width: 14, Text: func(i *cronv1.Incident) string { return first(incidentState(i.GetState())) },
					Tone: func(i *cronv1.Incident) style.Tone { return second(incidentState(i.GetState())) }},
				{Title: kit.T("Job"), Width: style.Fr(2), Text: (*cronv1.Incident).GetJobName},
				{Title: kit.T("Kind"), Width: 14, Text: func(i *cronv1.Incident) string { return failureKind(i.GetKind()) }},
				{Title: kit.T("Failures"), Width: 11, Align: style.End, Text: func(i *cronv1.Incident) string { return kit.Number(i.GetFailures()) }},
				{Title: kit.T("Last failure"), Width: 16, Text: func(i *cronv1.Incident) string { return ago(i.GetLast()) }},
				{Title: kit.T("Error"), Width: style.Fr(3), Quiet: true, Text: (*cronv1.Incident).GetError},
			}
			if props.job != nil {
				columns = append(columns[:1:1], columns[2:]...)
			}
			return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, ledger,
				kit.Table(kit.TableProps[*cronv1.Incident]{
					Label: kit.T("Incidents"), Items: r.GetIncidents(), Key: (*cronv1.Incident).GetId, Empty: empty, Columns: columns,
					OnOpen: func(i *cronv1.Incident) { env.Show(i.GetJobName(), incidentDetail(i)) },
					Actions: func(i *cronv1.Incident) []kit.Action {
						return []kit.Action{acknowledge(i), {Label: kit.T("Open the job"), Key: "j", Hidden: props.open == nil,
							Do: func() { props.open(i) }}}
					},
				}).Key("incidents"))
		}))
})

// incidentDetail shows an incident's details and its error.
func incidentDetail(i *cronv1.Incident) element.Node {
	words, tone := incidentState(i.GetState())
	return component.Col(component.Props{Gap: 1},
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: words, Tone: tone},
			kit.Fact{Label: kit.T("Kind"), Value: failureKind(i.GetKind())},
			kit.Fact{Label: kit.T("Failures"), Value: kit.Number(i.GetFailures())},
			kit.Fact{Label: kit.T("First failure"), Value: when(i.GetFirst())},
			kit.Fact{Label: kit.T("Last failure"), Value: when(i.GetLast())},
			kit.Fact{Label: kit.T("Reported"), Value: when(i.GetAlerted())},
			kit.Fact{Label: kit.T("Acknowledged"), Value: when(i.GetAcked())},
			kit.Fact{Label: kit.T("Closed"), Value: when(i.GetClosed())},
			kit.Fact{Label: kit.T("ID"), Value: i.GetId()},
		),
		component.Selectable(component.SelectableProps{}, component.Text(i.GetError())))
}

// health opens the doctor at the check for job problems, such as overdue runs and missing scripts.
func health(env *kit.Env) kit.Action {
	return kit.Action{Label: kit.T("Find problems"), Key: "h", Do: func() { env.Open("doctor", "cron.jobs") }}
}
