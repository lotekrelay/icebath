package programs

import (
	"context"
	"strconv"
	"time"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// useHistory fetches the profile's runs. It fetches them again after every run, and every few seconds while a run is in progress.
func useHistory(c *state.Ctx, d desk) kit.Query[*packagesv1.HistoryResponse] {
	runs := kit.UseQuery(c, func(ctx context.Context) (*packagesv1.HistoryResponse, error) {
		return d.client().History(ctx, &packagesv1.HistoryRequest{Profile: d.profile})
	}, d.profile)
	useChanges(c, runs.Reload)
	var every time.Duration
	for _, r := range runs.Value.GetRuns() {
		if r.GetRunning() {
			every = 3 * time.Second
		}
	}
	state.UseInterval(c, every, runs.Reload)
	return runs
}

// runKey returns a key that identifies a run.
func runKey(r *packagesv1.Run) string {
	return strconv.FormatInt(at(r.GetStarted()).UnixNano(), 10) + strconv.Itoa(int(r.GetKind()))
}

// runKind returns the label for a run's kind.
func runKind(r *packagesv1.Run) string {
	switch r.GetKind() {
	case packagesv1.Kind_KIND_INSTALL:
		return kit.T("Install")
	case packagesv1.Kind_KIND_REMOVE:
		return kit.T("Removal")
	case packagesv1.Kind_KIND_CHECK:
		return kit.T("Check")
	case packagesv1.Kind_KIND_UPDATE:
		return kit.T("Update")
	case packagesv1.Kind_KIND_PIN:
		return kit.T("Version pin")
	case packagesv1.Kind_KIND_CLEAN:
		return kit.T("Clean-up")
	}
	return kit.T("Run")
}

// runEnd describes a run's result.
func runEnd(r *packagesv1.Run) (string, style.Tone) {
	switch {
	case r.GetRunning():
		return kit.T("Running"), style.Secondary
	case r.GetFinished() == nil:
		return kit.T("Interrupted"), style.Warning
	case !r.GetOk():
		return kit.T("Failed"), style.Danger
	case len(r.GetWarnings()) > 0:
		return kit.T("With warnings"), style.Warning
	}
	return kit.T("Done"), style.Success
}

// runNames lists the programs named in a run's request, or says that it was for everything.
func runNames(r *packagesv1.Run) string {
	return kit.Or(list(r.GetNames()), kit.T("Everything"))
}

// historyTab shows the profile's runs in a table.
var historyTab = component.New(func(c *state.Ctx, d desk) element.Node {
	runs := useHistory(c, d)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Last failed log"), Key: "l", Do: func() {
			d.env.Push(kit.T("Last failed log"), kit.Body(kit.BodyProps{}, lastLog(d)))
		}},
		{Label: kit.T("Reload"), Key: "r", Do: runs.Reload},
	}},
		kit.Load(runs, func(r *packagesv1.HistoryResponse) element.Node {
			return kit.Table(kit.TableProps[*packagesv1.Run]{
				Label: kit.T("Runs"), Items: r.GetRuns(), Key: runKey, NoSort: true,
				Empty: kit.T("Nothing was installed, checked or removed in this profile yet."),
				Columns: []kit.Column[*packagesv1.Run]{
					{Title: kit.T("When"), Width: 18, Text: func(r *packagesv1.Run) string { return kit.Short(at(r.GetStarted())) }},
					{Title: kit.T("Run"), Width: 13, Text: runKind},
					{Title: kit.T("Result"), Width: 14, Text: func(r *packagesv1.Run) string { return first(runEnd(r)) },
						Tone: func(r *packagesv1.Run) style.Tone { return second(runEnd(r)) }},
					{Title: kit.T("Programs"), Width: style.Fr(1), Text: runNames},
					{Title: kit.T("Steps"), Width: 6, Align: style.End, Text: func(r *packagesv1.Run) string { return kit.Number(len(r.GetSteps())) }},
				},
				OnOpen: func(r *packagesv1.Run) { d.env.Push(runKind(r), runPage(runProps{desk: d, key: runKey(r)})) },
			})
		}),
	)
})

// runProps are the props of runPage.
type runProps struct {
	desk
	key string
}

