package setup

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

type localProps struct {
	done func(model string)
	back func()
}

// localModel runs a model on the server's computer: it lists what the computer can run, and has the server install the engine, download the
// model, start it and make it the default, which is one job.
var localModel = component.New(func(c *state.Ctx, p localProps) element.Node {
	profile := signin.Within(c)
	words := link.Words(c)
	list := state.UseRef(c, component.ListHandle{})
	job, follow := state.UseState[*runnerv1.Job](c, nil)
	refused, refuse := state.UseState[*llamacppv1.Fit](c, nil)
	catalog := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*llamacppv1.CatalogResponse), opts icebath.FollowOptions) error {
		return w.FollowModelCatalog(ctx, &llamacppv1.CatalogRequest{Profile: profile}, emit, opts).Wait()
	}, profile)
	use := link.Do(c, link.Act[string]{Name: "Run the model", Inline: true, Call: func(ctx context.Context, conn link.Conn, model string) (link.Outcome, error) {
		started, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Use(ctx, &llamacppv1.ModelRequest{Profile: profile, Model: model})
		if err == nil {
			follow(started.GetJob())
		}
		return link.Outcome{}, err
	}})
	if job != nil {
		return jobView(jobProps{job: job, done: p.done, back: func() { follow(nil) }})
	}
	back := ui.Buttons(false, ui.Can("Back", "", p.back))
	reading := component.Col(component.Props{Gap: 1}, ui.Status(ui.Working, "Reading which models this computer can run. The first time takes a few minutes."), back)
	return signin.SteadyAfter("catalog", catalog, reading, func(all *llamacppv1.CatalogResponse) element.Node {
		fits := Fitting(all.GetFits())
		if len(fits) == 0 {
			return component.Col(component.Props{Gap: 1}, ui.Status(ui.Attention, "The server knows no model to run here yet."), signin.Buttons(false, ui.Can("Back", "", p.back)))
		}
		var why element.Node
		if refused != nil {
			why = ui.Status(ui.Attention, refused.GetName()+" does not fit. "+refused.GetWhy())
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), ui.Quiet("The server installs what runs the model, downloads it and starts it.", ui.Prose), why, ui.Outcome(use),
			signin.ArrivingList(list, component.ListProps[*llamacppv1.Fit]{Collection: component.Collection[*llamacppv1.Fit]{
				Props: component.Props{Label: "Models for this computer", FlexGrow: 1, MinHeight: 4}, Ref: list, Items: fits, Selected: state.Default(fits[0].GetId()), ItemKey: (*llamacppv1.Fit).GetId, ItemText: (*llamacppv1.Fit).GetName,
				Filter: component.Filter{Show: true, Placeholder: "Press / to search"},
				OnActivate: func(e component.Entry[*llamacppv1.Fit]) {
					if !e.Item.GetFits() {
						refuse(e.Item)
						return
					}
					use.Run(cmp.Or(e.Item.GetDownloaded(), e.Item.GetId()))
				}},
				Render: func(e component.Entry[*llamacppv1.Fit]) element.Node {
					row := FitRow(words, e.Item)
					return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(row.State), component.Text(row.Name, ui.Line, style.Style{Width: style.Clamp(20, style.Pct(40), 40), FlexShrink: style.Off}),
						ui.Quiet(row.About, ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}), ui.Quiet(row.Status, ui.Line, style.Style{FlexShrink: style.Off}))
				}}), back)
	})
})

// Fitting puts the model the server recommends first, then those that fit, then those that do not.
func Fitting(all []*llamacppv1.Fit) []*llamacppv1.Fit {
	rank := func(f *llamacppv1.Fit) int {
		switch {
		case f.GetRecommended():
			return 0
		case f.GetFits():
			return 1
		}
		return 2
	}
	sorted := slices.Clone(all)
	slices.SortStableFunc(sorted, func(a, b *llamacppv1.Fit) int { return cmp.Compare(rank(a), rank(b)) })
	return sorted
}

// FitRow says on one line whether a model fits this computer, how large it is and how fast it would be.
func FitRow(words *lang.Language, f *llamacppv1.Fit) ui.Row {
	about := []string{words.Size(float64(f.GetSize()))}
	if f.GetFits() {
		if f.GetWindow() > 0 {
			about = append(about, Count(int64(f.GetWindow()))+" context")
		}
		if f.GetSpeed() > 0 {
			about = append(about, fmt.Sprintf("about %.0f tokens a second", f.GetSpeed()))
		}
	}
	row := ui.Row{State: ui.Good, Name: f.GetName(), About: strings.Join(about, ", "), Status: "fits"}
	switch {
	case f.GetDownloaded() != "":
		row.Status = "downloaded"
	case !f.GetFits():
		row.State, row.Status = ui.Failed, "will not fit"
	case f.GetRecommended():
		row.Status = "recommended"
	case f.GetSpilled():
		row.State, row.Status = ui.Attention, "fits, but slowly"
	}
	return row
}

type jobProps struct {
	job  *runnerv1.Job
	done func(model string)
	back func()
}

