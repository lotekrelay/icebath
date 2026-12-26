package views

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	llamacppv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// llamacppJobs lists the local models' background jobs, running jobs first and newest first, and follows, pauses and resumes them.
var llamacppJobs = m.Component(func(c *m.Ctx, p llamacppProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	problem, setProblem := m.UseState(c, "")
	listed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*llamacppv1.JobsResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowModelJobs(ctx, &llamacppv1.JobsRequest{}, each, llamacppWatch(setProblem)).Stop
	})
	jobs := slices.Clone(listed.GetJobs())
	slices.Reverse(jobs)
	slices.SortStableFunc(jobs, func(a, b *llamacppv1.Job) int { return cmp.Compare(llamacppJobRank(a), llamacppJobRank(b)) })
	shown := ""
	if !ready {
		shown = problem
	}
	catalog := func() { p.onTab(llamacppCatalogTab) }

	return kit.Browse(kit.BrowseProps[*llamacppv1.Job]{
		Page:   p.frame(w, nav, run.Busy),
		ID:     "llamacpp-jobs",
		Items:  jobs,
		Choose: p.opening.choose,
		Empty: kit.EmptyProps{Loading: !ready && shown == "", Problem: shown, Title: w.T("No jobs"),
			About:  w.T("Downloads, engine installs, model loads and file checks run here as jobs, which you can pause and resume."),
			Action: &kit.Action{Title: w.T("Open the catalog"), Run: catalog}},
		Row: func(job *llamacppv1.Job) kit.Row {
			note := kit.OneLine(cmp.Or(job.GetPhase(), job.GetDetail()))
			if total := job.GetTotal(); total > 0 && job.GetState() == "running" {
				note = w.T("%s, %d%%", note, int(100*job.GetDone()/total))
			}
			return kit.Row{Key: job.GetId(), Title: kit.OneLine(cmp.Or(job.GetTitle(), job.GetModel(), job.GetId())), Note: note,
				Badge: llamacppStateWord(w, job.GetState()), Tone: llamacppJobTone(job), Busy: job.GetState() == "running",
				Group: llamacppJobGroup(w, job), Find: job.GetKind() + " " + job.GetModel() + " " + job.GetId()}
		},
		Detail: func(job *llamacppv1.Job) m.Node {
			nodes := []m.Node{kit.Heading(th, kit.OneLine(cmp.Or(job.GetTitle(), job.GetModel(), job.GetId())), job.GetPhase())}
			if bar := llamacppBar(job); bar != nil {
				nodes = append(nodes, bar)
			}
			if detail := kit.Quiet(th, job.GetDetail()); detail != nil {
				nodes = append(nodes, detail)
			}
			nodes = append(nodes, kit.Facts(append([]kit.Fact{{Name: w.T("Failed"), Value: job.GetError(), Tone: core.ToneError}},
				llamacppJobFacts(w, job)...)))
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(job *llamacppv1.Job) []kit.Action {
			id := job.GetId()
			toggle := kit.Action{Key: "space", Title: w.T("pause"), Quiet: true, Off: w.T("This job cannot be paused or resumed now."), Run: func() {}}
			switch {
			case job.GetState() == "running" && job.GetPausable():
				toggle = kit.Action{Key: "space", Title: w.T("pause"), Run: func() {
					run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
						answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Pause(ctx, &llamacppv1.PauseRequest{Id: id,
							RequestId: uuid.NewString()})
						llamacppSaid(app, answer.GetSaid())
						return err
					})
				}}
			case job.GetResumable():
				toggle = kit.Action{Key: "space", Title: w.T("resume"), Run: func() {
					llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
						return service.Resume(ctx, &llamacppv1.ResumeRequest{Id: id, RequestId: uuid.NewString()})
					})
				}}
			}
			return []kit.Action{
				{Key: "enter", Title: w.As("progress", "follow"), Main: true, Run: func() { llamacppShowJob(nav, job) }},
				toggle,
				{Key: "c", Title: w.T("copy ID"), Quiet: true, Run: func() {
					clip.Copy(id)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: w.T("Copied job ID to clipboard.")})
				}},
			}
		},
	})
})

// llamacppJobRank orders jobs: running jobs first, then paused jobs, then jobs that ended.
func llamacppJobRank(job *llamacppv1.Job) int {
	switch job.GetState() {
	case "running":
		return 0
	case "paused":
		return 1
	}
	return 2
}

// llamacppJobGroup returns a job's group heading.
func llamacppJobGroup(w *lang.Language, job *llamacppv1.Job) string {
	switch job.GetState() {
	case "running":
		return w.T("Running")
	case "paused":
		return w.T("Paused")
	}
	return w.T("Ended")
}
