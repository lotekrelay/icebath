package runs

import (
	"context"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Services with a dedicated view for their jobs.
const (
	ownerBatches      = "batches"
	ownerTrajectories = "trajectories"
	ownerModels       = "local-models"
)

// useJobs follows a profile's background jobs. A non-empty owner limits them to one service.
func useJobs(c *state.Ctx, profile, owner string) kit.Query[*runnerv1.JobsResponse] {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*runnerv1.JobsResponse)) *icebath.Follower {
		return env.Client.FollowJobs(ctx, &runnerv1.JobsRequest{Profile: profile, Owner: owner}, each, icebath.FollowOptions{}).Follower
	}, profile, owner)
}

// jobKey identifies a job across all services.
func jobKey(j *runnerv1.Job) string {
	return j.GetOwner() + "/" + j.GetId()
}

// jobTitle returns a job's title, or its ID when the title is empty.
func jobTitle(j *runnerv1.Job) string {
	return kit.Or(j.GetTitle(), j.GetId())
}

// jobsProps are the props of jobsTab.
type jobsProps struct {
	profile string
	owner   string // Service to filter by at first. Empty means all services.
}

// jobsTab lists the services' background jobs.
var jobsTab = component.New(func(c *state.Ctx, props jobsProps) element.Node {
	env := kit.Use(c)
	owner, setOwner := state.UseState(c, props.owner)
	jobs := useJobs(c, props.profile, owner)
	about := kit.T("Work that services do in the background, such as downloads, compression and batches.")
	if owner != "" {
		about = kit.T("Only jobs from the %s service.", ownerTitle(jobs.Value.GetJobs(), owner))
	}
	actions := []kit.Action{
		{Label: kit.T("Choose a service"), Key: "f", Run: func(ctx context.Context) error {
			answer, err := runner(env).Jobs(ctx, &runnerv1.JobsRequest{Profile: props.profile})
			if err != nil {
				return err
			}
			options := []kit.Choice{{Value: anything, Label: kit.T("All services")}}
			seen := map[string]bool{}
			for _, j := range answer.GetJobs() {
				if !seen[j.GetOwner()] {
					seen[j.GetOwner()] = true
					options = append(options, kit.Choice{Value: j.GetOwner(), Label: j.GetOwnerTitle()})
				}
			}
			env.Choose(kit.Choosing{Title: kit.T("Choose a service"), Options: options, Custom: true,
				Pick: func(_ context.Context, value string) error {
					setOwner(chosen(value))
					return nil
				}})
			return nil
		}},
		{Label: kit.T("All services"), Key: "c", Hidden: owner == "", Do: func() { setOwner("") }},
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: actions},
		kit.Load(jobs, func(r *runnerv1.JobsResponse) element.Node {
			all := r.GetJobs()
			return fit(func(roomy bool) element.Node {
				columns := []kit.Column[*runnerv1.Job]{
					stateColumn((*runnerv1.Job).GetState),
					{Title: kit.T("Job"), Width: style.Fr(3), Text: jobTitle},
					{Title: kit.T("Service"), Width: 16, Text: func(j *runnerv1.Job) string { return kit.Or(j.GetOwnerTitle(), j.GetOwner()) }},
					{Title: kit.T("Progress"), Width: 20, Text: progressWords},
				}
				if roomy {
					columns = append(columns,
						kit.Column[*runnerv1.Job]{Title: kit.T("Started"), Width: 17, Text: func(j *runnerv1.Job) string { return short(j.GetStarted()) }},
						kit.Column[*runnerv1.Job]{Title: kit.T("Details"), Width: style.Fr(3), Quiet: true, Text: func(j *runnerv1.Job) string {
							return kit.Or(j.GetError(), j.GetDetail(), j.GetPhase())
						}})
				}
				return lead(len(all), kit.Table(kit.TableProps[*runnerv1.Job]{
					Label: kit.T("Background jobs"), Items: all, Key: jobKey, Selected: firstRow(all, jobKey), Filter: len(all) > 10,
					Empty: kit.T("There are no background jobs."), Columns: columns,
					OnOpen:  func(j *runnerv1.Job) { openJob(env, props.profile, j) },
					Actions: func(j *runnerv1.Job) []kit.Action { return jobActions(env, props.profile, j, nil, nil) },
				}))
			})
		}))
})

// ownerTitle returns a service's title from its jobs, or the service's ID when the jobs do not include a title.
func ownerTitle(jobs []*runnerv1.Job, owner string) string {
	for _, j := range jobs {
		if j.GetOwner() == owner && j.GetOwnerTitle() != "" {
			return j.GetOwnerTitle()
		}
	}
	return owner
}

