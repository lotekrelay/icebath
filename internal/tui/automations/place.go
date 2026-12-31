// Package automations is the Automations place: everything the agent does without a person at the keyboard, and the record of what it did.
// Each page has files of its own. Runs shows every run, whatever started it. Schedules, Loops, Webhooks and Batches show what starts them.
package automations

import (
	"context"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// Place returns the Automations place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "automations", Title: "Automations", Letter: "a", Pages: []shell.Page{
		{
			ID: "runs", Title: "Runs", Aliases: []string{"history", "deliveries", "outbox", "results", "unattended", "background work"},
			Areas: []string{"runner"}, Count: going,
			View: func(v shell.Visit) element.Node { return runs(v) },
		},
		{
			ID: "schedules", Title: "Schedules", Aliases: []string{"cron", "scheduled jobs", "timer", "reminders", "inbox", "templates"},
			Targets: []string{"cron"}, Areas: []string{"cron", "auxiliary.monitor"},
			View: func(v shell.Visit) element.Node { return schedules(v) },
		},
		{
			ID: "loops", Title: "Loops", Aliases: []string{"heartbeat", "repeat"},
			Targets: []string{"loop", "heartbeat"}, Areas: []string{"loops"},
			View: func(v shell.Visit) element.Node { return loops(v) },
		},
		{
			ID: "webhooks", Title: "Webhooks", Aliases: []string{"events", "listener", "calls from outside"},
			Areas: []string{"webhooks", "webhook_listener"},
			View:  func(v shell.Visit) element.Node { return webhooks(v) },
		},
		{
			ID: "batches", Title: "Batches", Aliases: []string{"dataset", "training data", "trajectories", "evaluation", "fine-tuning"},
			Targets: []string{"batch", "trajectory"}, Areas: []string{"batch", "trajectories", "auxiliary.trajectory_summary"},
			View: func(v shell.Visit) element.Node { return batches(v) },
		},
	}}
}

// follow is a hook that follows the runs of the window's profile: those that go on, and those that ended lately.
func follow(c *state.Ctx) link.Data[*runnerv1.ListResponse] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*runnerv1.ListResponse), opts icebath.FollowOptions) error {
		return w.FollowUnattendedRuns(ctx, nil, emit, opts).Wait()
	})
}

// going counts the runs that go on now.
func going(c *state.Ctx) shell.Count {
	now, _ := follow(c).Value()
	return shell.Count{N: len(now.GetLive())}
}