// runPage shows one run with its steps, and keeps it up to date while it is in progress.
var runPage = component.New(func(c *state.Ctx, props runProps) element.Node {
	d := props.desk
	return kit.Load(useHistory(c, d), func(h *packagesv1.HistoryResponse) element.Node {
		var r *packagesv1.Run
		for _, one := range h.GetRuns() {
			if runKey(one) == props.key {
				r = one
			}
		}
		if r == nil {
			return kit.Empty(kit.T("This run is no longer in the history."))
		}
		words, tone := runEnd(r)
		took := ""
		if r.GetFinished() != nil {
			took = seconds(at(r.GetFinished()).Sub(at(r.GetStarted())).Seconds())
		}
		facts := []kit.Fact{
			{Label: kit.T("Result"), Value: words, Tone: tone},
			{Label: kit.T("Programs"), Value: runNames(r)},
			{Label: kit.T("Started"), Value: kit.When(at(r.GetStarted()))},
			{Label: kit.T("Duration"), Value: took},
			{Label: kit.T("Refused"), Value: clean(r.GetRefusal()), Tone: style.Danger},
		}
		for _, w := range r.GetWarnings() {
			facts = append(facts, kit.Fact{Label: kit.T("Warning"), Value: clean(w), Tone: style.Warning})
		}
		return kit.Body(kit.BodyProps{}, kit.Facts(facts...), stepTable(d, r.GetSteps()))
	})
})

// stepTable shows a run's steps. Opening a step shows its log, or its details if there is no log.
func stepTable(d desk, steps []*packagesv1.Step) element.Node {
	open := func(s *packagesv1.Step) {
		if s.GetLog() != "" {
			d.env.Push(kit.T("%s log", clean(s.GetName())), kit.Body(kit.BodyProps{}, logPage(logProps{desk: d, path: s.GetLog()})))
			return
		}
		d.env.Show(clean(s.GetName()), component.Text(kit.Or(clean(s.GetDetail()), kit.T("This step has no details."))))
	}
	return kit.Table(kit.TableProps[*packagesv1.Step]{
		Label: kit.T("Steps"), Items: steps, NoSort: true, Empty: kit.T("The run has no steps."), OnOpen: open,
		Columns: []kit.Column[*packagesv1.Step]{
			{Title: kit.T("Result"), Width: 8, Text: func(s *packagesv1.Step) string { return first(stepEnd(s)) },
				Tone: func(s *packagesv1.Step) style.Tone { return second(stepEnd(s)) }},
			{Title: kit.T("Step"), Width: style.Fr(1), Text: func(s *packagesv1.Step) string { return clean(s.GetName()) }},
			{Title: kit.T("Details"), Width: style.Fr(2), Text: func(s *packagesv1.Step) string { return clean(s.GetDetail()) }},
			{Title: kit.T("At"), Width: 18, Quiet: true, Text: func(s *packagesv1.Step) string { return kit.Short(at(s.GetAt())) }},
		},
		Actions: func(s *packagesv1.Step) []kit.Action {
			return []kit.Action{{Label: kit.T("Open the log"), Key: "o", Hidden: s.GetLog() == "", Do: func() { open(s) }}}
		},
	})
}

// stepEnd describes a step's result.
func stepEnd(s *packagesv1.Step) (string, style.Tone) {
	if s.GetOk() {
		return kit.T("Done"), style.Success
	}
	return kit.T("Failed"), style.Danger
}

// logProps are the props of logPage.
type logProps struct {
	desk
	path string // Path to the log on the server's computer, from the step
}

// logPage shows a failed step's complete log.
var logPage = component.New(func(c *state.Ctx, props logProps) element.Node {
	log := kit.UseQuery(c, func(ctx context.Context) (*packagesv1.LogResponse, error) {
		return props.client().Log(ctx, &packagesv1.LogRequest{Profile: props.profile, Path: props.path})
	}, props.path, props.profile)
	return kit.Load(log, func(r *packagesv1.LogResponse) element.Node {
		return fill(kit.Quiet(clean(props.path)), output(kit.T("Log"), r.GetText()))
	})
})

// lastLog shows the most recent failed step's log.
var lastLog = component.New(func(c *state.Ctx, d desk) element.Node {
	return kit.Load(useHistory(c, d), func(h *packagesv1.HistoryResponse) element.Node {
		for _, r := range h.GetRuns() {
			steps := r.GetSteps()
			for i := len(steps) - 1; i >= 0; i-- {
				if !steps[i].GetOk() && steps[i].GetLog() != "" {
					return logPage(logProps{desk: d, path: steps[i].GetLog()})
				}
			}
		}
		return kit.Empty(kit.T("There are no logs from failed steps."))
	})
})