// jobView follows a background job that ends in a model to use.
var jobView = component.New(func(c *state.Ctx, p jobProps) element.Node {
	profile := signin.Within(c)
	words := link.Words(c)
	now := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*runnerv1.Job), opts icebath.FollowOptions) error {
		return w.FollowJob(ctx, &runnerv1.JobRequest{Profile: profile, Owner: p.job.GetOwner(), Id: p.job.GetId()}, emit, opts).Wait()
	}, profile, p.job.GetId())
	job, has := now.Value()
	if !has {
		job = p.job
	}
	stop := UseStopJob(c)
	resume := UseResumeJob(c)
	state.UseEffect(c, func() state.Cleanup {
		if job.GetState() == "done" {
			name := job.GetTitle()
			if m, ok := icebath.ModelJobOf(job); ok && m.GetModel() != "" {
				name = m.GetModel()
			}
			p.done(name)
		}
		return nil
	}, state.On(job.GetState()))
	var commands []ui.Command
	if job.GetState() == "running" && job.GetStoppable() {
		commands = append(commands, ui.Do("Stop", "", stop, JobOf(job)))
	}
	if job.GetState() != "running" && job.GetState() != "done" {
		if job.GetResumable() {
			commands = append(commands, ui.Do("Go on", "", resume, JobOf(job)))
		}
		commands = append(commands, ui.Can("Choose another model", "", p.back))
	}
	var trouble element.Node
	if now.Err() != nil {
		trouble = ui.Status(ui.Failed, link.Sentence(now.Err()))
	}
	return component.Col(component.Props{Gap: 1}, ui.Heading(job.GetTitle()), Job(words, job), trouble, ui.Outcome(stop), ui.Outcome(resume), signin.Buttons(false, commands...))
})

// Job shows how a background job goes: a bar while it counts something, then what it does or how it ended.
func Job(words *lang.Language, job *runnerv1.Job) element.Node {
	row := JobRow(words, job)
	var bar element.Node
	if job.GetState() == "running" && job.GetTotal() > 0 {
		bar = component.Progress(component.ProgressProps{Props: component.Props{Label: job.GetTitle(), MaxWidth: 60}, Value: float64(job.GetDone()), Max: float64(job.GetTotal()), ShowPercent: true})
	}
	return component.Col(component.Props{FlexShrink: style.Off}, ui.Status(row.State, cmp.Or(row.About, row.Status)), bar)
}

// JobRow says on one line how a background job goes.
func JobRow(words *lang.Language, job *runnerv1.Job) ui.Row {
	row := ui.Row{Name: job.GetTitle(), State: map[string]ui.State{"running": ui.Working, "paused": ui.Off, "stopped": ui.Off, "done": ui.Good, "failed": ui.Failed, "cut": ui.Failed}[job.GetState()],
		Status: map[string]string{"running": "running", "paused": "paused", "stopped": "stopped", "done": "done", "failed": "failed", "cut": "cut off"}[job.GetState()]}
	parts := []string{job.GetPhase()}
	if job.GetState() != "running" || job.GetTotal() == 0 {
		parts = append(parts, job.GetDetail())
	}
	if job.GetState() == "running" && job.GetTotal() > 0 {
		amount := func(n int64) string {
			switch job.GetUnit() {
			case "bytes":
				return words.Size(float64(n))
			case "percent":
				return strconv.FormatInt(n, 10) + "%"
			}
			return strings.TrimSpace(strconv.FormatInt(n, 10) + " " + job.GetUnit())
		}
		if job.GetUnit() == "percent" {
			parts = append(parts, amount(job.GetDone()))
		} else {
			parts = append(parts, amount(job.GetDone())+" of "+amount(job.GetTotal()))
		}
		row.Status = strconv.FormatInt(100*job.GetDone()/job.GetTotal(), 10) + "%"
		if job.GetLeft() != nil {
			parts = append(parts, words.Span(job.GetLeft().AsDuration())+" left")
		}
	}
	parts = slices.DeleteFunc(append(parts, job.GetError()), func(s string) bool { return s == "" })
	// A step and its numbers read on. How a job ended is sentences of the server.
	apart := ", "
	if job.GetState() != "running" {
		apart = ". "
		for i := range len(parts) - 1 {
			parts[i] = strings.TrimSuffix(parts[i], ".")
		}
	}
	row.About = strings.Join(parts, apart)
	return row
}

// Named names a background job.
type Named struct{ Owner, ID string }

// JobOf returns the name of a job.
func JobOf(job *runnerv1.Job) Named { return Named{job.GetOwner(), job.GetId()} }

// UseStopJob is a hook that stops a background job. One that pauses keeps what it did.
func UseStopJob(c *state.Ctx) link.Doing[Named, struct{}] {
	profile := signin.Within(c)
	return link.Do(c, link.Act[Named]{Name: "Stop the job", Call: func(ctx context.Context, conn link.Conn, j Named) (link.Outcome, error) {
		_, err := runnerv1connect.NewRunnerServiceClient(conn).StopJob(ctx, &runnerv1.StopJobRequest{Profile: profile, Owner: j.Owner, Id: j.ID})
		return link.Outcome{}, err
	}})
}

// UseResumeJob is a hook that goes on with a background job that stopped.
func UseResumeJob(c *state.Ctx) link.Doing[Named, struct{}] {
	profile := signin.Within(c)
	return link.Do(c, link.Act[Named]{Name: "Go on with the job", Call: func(ctx context.Context, conn link.Conn, j Named) (link.Outcome, error) {
		_, err := runnerv1connect.NewRunnerServiceClient(conn).ResumeJob(ctx, &runnerv1.ResumeJobRequest{Profile: profile, Owner: j.Owner, Id: j.ID})
		return link.Outcome{}, err
	}})
}
