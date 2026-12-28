package storage

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// compressions is the service that runs compressions as background jobs.
const compressions = "trajectories"

// runner returns the client for the server's background jobs.
func runner(env *kit.Env) runnerv1connect.RunnerServiceClient {
	return runnerv1connect.NewRunnerServiceClient(env.Conn())
}

// running returns how many jobs are running.
func running(jobs []*runnerv1.Job) int {
	n := 0
	for _, j := range jobs {
		if j.GetState() == "running" {
			n++
		}
	}
	return n
}

// finished returns how many jobs have ended.
func finished(jobs []*runnerv1.Job) int {
	return len(jobs) - running(jobs)
}

// jobState returns the label and the tone for a job state.
func jobState(name string) (string, style.Tone) {
	switch name {
	case "running":
		return kit.T("Running"), style.Primary
	case "paused", "stopped":
		return kit.T("Stopped"), style.Warning
	case "done":
		return kit.T("Done"), style.Success
	case "failed":
		return kit.T("Failed"), style.Danger
	case "cut":
		return kit.T("Cut off"), style.Danger
	}
	return kit.Humanize(name), style.Neutral
}

// openJob opens the page for the compression with the given ID or ID prefix.
func (t *training) openJob(env *kit.Env, named string) {
	env.Go(kit.T("Open the compression"), func(ctx context.Context) error {
		listed, err := runner(env).Jobs(ctx, &runnerv1.JobsRequest{Profile: t.profile, Owner: compressions})
		if err != nil {
			return err
		}
		var found []*runnerv1.Job
		for _, j := range listed.GetJobs() {
			if j.GetId() == named {
				found = []*runnerv1.Job{j}
				break
			}
			if strings.HasPrefix(j.GetId(), named) {
				found = append(found, j)
			}
		}
		if len(found) != 1 {
			return errors.New(kit.T("There is no compression with the ID \"%s\".", named))
		}
		t.job.Set(found[0].GetId())
		env.Push(kit.T("Compression"), jobPage(jobPageProps{t: t, id: found[0].GetId()}))
		return nil
	})
}

// jobActions returns a compression's actions. They call leave after removing it and moved after any other change.
func (t *training) jobActions(env *kit.Env, j *runnerv1.Job, moved, leave func()) []kit.Action {
	id := j.GetId()
	after := func(title, said string, err error, then func()) error {
		if err != nil {
			return err
		}
		env.Notify(style.Success, title, said)
		if then != nil {
			then()
		}
		return nil
	}
	lose := kit.T("Remove this compression from the list? The files it wrote are kept.")
	if j.GetDeletes() != "" {
		lose = kit.T("Remove this compression? This also deletes %s.", j.GetDeletes())
	}
	if j.GetState() == "running" {
		lose += " " + kit.T("It will be stopped first.")
	}
	return []kit.Action{
		{Label: kit.T("Stop"), Key: "x", Tone: style.Danger, Hidden: !j.GetStoppable(),
			Confirm: kit.T("Stop this compression? Finished trajectories are kept, and you can continue it later."),
			Run: func(ctx context.Context) error {
				answer, err := runner(env).StopJob(ctx, &runnerv1.StopJobRequest{Profile: t.profile, Owner: compressions, Id: id, RequestId: uuid.NewString()})
				return after(kit.T("Stop"), answer.GetDone(), err, moved)
			}},
		{Label: kit.T("Continue"), Key: "g", Primary: true, Hidden: !j.GetResumable(), Run: func(ctx context.Context) error {
			answer, err := runner(env).ResumeJob(ctx, &runnerv1.ResumeJobRequest{Profile: t.profile, Owner: compressions, Id: id, RequestId: uuid.NewString()})
			return after(kit.T("Continue"), answer.GetDone(), err, moved)
		}},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !j.GetRemovable(), Confirm: lose, Run: func(ctx context.Context) error {
			answer, err := runner(env).RemoveJob(ctx, &runnerv1.RemoveJobRequest{Profile: t.profile, Owner: compressions, Id: id, RequestId: uuid.NewString()})
			return after(kit.T("Remove"), answer.GetDone(), err, leave)
		}},
	}
}

// jobsProps are the props of compressionsPart.
type jobsProps struct {
	t    *training
	jobs kit.Query[*runnerv1.JobsResponse]
}