// openJob opens a job's page.
func openJob(env *kit.Env, profile string, j *runnerv1.Job) {
	env.Push(jobTitle(j), jobPage(jobPageProps{profile: profile, owner: j.GetOwner(), id: j.GetId(), left: func() { env.Back() }}))
}

// progressWords describes a job's progress, such as "3 of 10 rows". It returns an empty string when the job does not count anything.
func progressWords(j *runnerv1.Job) string {
	done, total := j.GetDone(), j.GetTotal()
	switch {
	case j.GetUnit() == "":
		return ""
	case j.GetUnit() == "percent":
		return kit.T("%d%%", done)
	case j.GetUnit() == "bytes" && total > 0:
		return kit.T("%s of %s", kit.Size(float64(done)), kit.Size(float64(total)))
	case j.GetUnit() == "bytes":
		return kit.Size(float64(done))
	case total > 0:
		return kit.T("%s of %s %s", kit.Number(done), kit.Number(total), j.GetUnit())
	}
	return kit.Number(done) + " " + j.GetUnit()
}

// progressBar shows a job's progress, or an indeterminate bar while a running job's total is unknown. If a job ends early, the bar stays
// at the point it reached.
func progressBar(j *runnerv1.Job) element.Node {
	total := j.GetTotal()
	if j.GetUnit() == "percent" {
		total = 100
	}
	if total <= 0 {
		if j.GetState() != "running" {
			return nil
		}
		return component.Progress(component.ProgressProps{Indeterminate: true})
	}
	return component.Progress(component.ProgressProps{
		Value: float64(min(j.GetDone(), total)), Max: float64(total), ShowPercent: true,
	})
}

// jobActions returns the actions a job allows. It calls changed after the job is stopped or resumed, and left after it is removed. Both
// can be nil.
func jobActions(env *kit.Env, profile string, j *runnerv1.Job, changed, left func()) []kit.Action {
	title := jobTitle(j)
	told := func(done string, then func()) {
		env.Notify(style.Success, title, done)
		if then != nil {
			then()
		}
	}
	stop := kit.Action{Label: kit.T("Stop"), Key: "p", Tone: style.Danger, Hidden: !j.GetStoppable(),
		Confirm: kit.T("Stop %s? Its progress so far will be lost.", title),
		Run: func(ctx context.Context) error {
			answer, err := runner(env).StopJob(ctx, &runnerv1.StopJobRequest{
				Profile: profile, Owner: j.GetOwner(), Id: j.GetId(), RequestId: uuid.NewString(),
			})
			if err == nil {
				told(answer.GetDone(), changed)
			}
			return err
		}}
	if j.GetPauses() {
		stop.Label, stop.Tone, stop.Confirm = kit.T("Pause"), style.ToneAuto, ""
	}
	resume := kit.Action{Label: kit.T("Resume"), Key: "u", Hidden: !j.GetResumable(), Run: func(ctx context.Context) error {
		answer, err := runner(env).ResumeJob(ctx, &runnerv1.ResumeJobRequest{
			Profile: profile, Owner: j.GetOwner(), Id: j.GetId(), RequestId: uuid.NewString(),
		})
		if err == nil {
			told(answer.GetDone(), changed)
		}
		return err
	}}
	question := kit.T("Remove %s from the list? Its output is kept.", title)
	if j.GetDeletes() != "" {
		question = kit.T("Remove %s? This also deletes %s.", title, j.GetDeletes())
	}
	if j.GetState() == "running" {
		question += " " + kit.T("The job is still running and will be stopped first.")
	}
	remove := kit.Action{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !j.GetRemovable(), Confirm: question,
		Run: func(ctx context.Context) error {
			answer, err := runner(env).RemoveJob(ctx, &runnerv1.RemoveJobRequest{
				Profile: profile, Owner: j.GetOwner(), Id: j.GetId(), RequestId: uuid.NewString(),
			})
			if err == nil {
				told(answer.GetDone(), left)
			}
			return err
		}}
	return []kit.Action{stop, resume, remove}
}

// ownView returns the action that opens a job in its service's dedicated view, which has more details. The action is hidden when that view
// does not exist or cannot show the job.
func ownView(env *kit.Env, profile string, j *runnerv1.Job) kit.Action {
	a := kit.Action{Key: "v"}
	switch j.GetOwner() {
	case ownerBatches:
		a.Label = kit.T("Show the batch")
		a.Do = func() {
			env.Push(jobTitle(j), batchPage(batchPageProps{profile: profile, name: j.GetId(), left: func() { env.Back() }}))
		}
	case ownerTrajectories:
		a.Label = kit.T("Show the trajectories")
		a.Do = func() { env.Open("trajectory", "show "+j.GetId()) }
		_, _, known := env.Find("trajectory", "")
		a.Hidden = !known || profile != ""
	case ownerModels:
		a.Label = kit.T("Show the local models")
		a.Do = func() { env.Open("llamacpp", "") }
		_, _, known := env.Find("llamacpp", "")
		a.Hidden = !known
	default:
		a.Hidden = true
	}
	return a
}

