package localmodels

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// jobsTab lists the background jobs for local models.
var jobsTab = component.New(func(c *state.Ctx, at pick) element.Node {
	env := kit.Use(c)
	d := desk{env}
	request := &runnerv1.JobsRequest{Owner: jobOwner}
	jobs := useLive(c, kit.T("Reload"),
		func(ctx context.Context, each func(*runnerv1.JobsResponse)) *icebath.Follower {
			return env.Client.FollowJobs(ctx, request, each, icebath.FollowOptions{}).Follower
		},
		func(ctx context.Context) (*runnerv1.JobsResponse, error) { return d.runner().Jobs(ctx, request) })
	selected := useRow(c, at, jobs.Value.GetJobs(), (*runnerv1.Job).GetId, (*runnerv1.Job).GetId)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{jobs.again}},
		kit.Load(jobs.Query, func(r *runnerv1.JobsResponse) element.Node {
			return kit.Table(kit.TableProps[*runnerv1.Job]{
				Label: kit.T("Jobs"), Items: r.GetJobs(), Key: (*runnerv1.Job).GetId, Selected: selected,
				Empty: kit.T("There are no jobs. Downloads, installs, loads and checks of local models appear here and stay for an hour after they end."),
				Columns: []kit.Column[*runnerv1.Job]{
					{Title: kit.T("State"), Width: 10, Text: func(j *runnerv1.Job) string { return first(jobState(j.GetState())) },
						Tone: func(j *runnerv1.Job) style.Tone { return second(jobState(j.GetState())) }},
					{Title: kit.T("Job"), Width: style.Fr(2), Text: jobTitle},
					{Title: kit.T("Done"), Width: 6, Align: style.End, Text: jobPercent},
					{Title: kit.T("Step"), Width: style.Fr(2), Quiet: true, Text: func(j *runnerv1.Job) string {
						return kit.Or(j.GetError(), j.GetPhase(), j.GetDetail())
					}},
					{Title: kit.T("Started"), Width: 16, Quiet: true, Text: func(j *runnerv1.Job) string { return kit.Short(j.GetStarted().AsTime()) }},
				},
				OnOpen:  func(j *runnerv1.Job) { env.Push(jobTitle(j), jobPage(j.GetId())) },
				Actions: func(j *runnerv1.Job) []kit.Action { return d.jobActions(j, nil, nil) },
			})
		}))
})

// jobActions returns the actions for a job in its current state. They call resumed after the job resumes and removed after the job is
// removed. Both are optional.
func (d desk) jobActions(j *runnerv1.Job, resumed, removed func()) []kit.Action {
	id := j.GetId()
	stop, resume := kit.T("Stop"), kit.T("Try again")
	if j.GetPauses() {
		stop = kit.T("Pause")
	}
	if j.GetState() == "paused" {
		resume = kit.T("Resume")
	}
	// Removing a job needs a confirmation if it stops the job or deletes something.
	ask := ""
	if j.GetState() == "running" {
		ask = kit.T("Remove this job? It is still running, so it is stopped first.")
	}
	if j.GetDeletes() != "" {
		ask = sentences(kit.Or(ask, kit.T("Remove this job?")), kit.T("This also deletes %s.", j.GetDeletes()))
	}
	then := func(fn func(), title, said string, err error) error {
		if err != nil {
			return err
		}
		d.env.Notify(good, title, said)
		if fn != nil {
			fn()
		}
		return nil
	}
	return []kit.Action{
		{Label: stop, Key: "p", Hidden: !j.GetStoppable(), Run: func(ctx context.Context) error {
			answer, err := d.runner().StopJob(ctx, &runnerv1.StopJobRequest{Owner: jobOwner, Id: id, RequestId: requestID()})
			return then(nil, stop, answer.GetDone(), err)
		}},
		{Label: resume, Key: "p", Primary: true, Hidden: !j.GetResumable(), Run: func(ctx context.Context) error {
			answer, err := d.runner().ResumeJob(ctx, &runnerv1.ResumeJobRequest{Owner: jobOwner, Id: id, RequestId: requestID()})
			return then(resumed, resume, answer.GetDone(), err)
		}},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !j.GetRemovable(), Confirm: ask, Run: func(ctx context.Context) error {
			answer, err := d.runner().RemoveJob(ctx, &runnerv1.RemoveJobRequest{Owner: jobOwner, Id: id, RequestId: requestID()})
			return then(removed, kit.T("Job removed"), answer.GetDone(), err)
		}},
	}
}

