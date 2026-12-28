package cron

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// jobsProps are the props for jobsTab.
type jobsProps struct {
	listed *cronv1.ListResponse
	reload func()
}

// jobsTab shows the jobs table, with a warning above it for anything that keeps jobs from running.
var jobsTab = component.New(func(c *state.Ctx, props jobsProps) element.Node {
	env := kit.Use(c)
	jobs := props.listed.GetJobs()
	selected, _ := useRow(c, jobs, (*cronv1.Job).GetId)
	open := func(j *cronv1.Job) { env.Push(j.GetTitle(), jobPage(j.GetId())) }
	create := kit.Action{Label: kit.T("New job"), Key: "a", Primary: true, Do: func() {
		env.Push(kit.T("New job"), editor(editorProps{
			done: func(j *cronv1.Job) {
				env.Back()
				open(j)
			},
			cancel: func() { env.Back() },
		}))
	}}
	try := kit.Action{Label: kit.T("Try a schedule"), Key: "s", Do: func() { env.Push(kit.T("Try a schedule"), trySchedule("")) }}
	reload := kit.Action{Label: kit.T("Reload"), Key: "r", Do: props.reload}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{create, try, reload}},
		warnings(props.listed),
		component.Responsive(component.Props{Key: "jobs", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*cronv1.Job]{
				{Title: kit.T("State"), Width: 10, Text: func(j *cronv1.Job) string { return first(standing(j)) },
					Tone: func(j *cronv1.Job) style.Tone { return second(standing(j)) }},
				{Title: kit.T("Job"), Width: style.Fr(3), Text: (*cronv1.Job).GetTitle},
				{Title: kit.T("Schedule"), Width: style.Fr(2), Text: (*cronv1.Job).GetSchedule},
				{Title: kit.T("Next run"), Width: 17, Text: nextRun},
				{Title: kit.T("Last run"), Width: 12, Text: func(j *cronv1.Job) string { return first(outcome(j.GetLastStatus())) },
					Tone: func(j *cronv1.Job) style.Tone { return second(outcome(j.GetLastStatus())) }},
			}
			if size.W >= 90 {
				columns = append(columns, kit.Column[*cronv1.Job]{Title: kit.T("Delivers to"), Width: style.Fr(2), Quiet: true,
					Text: (*cronv1.Job).GetDeliverShown})
			}
			return kit.Table(kit.TableProps[*cronv1.Job]{
				Label: kit.T("Scheduled jobs"), Items: jobs, Key: (*cronv1.Job).GetId, Selected: selected, Filter: len(jobs) > 8,
				Empty:   kit.T("There are no scheduled jobs. Create a job with \"New job\", or start from a blueprint or a suggestion."),
				Columns: columns, OnOpen: open,
				Actions: func(j *cronv1.Job) []kit.Action { return jobActions(env, j, false, nil) },
			})
		}),
	)
})

// first returns the text from a pair of text and tone.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from a pair of text and tone.
func second(_ string, tone style.Tone) style.Tone { return tone }

// nextRun returns the time of a job's next run, or the time a paused job resumes.
func nextRun(j *cronv1.Job) string {
	switch {
	case j.GetState() == "paused" && j.GetResumeAt() != nil:
		return short(j.GetResumeAt())
	case j.GetState() != "scheduled":
		return "-"
	case j.GetRetryAt() != nil:
		return short(j.GetRetryAt())
	}
	return kit.Or(short(j.GetNextRun()), "-")
}

