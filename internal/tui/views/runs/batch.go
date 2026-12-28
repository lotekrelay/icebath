package runs

import (
	"context"
	"fmt"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1/batchv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tab IDs in the batches view and on a batch's page.
const (
	tabBatches       = "batches"
	tabDistributions = "distributions"
	tabOverview      = "overview"
	tabRows          = "rows"
	tabStatistics    = "statistics"
	tabLog           = "log"
)

// batchPlace is a location in the batches view.
type batchPlace struct {
	Tab   string // Tab to start on, in the view or on a batch's page
	Name  string // Batch to open
	State string // State of the rows to show
	Start bool   // Shows the form for starting a batch
	From  draft  // Initial values for that form
}

// parseBatch parses the /batch argument.
func parseBatch(arg string) batchPlace {
	verb, rest := cutWord(arg)
	first, rest := cutWord(rest)
	switch strings.ToLower(verb) {
	case "", "list":
		return batchPlace{Tab: tabBatches}
	case "distributions":
		return batchPlace{Tab: tabDistributions}
	case "start":
		name, _ := cutWord(rest)
		if strings.HasPrefix(name, "--") {
			name = ""
		}
		return batchPlace{Tab: tabBatches, Start: true, From: draft{Dataset: first, Name: name}}
	case "rows":
		if first == "" {
			return batchPlace{Tab: tabBatches}
		}
		state, _ := cutWord(rest)
		return batchPlace{Tab: tabRows, Name: first, State: strings.ToLower(state)}
	case "show", "stop", "continue", "remove":
		if first == "" {
			return batchPlace{Tab: tabBatches}
		}
		return batchPlace{Tab: tabOverview, Name: first}
	}
	return batchPlace{Tab: tabOverview, Name: verb}
}

// batchClient returns a client for the server's batches.
func batchClient(env *kit.Env) batchv1connect.BatchServiceClient {
	return batchv1connect.NewBatchServiceClient(env.Conn())
}

// useStartOptions returns the options for starting a batch. It fetches them again whenever a batch setting changes.
func useStartOptions(c *state.Ctx) kit.Query[*batchv1.StartOptionsResponse] {
	env := kit.Use(c)
	return kit.UseStream(c, func(ctx context.Context, emit func(*batchv1.StartOptionsResponse)) error {
		ctx, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		err := env.Client.FollowSettings(ctx, "", []string{"batch"}, func([]icebath.Change) {
			answer, err := batchClient(env).StartOptions(ctx, &batchv1.StartOptionsRequest{})
			if err != nil {
				stop(err)
				return
			}
			emit(answer)
		})
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return err
	})
}

// batches is the batches view. It shows the batch list and the distributions, a single batch's page, or the form for starting a batch.
var batches = component.New(func(c *state.Ctx, arg string) element.Node {
	at, goTo := state.UseState(c, parseBatch(arg))
	home := func() { goTo(batchPlace{Tab: tabBatches}) }
	back := kit.Action{Label: kit.T("All batches"), Key: "b", Do: home}
	switch {
	case at.Start:
		return starter(starterProps{from: at.From, cancel: home, done: func(name string) { goTo(batchPlace{Tab: tabOverview, Name: name}) }})
	case at.Name != "":
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true},
			batchPage(batchPageProps{name: at.Name, tab: at.Tab, state: at.State, left: home}))
	}
	return batchTabs(at.Tab)
})

// batchTabs shows the batch list and the distributions in tabs.
var batchTabs = component.New(func(c *state.Ctx, tab string) element.Node {
	env := kit.Use(c)
	jobs := useJobs(c, "", ownerBatches)
	return kit.Body(kit.BodyProps{}, tabs(tab,
		kit.Tab{ID: tabBatches, Label: kit.T("Batches"), Badge: count(len(jobs.Value.GetJobs())), Content: batchList(jobs)},
		kit.Tab{ID: tabDistributions, Label: kit.T("Distributions"), Content: distributions(func(name string) {
			pushStart(env, draft{Distribution: name})
		})},
	))
})

// pushStart opens the form for starting a batch, and then the batch's page once it has started.
func pushStart(env *kit.Env, from draft) {
	env.Push(kit.T("Start a batch"), starter(starterProps{from: from, cancel: func() { env.Back() }, done: func(name string) {
		env.Back()
		pushBatch(env, name)
	}}))
}

// pushBatch opens a batch's page.
func pushBatch(env *kit.Env, name string) {
	env.Push(name, batchPage(batchPageProps{name: name, left: func() { env.Back() }}))
}

// batchOf returns the job's batch, or an empty batch when the job belongs to another service.
func batchOf(j *runnerv1.Job) *batchv1.Batch {
	b, ok := icebath.BatchOf(j)
	if !ok {
		return &batchv1.Batch{}
	}
	return b
}