// jobPageProps are the props of jobPage.
type jobPageProps struct {
	profile string
	owner   string // The job's service. Empty searches all services.
	id      string
	left    func() // Called after the job is removed
}

// jobPage shows a job's live progress and all its details.
var jobPage component.FC[jobPageProps]

// jobPage is assigned in init because it links to other pages that link back to it. A plain initial value would be an initialization
// cycle.
func init() {
	jobPage = component.New(func(c *state.Ctx, props jobPageProps) element.Node {
		env := kit.Use(c)
		job := kit.UseFollow(c, func(ctx context.Context, each func(*runnerv1.Job)) *icebath.Follower {
			return env.Client.FollowJob(ctx, &runnerv1.JobRequest{Profile: props.profile, Owner: props.owner, Id: props.id}, each,
				icebath.FollowOptions{}).Follower
		}, props.profile, props.owner, props.id)
		var actions []kit.Action
		if j := job.Value; j != nil {
			// The server stops following a job once it is no longer running, so a resumed job needs a new follower.
			actions = append(jobActions(env, props.profile, j, job.Reload, props.left), ownView(env, props.profile, j))
		}
		actions = append(actions, kit.Action{Label: kit.T("Reload"), Key: "r", Do: job.Reload})
		return kit.Body(kit.BodyProps{Group: kit.T("This job"), Actions: actions},
			kit.Load(job, func(j *runnerv1.Job) element.Node {
				var own element.Node
				if len(j.GetFacts()) > 0 {
					own = kit.Section(kit.T("More details"), kit.Facts(ownFacts(j)...))
				}
				return column(
					heading(jobTitle(j), stateOf(j.GetState()), kit.Or(j.GetOwnerTitle(), j.GetOwner())),
					progressBar(j),
					scroll(component.Selectable(component.SelectableProps{}, component.Col(component.Props{Gap: 1},
						kit.Facts(jobFacts(j)...), own))),
				)
			}))
	})
}

// jobFacts returns a job's status and details.
func jobFacts(j *runnerv1.Job) []kit.Fact {
	rate := ""
	if j.GetRate() > 0 {
		rate = kit.T("%s %s per second", kit.Number(j.GetRate()), j.GetUnit())
		if j.GetUnit() == "bytes" {
			rate = kit.T("%s per second", kit.Size(j.GetRate()))
		}
	}
	left := ""
	if j.GetLeft() != nil {
		left = kit.Span(j.GetLeft().AsDuration().Round(time.Second))
	}
	deletes := ""
	if j.GetRemovable() {
		deletes = kit.Or(j.GetDeletes(), kit.T("Nothing the job created"))
	}
	return []kit.Fact{
		{Label: kit.T("Error"), Value: j.GetError(), Tone: style.Danger},
		{Label: kit.T("Step"), Value: j.GetPhase()},
		{Label: kit.T("Details"), Value: j.GetDetail()},
		{Label: kit.T("Progress"), Value: progressWords(j)},
		{Label: kit.T("Speed"), Value: rate},
		{Label: kit.T("Time left"), Value: left},
		{Label: kit.T("Started"), Value: when(j.GetStarted())},
		{Label: kit.T("Ended"), Value: when(j.GetEnded())},
		{Label: kit.T("Took"), Value: took(j.GetStarted(), j.GetEnded())},
		{Label: kit.T("Kind"), Value: words(j.GetKind())},
		{Label: kit.T("Removing it deletes"), Value: deletes},
		{Label: kit.T("ID"), Value: j.GetId()},
	}
}

// ownFacts returns the facts specific to this kind of job.
func ownFacts(j *runnerv1.Job) []kit.Fact {
	facts := make([]kit.Fact, len(j.GetFacts()))
	for i, f := range j.GetFacts() {
		facts[i] = kit.Fact{Label: kit.Or(f.GetTitle(), words(f.GetKey())), Value: factValue(f)}
	}
	return facts
}

// factValue returns a fact's value with its unit.
func factValue(f *runnerv1.Fact) string {
	if f.Number == nil {
		if f.GetValue() == "true" {
			return kit.T("Yes")
		}
		return f.GetValue()
	}
	switch n := f.GetNumber(); f.GetUnit() {
	case "bytes":
		return kit.Size(n)
	case "percent":
		return kit.T("%s%%", kit.Number(n))
	case "seconds":
		return kit.Span(time.Duration(n * float64(time.Second)).Round(time.Second))
	case "USD":
		return kit.Or(money(n), "$0")
	case "":
		return kit.Number(n)
	default:
		return kit.Number(n) + " " + f.GetUnit()
	}
}