// warnings shows the problems that keep the profile's jobs from running normally.
func warnings(r *cronv1.ListResponse) element.Node {
	var all []element.Node
	add := func(tone style.Tone, said string) {
		if said != "" {
			all = append(all, kit.Banner(tone, said))
		}
	}
	add(style.Warning, r.GetNotice())
	add(style.Warning, r.GetSchedulerProblem())
	add(style.Warning, r.GetSuggestionsProblem())
	if s := r.GetStore(); s != nil && !s.GetWritable() {
		add(style.Danger, kit.T("Jobs cannot be saved, so due runs have to wait. %s %s", s.GetError(), s.GetFix()))
	}
	for _, h := range r.GetHolds() {
		add(style.Warning, kit.T("The %s limit delays jobs until %s. You can lift the delay under \"Status\".",
			h.GetProvider(), when(h.GetUntil())))
	}
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// jobActions returns the actions for a job in its current state. The jobs table shows the common actions, and a job's page sets all to
// show every action. After the job is removed, it calls leave.
func jobActions(env *kit.Env, job *cronv1.Job, all bool, leave func()) []kit.Action {
	client, id := service(env), job.GetId()
	// said shows the server's message about a change in a toast.
	said := func(r *cronv1.JobResponse, err error) error {
		if err == nil {
			env.Notify(style.Success, r.GetJob().GetTitle(), r.GetMessage())
		}
		return err
	}
	resumeAt := func(title, hint string, optional bool) func() {
		return func() {
			env.Prompt(kit.Prompt{
				Title: title, Label: kit.T("Time"), Placeholder: "3h", Hint: hint, Optional: optional, Yes: title,
				Submit: func(ctx context.Context, until string) error {
					return said(client.Resume(ctx, &cronv1.ResumeRequest{Id: id, Until: until, RequestId: uuid.NewString()}))
				},
			})
		}
	}
	times := kit.T("A duration such as 3h, a time of day such as 9am, or a date such as 2026-12-02T09:00.")
	return []kit.Action{
		{Label: kit.T("Run now"), Key: "g", Primary: all, Hidden: !can(job, "run"), Run: func(ctx context.Context) error {
			return said(client.Run(ctx, &cronv1.RunRequest{Id: id, RequestId: uuid.NewString()}))
		}},
		{Label: kit.T("Run with context"), Key: "c", Hidden: !all || !can(job, "run"), Do: func() { runWith(env, job) }},
		{Label: kit.T("Stop the run"), Key: "x", Tone: style.Danger, Hidden: !can(job, "cancel"), Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Stop the run"), Label: kit.T("Reason"), Optional: true, Yes: kit.T("Stop the run"),
				Hint: kit.T("The reason is saved in the run's history. You can leave it empty."),
				Submit: func(ctx context.Context, reason string) error {
					return said(client.Cancel(ctx, &cronv1.JobRequest{Id: id, Reason: reason}))
				},
			})
		}},
		{Label: kit.T("Edit"), Key: "e", Hidden: !can(job, "edit"), Do: func() {
			back := func() { env.Back() }
			env.Push(kit.T("Edit %s", job.GetTitle()), editor(editorProps{job: job, done: func(*cronv1.Job) { back() }, cancel: back}))
		}},
		{Label: kit.T("Pause"), Key: "p", Hidden: !can(job, "pause"), Run: func(ctx context.Context) error {
			return said(client.Pause(ctx, &cronv1.JobRequest{Id: id}))
		}},
		{Label: kit.T("Pause until"), Key: "t", Hidden: !can(job, "pause_until"), Do: func() {
			env.Ask(kit.T("Pause %s", job.GetTitle()), kit.FormProps{
				Message: &cronv1.JobRequest{Id: id}, Only: []string{"until", "reason"}, Yes: kit.T("Pause"),
				Labels: map[string]string{"until": kit.T("Until"), "reason": kit.T("Reason")},
				Hints: map[string]string{
					"until":  times + " " + kit.T("If you leave this empty, the job stays paused until you resume it."),
					"reason": kit.T("A note about why the job is paused."),
				},
				OnSubmit: func(ctx context.Context, m proto.Message) error {
					return said(client.Pause(ctx, m.(*cronv1.JobRequest)))
				},
			})
		}},
		{Label: kit.T("Resume"), Key: "p", Hidden: !can(job, "resume"), Run: func(ctx context.Context) error {
			return said(client.Resume(ctx, &cronv1.ResumeRequest{Id: id, RequestId: uuid.NewString()}))
		}},
		{Label: kit.T("Resume at"), Key: "t", Hidden: !can(job, "resume_at"), Do: resumeAt(kit.T("Resume at"), times, false)},
		{Label: kit.T("Run once more"), Key: "t", Hidden: !can(job, "rearm"),
			Do: resumeAt(kit.T("Run once more"), times+" "+kit.T("If you leave this empty, the job runs right away."), true)},
		{Label: kit.T("Open the chat"), Key: "o", Hidden: !all || !can(job, "session"), Do: func() { env.OpenSession(job.GetSession(), "") }},
		{Label: kit.T("Acknowledge the incident"), Key: "k", Hidden: !all || !can(job, "ack"),
			Run: func(ctx context.Context) error { return ack(ctx, env, job.GetIncident().GetId()) }},
		{Label: kit.T("Lift the delay"), Key: "l", Hidden: !all || !can(job, "lift"), Confirm: liftQuestion(job.GetHeldBy()),
			Run: func(ctx context.Context) error { return lift(ctx, env, job.GetHeldBy()) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !can(job, "remove"),
			Confirm: kit.T("Remove %s? This also deletes its outputs, notes and incidents, and stops any run in progress.",
				job.GetTitle()),
			Run: func(ctx context.Context) error {
				err := said(client.Remove(ctx, &cronv1.RemoveRequest{Id: id, RequestId: uuid.NewString()}))
				if err == nil && leave != nil {
					leave()
				}
				return err
			}},
	}
}

