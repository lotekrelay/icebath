package cron

import (
	"context"

	"github.com/google/uuid"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// statusTab shows whether a scheduler is running the jobs, which scheduler it is, and any delays from provider limits.
var statusTab = component.New(func(c *state.Ctx, listed *cronv1.ListResponse) element.Node {
	env := kit.Use(c)
	status := kit.UseQuery(c, func(ctx context.Context) (*cronv1.StatusResponse, error) {
		return service(env).Status(ctx, &cronv1.StatusRequest{})
	}, progress(listed.GetJobs()...), listed.GetNotice(), listed.GetStore().GetWritable())
	tick := kit.Action{Label: kit.T("Start due runs"), Key: "t", Primary: true, Run: func(ctx context.Context) error {
		answer, err := service(env).Tick(ctx, &cronv1.TickRequest{RequestId: uuid.NewString()})
		if err == nil {
			status.Reload()
			env.Notify(style.Success, kit.N(answer.GetStarted(), "%d run started", "%d runs started", answer.GetStarted()), answer.GetSaid())
		}
		return err
	}}
	settings := kit.Action{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "cron") }}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		tick, health(env), settings, {Label: kit.T("Reload"), Key: "r", Do: status.Reload},
	}},
		kit.Load(status, func(r *cronv1.StatusResponse) element.Node {
			served := kit.Banner(style.Success, kit.T("The scheduler is checking this profile's jobs, and due runs start."))
			if !r.GetServed() {
				served = kit.Banner(style.Warning, kit.T("This profile's jobs are not being checked, so due runs do not start."))
			}
			lines := make([]element.Node, 0, len(r.GetLines()))
			for _, line := range r.GetLines() {
				if line != "" {
					lines = append(lines, component.Text(line))
				}
			}
			return scroll(served,
				delays(env, listed.GetHolds()),
				kit.Facts(statusFacts(r)...),
				kit.Section(kit.T("Report"), lines...),
			)
		}))
})

// statusFacts returns the scheduler's status, the job counts and the storage status.
func statusFacts(r *cronv1.StatusResponse) []kit.Fact {
	facts := []kit.Fact{
		{Label: kit.T("Scheduler"), Value: r.GetScheduler()},
		{Label: kit.T("Problem"), Value: r.GetSchedulerProblem(), Tone: style.Warning},
		{Label: kit.T("Enabled jobs"), Value: kit.Number(r.GetActive())},
		{Label: kit.T("Running"), Value: kit.Number(r.GetRunning())},
		{Label: kit.T("Overdue"), Value: kit.Number(r.GetOverdue()), Tone: overdueTone(r.GetOverdue())},
	}
	if next := r.GetNext(); next != nil {
		facts = append(facts, kit.Fact{Label: kit.T("Next run"), Value: kit.T("%s, %s", next.GetTitle(), when(next.GetNextRun()))})
	}
	if t := r.GetTicker(); t != nil {
		beat, tone := kit.T("%s, by process %d on %s", ago(t.GetBeat()), t.GetPid(), t.GetHost()), style.Success
		if !t.GetAlive() || !t.GetFresh() {
			tone = style.Warning
		}
		facts = append(facts, kit.Fact{Label: kit.T("Last check"), Value: beat, Tone: tone},
			kit.Fact{Label: kit.T("Last successful check"), Value: ago(t.GetGood())},
			kit.Fact{Label: kit.T("Check error"), Value: t.GetError(), Tone: style.Danger},
			kit.Fact{Label: kit.T("What to do"), Value: t.GetFix()})
	}
	if s := r.GetStore(); s != nil {
		saved, tone := kit.T("Jobs can be saved"), style.Success
		if !s.GetWritable() {
			saved, tone = kit.T("Jobs cannot be saved"), style.Danger
		}
		facts = append(facts, kit.Fact{Label: kit.T("Storage"), Value: saved, Tone: tone},
			kit.Fact{Label: kit.T("Storage error"), Value: s.GetError(), Tone: style.Danger, Hint: when(s.GetSince())},
			kit.Fact{Label: kit.T("What to do"), Value: s.GetFix()})
		if s.GetSkipped() > 0 {
			facts = append(facts, kit.Fact{Label: kit.T("Waiting runs"), Value: kit.Number(s.GetSkipped()), Tone: style.Warning})
		}
		if s.GetFree() > 0 {
			space := style.Neutral
			if s.GetLow() {
				space = style.Warning
			}
			facts = append(facts, kit.Fact{Label: kit.T("Free space"), Value: kit.Size(float64(s.GetFree())), Tone: space})
		}
	}
	return facts
}

// overdueTone returns the tone for the number of overdue jobs.
func overdueTone(n int32) style.Tone {
	if n > 0 {
		return style.Warning
	}
	return style.Neutral
}

// delays lists the provider limits that delay jobs, with an action to lift each delay.
func delays(env *kit.Env, holds []*cronv1.Hold) element.Node {
	if len(holds) == 0 {
		return nil
	}
	return kit.Section(kit.T("Delays"), kit.Table(kit.TableProps[*cronv1.Hold]{
		Label: kit.T("Delays"), Items: holds, Key: (*cronv1.Hold).GetProvider, Rows: 5,
		Columns: []kit.Column[*cronv1.Hold]{
			{Title: kit.T("Provider"), Width: style.Fr(1), Text: (*cronv1.Hold).GetProvider},
			{Title: kit.T("Why"), Width: 15, Text: func(h *cronv1.Hold) string { return failureKind(h.GetKind()) }},
			{Title: kit.T("Until"), Width: 17, Text: func(h *cronv1.Hold) string { return short(h.GetUntil()) }},
			{Title: kit.T("Jobs"), Width: 5, Align: style.End, Text: func(h *cronv1.Hold) string { return kit.Number(h.GetHeld()) }},
			{Title: kit.T("Error"), Width: style.Fr(2), Quiet: true, Text: (*cronv1.Hold).GetError},
		},
		OnOpen: func(h *cronv1.Hold) { env.Show(h.GetProvider(), kit.DetailOf(h)) },
		Actions: func(h *cronv1.Hold) []kit.Action {
			return []kit.Action{{Label: kit.T("Lift the delay"), Key: "l", Confirm: liftQuestion(h.GetProvider()),
				Run: func(ctx context.Context) error { return lift(ctx, env, h.GetProvider()) }}}
		},
	}))
}