// compressionsPart is a table with live progress for each compression.
var compressionsPart = component.New(func(c *state.Ctx, props jobsProps) element.Node {
	env, t := kit.Use(c), props.t
	all := props.jobs.Value.GetJobs()
	selected := rowsOf(c, t.job, all, (*runnerv1.Job).GetId)
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("A compression shortens long trajectories: a helper model replaces the middle with a summary."),
		Actions: []kit.Action{{Label: kit.T("New compression"), Key: "n", Primary: len(all) == 0, Do: func() {
			t.askCompress(env, &trajectoriesv1.CompressOptions{})
		}}},
	},
		kit.Load(props.jobs, func(r *runnerv1.JobsResponse) element.Node {
			return focused(kit.Table(kit.TableProps[*runnerv1.Job]{
				Label: kit.T("Compressions"), Items: all, Key: (*runnerv1.Job).GetId, Selected: selected, NoSort: true,
				Empty: kit.T("There are no compressions."),
				Columns: []kit.Column[*runnerv1.Job]{
					{Title: kit.T("State"), Width: 10, Text: func(j *runnerv1.Job) string {
						said, _ := jobState(j.GetState())
						return said
					}, Tone: func(j *runnerv1.Job) style.Tone {
						_, tone := jobState(j.GetState())
						return tone
					}},
					{Title: kit.T("Job"), Width: style.Fr(2), Text: (*runnerv1.Job).GetTitle},
					{Title: kit.T("Progress"), Width: 14, Align: style.End, Text: progressOf},
					{Title: kit.T("Started"), Width: 18, Text: func(j *runnerv1.Job) string { return kit.Short(at(j.GetStarted())) }},
					{Title: kit.T("Activity"), Width: style.Fr(2), Quiet: true, Text: func(j *runnerv1.Job) string {
						return line(kit.Or(j.GetError(), sum(j.GetPhase(), j.GetDetail())))
					}},
				},
				OnOpen:  func(j *runnerv1.Job) { env.Push(kit.T("Compression"), jobPage(jobPageProps{t: t, id: j.GetId()})) },
				Actions: func(j *runnerv1.Job) []kit.Action { return t.jobActions(env, j, nil, nil) },
			}))
		}),
	)
})

// progressOf returns a job's progress as text.
func progressOf(j *runnerv1.Job) string {
	if j.GetTotal() == 0 {
		return "-"
	}
	return kit.T("%s of %s", kit.Number(j.GetDone()), kit.Number(j.GetTotal()))
}

// jobPageProps are the props of jobPage.
type jobPageProps struct {
	t  *training
	id string
}

// jobPage shows a compression's live progress, and its savings when it is done.
func jobPage(props jobPageProps) *element.Element {
	return element.New(renderJob, props)
}

func renderJob(c *state.Ctx, props jobPageProps) element.Node {
	env, t := kit.Use(c), props.t
	// The query returns the full job right away. The follower then reports progress until the job ends.
	first := kit.UseQuery(c, func(ctx context.Context) (*trajectoriesv1.JobResponse, error) {
		return trajectories(env).Job(ctx, &trajectoriesv1.JobRequest{Profile: t.profile, Id: props.id})
	}, props.id)
	live := kit.UseFollow(c, func(ctx context.Context, each func(*runnerv1.Job)) *icebath.Follower {
		return env.Client.FollowJob(ctx, &runnerv1.JobRequest{Profile: t.profile, Owner: compressions, Id: props.id}, each, icebath.FollowOptions{}).Follower
	}, props.id)
	job := first.Value.GetJob()
	if followed, ok := icebath.CompressionOf(live.Value); ok {
		job = followed
	}
	var actions []kit.Action
	if live.Loaded {
		again := func() {
			first.Reload()
			live.Reload()
		}
		actions = append(t.jobActions(env, live.Value, again, func() { env.Back() }),
			kit.Action{Label: kit.T("Copy the output path"), Key: "y", Hidden: job.GetOutput() == "", Do: func() { env.Copy(job.GetOutput()) }},
			kit.Action{Label: kit.T("Reload"), Key: "r", Do: again})
	}
	var above element.Node
	if live.Err != nil && first.Err == nil {
		above = kit.Banner(style.Warning, kit.Said(live.Err))
	}
	return kit.Body(kit.BodyProps{Actions: actions}, above,
		kit.Load(first, func(*trajectoriesv1.JobResponse) element.Node { return compression(job, live.Value) }))
}