// runWith asks for extra context for a single run and whether to wait for the result, and then starts the run.
func runWith(env *kit.Env, job *cronv1.Job) {
	env.Ask(kit.T("Run %s", job.GetTitle()), kit.FormProps{
		Message: &cronv1.RunRequest{Id: job.GetId()}, Only: []string{"context", "wait"}, Lines: []string{"context"}, Yes: kit.T("Run"),
		Labels: map[string]string{"context": kit.T("Context"), "wait": kit.T("Wait for the result")},
		Hints: map[string]string{
			"context": kit.T("Extra information for this run, in addition to the prompt. It is not saved with the job."),
			"wait":    kit.T("Shows the result when the run ends. The run continues even if you close that window."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*cronv1.RunRequest)
			if !request.GetWait() {
				answer, err := service(env).Run(ctx, request)
				if err == nil {
					env.Notify(style.Success, answer.GetJob().GetTitle(), answer.GetMessage())
				}
				return err
			}
			env.Task(kit.Task{Title: kit.T("Run %s", job.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("The run is in progress"), 0, 0)
				answer, err := service(env).Run(ctx, request)
				if err != nil {
					return err
				}
				words, tone := outcome(answer.GetOutcome())
				if words != "" {
					log.Say(tone, words)
				}
				log.Line(answer.GetMessage())
				if answer.GetFailure() != "" {
					log.Say(style.Danger, answer.GetFailure())
				}
				return nil
			}})
			return nil
		},
	})
}

// ack acknowledges an incident, so that the same error is not reported again.
func ack(ctx context.Context, env *kit.Env, incident string) error {
	answer, err := service(env).Ack(ctx, &cronv1.AckRequest{Id: incident, RequestId: uuid.NewString()})
	if err == nil {
		env.Notify(style.Success, kit.T("Incident acknowledged"), answer.GetSaid())
	}
	return err
}

// liftQuestion returns the confirmation question for lifting a provider's delay.
func liftQuestion(provider string) string {
	return kit.T("Let jobs use %s again before its limit ends? They will fail again if the limit still applies.", provider)
}

// lift ends the delay that a provider's limit causes for jobs.
func lift(ctx context.Context, env *kit.Env, provider string) error {
	answer, err := service(env).Lift(ctx, &cronv1.LiftRequest{Provider: provider, RequestId: uuid.NewString()})
	if err == nil {
		env.Notify(style.Success, kit.T("Delay lifted"), answer.GetSaid())
	}
	return err
}