// batchList is the table of batches.
var batchList = component.New(func(c *state.Ctx, jobs kit.Query[*runnerv1.JobsResponse]) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("A batch runs the agent once for each prompt in a dataset and saves its work as trajectories."),
		Actions: []kit.Action{
			{Label: kit.T("Start a batch"), Key: "a", Primary: true, Do: func() { pushStart(env, draft{}) }},
			{Label: kit.T("Settings"), Key: "e", Do: func() { env.Open("settings", "batch") }},
		},
	},
		kit.Load(jobs, func(r *runnerv1.JobsResponse) element.Node {
			all := r.GetJobs()
			return fit(func(roomy bool) element.Node {
				columns := []kit.Column[*runnerv1.Job]{
					stateColumn((*runnerv1.Job).GetState),
					{Title: kit.T("Batch"), Width: style.Fr(2), Text: jobTitle},
					{Title: kit.T("Progress"), Width: 18, Text: progressWords},
					{Title: kit.T("Failed"), Width: 9, Align: style.End, Text: func(j *runnerv1.Job) string { return kit.Number(batchOf(j).GetFailed()) },
						Tone: func(j *runnerv1.Job) style.Tone {
							if batchOf(j).GetFailed() > 0 {
								return style.Danger
							}
							return style.Neutral
						}},
					{Title: kit.T("Started"), Width: 17, Text: func(j *runnerv1.Job) string { return short(j.GetStarted()) }},
				}
				if roomy {
					columns = append(columns,
						kit.Column[*runnerv1.Job]{Title: kit.T("Cost"), Width: 9, Align: style.End, Text: func(j *runnerv1.Job) string {
							return money(batchOf(j).GetUsage().GetCost())
						}},
						kit.Column[*runnerv1.Job]{Title: kit.T("Model"), Width: style.Fr(2), Quiet: true, Text: func(j *runnerv1.Job) string {
							return batchOf(j).GetModel()
						}})
				}
				return lead(len(all), kit.Table(kit.TableProps[*runnerv1.Job]{
					Label: kit.T("Batches"), Items: all, Key: (*runnerv1.Job).GetId, Selected: firstRow(all, (*runnerv1.Job).GetId),
					Filter: len(all) > 10, Columns: columns,
					Empty:   kit.T("There are no batches. To start a batch, you need a file with one prompt per line."),
					OnOpen:  func(j *runnerv1.Job) { pushBatch(env, j.GetId()) },
					Actions: func(j *runnerv1.Job) []kit.Action { return jobActions(env, "", j, nil, nil) },
				}))
			})
		}))
})

// distributions lists the ways to draw a row's tools at random. It calls start with the chosen distribution's name.
var distributions = component.New(func(c *state.Ctx, start func(name string)) element.Node {
	env := kit.Use(c)
	options := useStartOptions(c)
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("A distribution draws each row's toolsets at random, and every toolset has its own chance. You can add your own distributions in the settings."),
		Actions: []kit.Action{
			{Label: kit.T("Settings"), Key: "e", Do: func() { env.Open("settings", "batch") }},
		},
	},
		kit.Load(options, func(r *batchv1.StartOptionsResponse) element.Node {
			all := r.GetDistributions()
			return lead(len(all), kit.Table(kit.TableProps[*batchv1.Distribution]{
				Label: kit.T("Distributions"), Items: all, Key: (*batchv1.Distribution).GetName,
				Selected: firstRow(all, (*batchv1.Distribution).GetName), Filter: len(all) > 10,
				Columns: []kit.Column[*batchv1.Distribution]{
					{Title: kit.T("Distribution"), Width: style.Fr(2), Text: func(d *batchv1.Distribution) string {
						if d.GetName() == r.GetDefaults().GetDistribution() {
							return kit.T("%s (default)", d.GetName())
						}
						return d.GetName()
					}},
					{Title: kit.T("Made by"), Width: 9, Text: func(d *batchv1.Distribution) string {
						if d.GetOwn() {
							return kit.T("You")
						}
						return "icebath"
					}},
					{Title: kit.T("Purpose"), Width: style.Fr(3), Text: (*batchv1.Distribution).GetDescription},
					{Title: kit.T("Chances"), Width: style.Fr(3), Quiet: true, Text: func(d *batchv1.Distribution) string {
						return strings.Join(chances(d), ", ")
					}},
				},
				OnOpen: func(d *batchv1.Distribution) {
					env.Show(d.GetName(), component.Col(component.Props{Gap: 1},
						component.Text(d.GetDescription()), component.Text(strings.Join(chances(d), "\n"))))
				},
				Actions: func(d *batchv1.Distribution) []kit.Action {
					return []kit.Action{{Label: kit.T("Start a batch with this"), Key: "a", Do: func() { start(d.GetName()) }}}
				},
			}))
		}))
})

// chances returns a distribution's toolsets, each with the chance that a row gets it.
func chances(d *batchv1.Distribution) []string {
	all := make([]string, len(d.GetChances()))
	for i, chance := range d.GetChances() {
		all[i] = fmt.Sprintf("%s %d%%", chance.GetToolsets(), chance.GetPercent())
	}
	return all
}