// jobLine shows a running job in two lines above its progress bar. A click opens the job's page.
var jobLine = component.New(func(c *state.Ctx, j *runnerv1.Job) element.Node {
	env := kit.Use(c)
	return component.Col(component.Props{
		Role: "button", Label: jobTitle(j), Focusable: true, FlexShrink: style.Off,
		Listeners: kit.OnClick(func() { env.Push(jobTitle(j), jobPage(j.GetId())) }),
	}, component.Text(jobTitle(j)), kit.Quiet(list(j.GetPhase(), jobAmount(j))), progress(j))
})

// progress is a running job's progress bar. It is indeterminate when the job does not report an amount, and nil when the job is not
// running.
func progress(j *runnerv1.Job) element.Node {
	if j.GetState() != "running" {
		return nil
	}
	share := jobShare(j)
	return component.Progress(component.ProgressProps{
		Value: max(share, 0), Indeterminate: share < 0, ShowPercent: share >= 0,
	})
}

// jobPage is a job's page. It follows the job until it stops running and logs each step.
func jobPage(id string) *element.Element {
	return element.New(renderJobPage, id)
}

func renderJobPage(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	d := desk{env}
	round, setRound := state.UseState(c, 0)
	steps := state.UseMemo(c, kit.NewLog, state.OnMount)
	followed := kit.UseFollow(c, func(ctx context.Context, each func(*runnerv1.Job)) *icebath.Follower {
		last := ""
		return env.Client.FollowJob(ctx, &runnerv1.JobRequest{Owner: jobOwner, Id: id}, func(j *runnerv1.Job) {
			if step := j.GetState() + "\x00" + j.GetPhase() + "\x00" + j.GetDetail(); step != last {
				last = step
				tell(steps, j)
			}
			each(j)
		}, icebath.FollowOptions{}).Follower
	}, id, round)
	return kit.Load(followed, func(j *runnerv1.Job) element.Node {
		words, tone := jobState(j.GetState())
		var failed element.Node
		if j.GetError() != "" {
			// If an install tried several engines, the error describes every failure and can be longer than the page.
			failed = component.ScrollView(component.ScrollViewProps{Props: component.Props{
				Style: style.Style{MaxHeight: 6, FlexShrink: style.Off},
			}}, kit.Banner(style.Danger, j.GetError()))
		}
		facts := []kit.Fact{{Label: kit.T("Step"), Value: list(j.GetPhase(), jobAmount(j))}, {Label: kit.T("Details"), Value: j.GetDetail()}}
		var model kit.Action
		if record, ok := icebath.ModelJobOf(j); ok && record.GetModel() != "" {
			name := record.GetModel()
			facts = append(facts, kit.Fact{Label: kit.T("Model"), Value: name})
			model = kit.Action{Label: kit.T("Show the model"), Key: "o", Do: func() { d.showModel(name) }}
		}
		for _, f := range j.GetFacts() {
			if f.GetKey() != "model" {
				facts = append(facts, kit.Fact{Label: f.GetTitle(), Value: f.GetValue()})
			}
		}
		facts = append(facts, kit.Fact{Label: kit.T("Started"), Value: moment(j.GetStarted().AsTime())})
		if j.GetEnded() != nil {
			facts = append(facts, kit.Fact{Label: kit.T("Ended"), Value: moment(j.GetEnded().AsTime())})
		}
		model.Hidden = model.Do == nil
		actions := append(d.jobActions(j, func() { setRound(round + 1) }, func() { env.Back() }), model,
			kit.Action{Label: kit.T("Reload"), Key: "r", Hidden: j.GetState() == "running", Do: followed.Reload})
		return page(jobTitle(j), words, tone, "", actions,
			failed, kit.Facts(facts...), progress(j), kit.LogView(kit.LogProps{Log: steps}))
	})
}

// tell adds a job's current step to its page's log.
func tell(log *kit.Log, j *runnerv1.Job) {
	words, tone := jobState(j.GetState())
	if j.GetState() == "running" {
		tone = style.ToneAuto
	}
	if j.GetError() != "" {
		log.Say(tone, words)
		return
	}
	log.Say(tone, kit.Or(j.GetPhase(), words))
	if j.GetDetail() != "" {
		log.Quiet("  " + j.GetDetail())
	}
}

// showModel opens the page for a job's model. A name with a slash is a repository, and any other name is a model on disk.
func (d desk) showModel(name string) {
	if strings.Contains(name, "/") {
		d.env.Push(name, repoPage(name))
		return
	}
	d.env.Push(name, modelPage(name))
}