// compression shows a compression's progress, options and savings.
func compression(j *trajectoriesv1.Job, task *runnerv1.Job) element.Node {
	said, tone := jobState(j.GetState())
	var bar element.Node
	if j.GetTotal() > 0 {
		bar = component.Progress(component.ProgressProps{
			Props: component.Props{Label: kit.T("Trajectories")}, Value: float64(j.GetDone()), Max: float64(j.GetTotal()), ShowPercent: true,
		})
	}
	left := ""
	if task.GetLeft() != nil && j.GetState() == "running" {
		left = kit.Span(task.GetLeft().AsDuration().Round(time.Second))
	}
	elsewhere := ""
	if j.GetState() == "running" && !j.GetHere() {
		elsewhere = kit.T("Another icebath program on the server's computer is running it, so you can only stop it there.")
	}
	dry := ""
	if j.GetOptions().GetDry() {
		dry = kit.T("Count only. No summaries or files are written.")
	}
	o := j.GetOptions()
	number := func(n int32) string {
		if n == 0 {
			return ""
		}
		return kit.Number(n)
	}
	sample := ""
	if o.GetSample() > 0 {
		sample = kit.T("%s%% of the trajectories, with seed %d", strconv.FormatFloat(o.GetSample(), 'g', -1, 64), o.GetSeed())
	}
	problem := kit.Or(j.GetReason(), task.GetError())
	return scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("State"), Value: said, Tone: tone},
			kit.Fact{Label: kit.T("Reason"), Value: problem, Tone: tone},
			kit.Fact{Label: kit.T("Runs elsewhere"), Value: elsewhere, Tone: style.Warning},
			kit.Fact{Label: kit.T("Kind"), Value: dry},
			kit.Fact{Label: kit.T("Started"), Value: moment(j.GetStarted())},
			kit.Fact{Label: kit.T("Ended"), Value: moment(j.GetEnded())},
			kit.Fact{Label: kit.T("Time left"), Value: left},
		),
		bar,
		kit.Facts(
			kit.Fact{Label: kit.T("Done"), Value: kit.T("%d of %d", j.GetDone(), j.GetTotal())},
			kit.Fact{Label: kit.T("Shortened"), Value: number(j.GetCompressed())},
			kit.Fact{Label: kit.T("Already short enough"), Value: number(j.GetSkipped())},
			kit.Fact{Label: kit.T("Failed"), Value: number(j.GetFailed()), Tone: style.Danger},
			kit.Fact{Label: kit.T("Timed out"), Value: number(j.GetTimeouts()), Tone: style.Warning},
			kit.Fact{Label: kit.T("In progress"), Value: number(j.GetInFlight())},
			kit.Fact{Label: kit.T("Summaries requested"), Value: number(j.GetSummaries())},
		),
		saved(j.GetMetrics()),
		kit.Section(kit.T("Start options"), kit.Facts(
			kit.Fact{Label: kit.T("From"), Value: o.GetInput()},
			kit.Fact{Label: kit.T("To"), Value: kit.Or(j.GetOutput(), o.GetOutput())},
			kit.Fact{Label: kit.T("Metrics"), Value: j.GetMetricsFile()},
			kit.Fact{Label: kit.T("Tokenizer"), Value: o.GetTokenizer()},
			kit.Fact{Label: kit.T("Maximum tokens"), Value: number(o.GetTarget())},
			kit.Fact{Label: kit.T("Summary tokens"), Value: number(o.GetSummary())},
			kit.Fact{Label: kit.T("Model"), Value: o.GetModel()},
			kit.Fact{Label: kit.T("Sample"), Value: sample},
			kit.Fact{Label: kit.T("ID"), Value: j.GetId()},
		)),
	)
}

// saved shows a compression's savings. It returns nil until the compression is done.
func saved(m *trajectoriesv1.Metrics) element.Node {
	if m == nil {
		return nil
	}
	change := func(before, after, less int64) string {
		return kit.T("%s before, %s after, %s fewer", kit.Number(before), kit.Number(after), kit.Number(less))
	}
	return kit.Section(kit.T("Savings"), kit.Facts(
		kit.Fact{Label: kit.T("Tokens"), Value: change(m.GetTokensBefore(), m.GetTokensAfter(), m.GetTokensSaved())},
		kit.Fact{Label: kit.T("Turns"), Value: change(m.GetTurnsBefore(), m.GetTurnsAfter(), m.GetTurnsRemoved())},
		kit.Fact{Label: kit.T("Still too long"), Value: count(int64(m.GetOverLimit()))},
		kit.Fact{Label: kit.T("Summaries"), Value: kit.T("%d requested, %d failed", m.GetSummaries(), m.GetSummaryErrors())},
		kit.Fact{Label: kit.T("Duration"), Value: kit.Span(time.Duration(m.GetDurationSeconds() * float64(time.Second)).Round(time.Second))},
	),
		kit.Detail(kit.DetailProps{Message: m, Skip: []string{
			"tokens_before", "tokens_after", "tokens_saved", "turns_before", "turns_after", "turns_removed", "over_limit", "summaries",
			"summary_errors", "duration_seconds",
		}}))
}
