// Package jobs shows the background jobs of the server's services, such as downloads, compressions and batches, and steers them. A job is
// a runner.v1.Job, which its service runs on its own and which goes on without the window.
//
// # Follow
//
//   - [Follow] is a hook for the jobs of one service, or of every service.
//   - [One] is a hook for a single job until it ends, with every step it went through on the way ([Story]).
//
// # Steer
//
// [Use] is a hook for the [Controls] of a job. Controls.Commands returns what the job takes as it stands: stopping or pausing it, going on
// with it, removing it. What loses work or deletes something asks first and names it.
//
// # Show
//
//   - [Panel] is a whole pane: the jobs of a service in a list, with the job, its controls and its facts beside it.
//   - [Card] is one job on another page: its progress, its steps and its controls, live until it ends.
//   - [Row], [Bar] and [Detail] are the parts, for a page with a list of its own. [Mark] and [Word] say how a job stands.
//
// An action that starts a job answers with it. Keep its [Ref] and show the job where the person started it:
//
//	started, begin := state.UseState(c, jobs.Ref{})
//	download := link.Do(c, link.Act[string]{Name: "Download", Call: func(ctx context.Context, conn link.Conn, model string) (link.Outcome, error) {
//		answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Download(ctx, &llamacppv1.DownloadRequest{...})
//		begin(jobs.Of(answer.GetJob()))
//		return link.Outcome{}, err
//	}})
//	...
//	jobs.Card(started) // Draws nothing for the zero Ref.
package jobs

import (
	"context"
	"crypto/rand"
	"slices"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Ref names a job. The zero Ref names none.
type Ref struct {
	Owner string // The service that runs it (Job.owner).
	ID    string
}

// Of returns the name of a job, the zero Ref for nil.
func Of(job *runnerv1.Job) Ref { return Ref{job.GetOwner(), job.GetId()} }

// Running reports whether a job has not ended.
func Running(job *runnerv1.Job) bool { return job.GetState() == "running" }

// Follow is a hook that follows the jobs of the service owner, or of every service when owner is empty, the newest first.
func Follow(c *state.Ctx, owner string) link.Data[[]*runnerv1.Job] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func([]*runnerv1.Job), opts icebath.FollowOptions) error {
		return w.FollowJobs(ctx, &runnerv1.JobsRequest{Owner: owner}, func(all *runnerv1.JobsResponse) { emit(all.GetJobs()) }, opts).Wait()
	}, owner)
}

// Story is a job as it stands, with the steps it went through since the follow began.
type Story struct {
	Job   *runnerv1.Job
	Steps []string // Each phase once, in order. The last one is the current one.
}

// One is a hook that follows the job ref until it ends. The data is then [link.Ended] without an error, and keeps the job as it ended.
func One(c *state.Ctx, ref Ref) link.Data[Story] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(Story), opts icebath.FollowOptions) error {
		var steps []string
		return w.FollowJob(ctx, &runnerv1.JobRequest{Owner: ref.Owner, Id: ref.ID}, func(job *runnerv1.Job) {
			if phase := job.GetPhase(); phase != "" && (len(steps) == 0 || steps[len(steps)-1] != phase) {
				steps = append(slices.Clip(steps), phase)
			}
			emit(Story{Job: job, Steps: steps})
		}, opts).Wait()
	}, ref)
}

// target is what a control acts on, with what its question says.
type target struct {
	Ref
	title, deletes string
	running, loses bool
}

func targetOf(job *runnerv1.Job) target {
	return target{Ref: Of(job), title: job.GetTitle(), deletes: job.GetDeletes(), running: Running(job), loses: !job.GetPauses()}
}

// Controls steer jobs. The outcome of each is a notice in the server's words.
type Controls struct {
	stop, resume, remove link.Doing[target, struct{}]
}

// Use is a hook that gives a component the controls of jobs.
func Use(c *state.Ctx) Controls {
	return Controls{
		stop: link.Do(c, link.Act[target]{Name: "Stop the job",
			Ask: func(t target) *link.Question {
				if !t.loses {
					return nil
				}
				return &link.Question{Title: "Stop " + t.title + "?", Text: "This job does not keep what it did so far.", Yes: "Stop it", Danger: true}
			},
			Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
				done, err := runnerv1connect.NewRunnerServiceClient(conn).StopJob(ctx, &runnerv1.StopJobRequest{Owner: t.Owner, Id: t.ID, RequestId: rand.Text()})
				return link.Did(done.GetDone()), err
			}}),
		resume: link.Do(c, link.Act[target]{Name: "Resume the job", Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
			done, err := runnerv1connect.NewRunnerServiceClient(conn).ResumeJob(ctx, &runnerv1.ResumeJobRequest{Owner: t.Owner, Id: t.ID, RequestId: rand.Text()})
			return link.Did(done.GetDone()), err
		}}),
		remove: link.Do(c, link.Act[target]{Name: "Remove the job",
			Ask: func(t target) *link.Question {
				q := link.Question{Title: "Remove " + t.title + "?", Yes: "Remove it", Danger: true}
				switch {
				case t.deletes != "" && t.running:
					q.Text = "The job is running and stops first. Removing it also deletes " + t.deletes + "."
				case t.deletes != "":
					q.Text = "Removing it also deletes " + t.deletes + "."
				case t.running:
					q.Text = "The job is running and stops first. What it made stays."
				default:
					return nil
				}
				return &q
			},
			Call: func(ctx context.Context, conn link.Conn, t target) (link.Outcome, error) {
				done, err := runnerv1connect.NewRunnerServiceClient(conn).RemoveJob(ctx, &runnerv1.RemoveJobRequest{Owner: t.Owner, Id: t.ID, RequestId: rand.Text()})
				return link.Did(done.GetDone()), err
			}}),
	}
}

// Commands returns what a job takes as it stands, each with its key: x stops or pauses it, u resumes it and d removes it. A job takes
// none while another icebath runs it.
func (k Controls) Commands(job *runnerv1.Job) []ui.Command {
	var all []ui.Command
	t := targetOf(job)
	if job.GetStoppable() {
		label := "Stop"
		if job.GetPauses() {
			label = "Pause"
		}
		all = append(all, ui.Do(label, "x", k.stop, t))
	}
	if job.GetResumable() {
		all = append(all, ui.Do("Resume", "u", k.resume, t))
	}
	if job.GetRemovable() {
		all = append(all, ui.Do("Remove", "d", k.remove, t))
	}
	return all
}
