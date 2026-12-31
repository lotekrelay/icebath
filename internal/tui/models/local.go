package models

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The service that runs the local model server, and its unit, as LocalModelsService names them for RunnerService.
const (
	localService = "local-models"
	serverUnit   = "server"
	checkKind    = "check" // The kind of job that compares a model's files with their checksums.
	serveKind    = "serve" // The kind of job that starts the model server.
)

// local is the page for models on the server's computer.
var local = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "models")
	seen, see := state.UseState(c, false)
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		}
	})
	now := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*llamacppv1.OverviewResponse), opts icebath.FollowOptions) error {
		return w.FollowLocalModels(ctx, nil, emit, opts).Wait()
	})
	do := useLocal(c)
	trail := state.Use(c, ui.Here)
	return signin.Steady("local", now, func(o *llamacppv1.OverviewResponse) element.Node {
		// The catalog comes from another computer, so it is read only once the person looks at it.
		var get element.Node
		if seen {
			get = catalog(catalogProps{o, do})
		}
		return ui.Parts("On this computer", state.Bind(at, func(to string) { show(to); see(seen || to == "get") }),
			ui.Part{ID: "models", Label: "Models here", Content: here(hereProps{OverviewResponse: o, do: do, get: func() { trail.Come(); show("get"); see(true) }})},
			ui.Part{ID: "get", Label: "Download", Content: get},
			ui.Part{ID: "engine", Label: "Engine and computer", Content: engine(hereProps{OverviewResponse: o, do: do})},
			settingsform.Part("local-models", v))
	})
})

// localActions are the changes the page makes.
type localActions struct {
	control, load, unload, use, choose, download, remove, retry, add, check link.Doing[string, struct{}]
	install, refresh                                                        link.Doing[struct{}, struct{}]
	stop, resume                                                            link.Doing[setup.Named, struct{}]
	forget                                                                  link.Doing[removal, struct{}]
}

// removal is a job to remove, with what goes with it in the server's words.
type removal struct {
	setup.Named
	deletes string
}

func useLocal(c *state.Ctx) localActions {
	model := func(name string, call func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error)) link.Act[string] {
		return link.Act[string]{Name: name, Call: call}
	}
	remove := model("Delete the model", func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		done, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Delete(ctx, &llamacppv1.ModelRequest{Model: id})
		return link.Did(done.GetSaid()), err
	})
	remove.Ask = func(id string) *link.Question {
		return &link.Question{Title: "Delete " + id + "?", Text: "It leaves memory and its files are deleted. You can download it again.", Yes: "Delete", Danger: true}
	}
	return localActions{
		control: link.Do(c, model("Model server", func(ctx context.Context, conn link.Conn, verb string) (link.Outcome, error) {
			done, err := runnerv1connect.NewRunnerServiceClient(conn).Control(ctx, &runnerv1.ControlRequest{Name: localService, Unit: serverUnit, Verb: verb})
			if done.GetRefusal() != "" {
				return link.Outcome{Tone: link.Broke, Said: done.GetRefusal(), Next: done.GetHint()}, err
			}
			return link.Outcome{Detail: strings.Join(done.GetNotes(), "\n")}, err // The page shows the server start and stop.
		})),
		load: link.Do(c, model("Load the model", func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			provider, err := loader(ctx, conn, id)
			if err != nil {
				return link.Outcome{}, err
			}
			_, err = providerv1connect.NewProviderServiceClient(conn).Load(ctx, &providerv1.LoadRequest{Provider: provider, Model: id})
			return link.Outcome{}, err
		})),
		unload: link.Do(c, model("Unload the model", func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			provider, err := loader(ctx, conn, id)
			if err != nil {
				return link.Outcome{}, err
			}
			done, err := providerv1connect.NewProviderServiceClient(conn).Unload(ctx, &providerv1.UnloadRequest{Provider: provider, Model: id})
			return link.Did(done.GetSaid()), err
		})),
		use: link.Do(c, model("Start and use the model", func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			_, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Use(ctx, &llamacppv1.ModelRequest{Model: id})
			return link.Outcome{}, err
		})),
		choose: link.Do(c, model("Use for new chats", func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			done, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Choose(ctx, &llamacppv1.ModelRequest{Model: id})
			return link.Did(done.GetSaid()), err
		})),
		download: link.Do(c, model("Download the model", func(ctx context.Context, conn link.Conn, entry string) (link.Outcome, error) {
			_, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Download(ctx, &llamacppv1.DownloadRequest{Entry: entry})
			return link.Did("The download runs. It shows under Models here."), err
		})),
		remove: link.Do(c, remove),
		check: link.Do(c, model("Check the files", func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			_, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Check(ctx, &llamacppv1.ModelRequest{Model: id})
			return link.Outcome{}, err
		})),
		retry: link.Do(c, model("Try the engine again", func(ctx context.Context, conn link.Conn, backend string) (link.Outcome, error) {
			done, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Retry(ctx, &llamacppv1.RetryRequest{Backend: backend})
			return link.Did(done.GetSaid()), err
		})),
		add: link.Do(c, model("Add the server", func(ctx context.Context, conn link.Conn, address string) (link.Outcome, error) {
			found, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Servers(ctx, &llamacppv1.ServersRequest{})
			if err != nil {
				return link.Outcome{}, err
			}
			for _, o := range found.GetServers() {
				if o.GetAddress() == address {
					_, err = providerv1connect.NewProviderServiceClient(conn).Add(ctx, &providerv1.AddRequest{Spec: o.GetSpec(), Title: o.GetTitle(), BaseUrl: address})
					return link.Did("The server at " + address + " is a provider now."), err
				}
			}
			return link.Judge(false, "Nothing answers at "+address+" any more.", ""), nil
		})),
		install: link.Do(c, link.Act[struct{}]{Name: "Install the engine", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			_, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Install(ctx, &llamacppv1.InstallRequest{})
			return link.Outcome{}, err
		}}),
		refresh: link.Do(c, link.Act[struct{}]{Name: "Read the catalog again", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Refresh(ctx, &llamacppv1.RefreshRequest{})
			return link.Did(done.GetSaid()), err
		}}),
		stop: setup.UseStopJob(c), resume: setup.UseResumeJob(c),
		forget: link.Do(c, link.Act[removal]{Name: "Remove the job", Ask: func(j removal) *link.Question {
			if j.deletes == "" {
				return nil
			}
			return &link.Question{Title: "Remove this job?", Text: "The server also deletes " + j.deletes + ".", Yes: "Remove", Danger: true}
		}, Call: func(ctx context.Context, conn link.Conn, j removal) (link.Outcome, error) {
			_, err := runnerv1connect.NewRunnerServiceClient(conn).RemoveJob(ctx, &runnerv1.RemoveJobRequest{Owner: j.Owner, Id: j.ID})
			return link.Outcome{}, err
		}}),
	}
}

// loader returns the provider that serves a model and can load it.
func loader(ctx context.Context, conn link.Conn, id string) (string, error) {
	service := providerv1connect.NewProviderServiceClient(conn)
	all, err := service.List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return "", err
	}
	for _, p := range all.GetProviders() {
		if !p.GetLoads() || p.GetDisabled() {
			continue
		}
		if got, err := service.Models(ctx, &providerv1.ModelsRequest{Provider: p.GetName()}); err == nil && slices.Contains(got.GetModels(), id) {
			return p.GetName(), nil
		}
	}
	return "", link.Outcome{Tone: link.Broke, Said: "No provider of this profile serves " + id + " yet.", Next: "Start and use it once, which adds the provider."}
}

type hereProps struct {
	*llamacppv1.OverviewResponse
	do  localActions
	get func() // Goes to the models to download.
}

// thing is a row of the page: a job, a model, or another server on the computer.
type thing struct {
	job    *runnerv1.Job
	model  *llamacppv1.Model
	loaded *llamacppv1.Loaded
	other  *llamacppv1.Other
}

func (t thing) key() string {
	switch {
	case t.job != nil:
		return "job:" + t.job.GetId()
	case t.other != nil:
		return "at:" + t.other.GetAddress()
	}
	return t.model.GetId()
}

var here = component.New(func(c *state.Ctx, p hereProps) element.Node {
	words := link.Words(c)
	others := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*llamacppv1.Other, error) {
		all, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Servers(ctx, &llamacppv1.ServersRequest{})
		return all.GetServers(), err
	})
	var things []thing
	for _, j := range p.GetJobs() {
		// A check ends in a finding, so it shows until the person clears it.
		if j.GetState() != "done" || j.GetKind() == checkKind {
			things = append(things, thing{job: j})
		}
	}
	for _, m := range p.GetModels() {
		t := thing{model: m}
		if i := slices.IndexFunc(p.GetLoaded(), func(l *llamacppv1.Loaded) bool { return l.GetId() == m.GetId() }); i >= 0 {
			t.loaded = p.GetLoaded()[i]
		}
		things = append(things, t)
	}
	slices.SortStableFunc(things, func(a, b thing) int { return cmp.Compare(rank(a), rank(b)) })
	found, _ := others.Value()
	for _, o := range found {
		things = append(things, thing{other: o})
	}
	server := serverCommands(p)
	mark, word := ui.Off, "The model server is stopped. It starts by itself when a chat needs it."
	switch {
	case starting(p):
		mark, word = ui.Working, "The model server is starting"
	case p.GetServer().GetRunning():
		mark, word = ui.Good, fmt.Sprintf("The model server runs, with %d of %d models in memory", len(p.GetLoaded()), p.GetServer().GetMost())
	case p.GetUnready() != "":
		mark, word = ui.Failed, p.GetUnready()
	case p.GetEngine() == "" && broke(p) != nil:
		mark, word = ui.Failed, "The engine did not start. "+broke(p).GetFailed()
	case p.GetEngine() == "":
		mark, word = ui.Off, "No engine is installed yet. The first model installs one."
	case !p.GetEnabled():
		word = "The model server is stopped, and starts only by hand."
	}
	page, choose := server, ui.Can("Choose one to download", "g", p.get)
	if len(things) == 0 {
		page = append(slices.Clone(server), choose)
	}
	return ui.Page([]element.Node{ui.Status(mark, word), ui.Buttons(false, server...)}, broken(others), ui.Browse(ui.Browser[thing]{Label: "Models on this computer", Items: things, Key: thing.key, Page: page,
		Group: func(t thing) string {
			return []string{"In memory", "Work", "Downloaded", "Other servers here"}[rank(t)]
		},
		Row:      func(t thing) ui.Row { return t.row(words, p.GetPrimary()) },
		Commands: func(t thing) []ui.Command { return t.commands(p) },
		Detail:   func(t thing) element.Node { return t.detail(words) },
		Empty: ui.Empty("No models here", "Download one that fits this computer. It needs no account, and nothing you write leaves the computer.",
			choose)}))
})

func rank(t thing) int {
	switch {
	case t.loaded != nil:
		return 0
	case t.job != nil:
		return 1
	case t.model != nil:
		return 2
	}
	return 3
}

// broke returns the best installed engine that failed to start, nil when none did.
func broke(p hereProps) *llamacppv1.Rung {
	for _, r := range p.GetLadder() {
		if r.GetFailed() != "" && r.GetInstalled() != "" {
			return r
		}
	}
	return nil
}

// starting reports whether the model server is on its way up. Its process exists before it answers.
func starting(p hereProps) bool {
	return slices.ContainsFunc(p.GetJobs(), func(j *runnerv1.Job) bool { return j.GetKind() == serveKind && j.GetState() == "running" })
}

// serverCommands lists what can be done with the model server. They rest while it starts, since the server takes a stop in that moment for
// an engine that failed.
func serverCommands(p hereProps) []ui.Command {
	all := commandsOf(p)
	for i := range all {
		all[i].Waits = all[i].Waits || starting(p)
	}
	return all
}

func commandsOf(p hereProps) []ui.Command {
	if p.GetServer().GetRunning() {
		return []ui.Command{ui.Do("Stop the server", "s", p.do.control, "down"), ui.Do("Restart it", "r", p.do.control, "restart")}
	}
	if r := broke(p); p.GetEngine() == "" && r != nil {
		return []ui.Command{ui.Do("Try "+r.GetTitle()+" again", "r", p.do.retry, r.GetBackend()), ui.Do("Install another engine", "i", p.do.install, struct{}{})}
	}
	if p.GetEngine() == "" {
		return []ui.Command{ui.Do("Install the engine", "i", p.do.install, struct{}{})}
	}
	return []ui.Command{ui.Do("Start the server", "s", p.do.control, "up")}
}

func (t thing) row(words *lang.Language, primary string) ui.Row {
	switch {
	case t.job != nil:
		return setup.JobRow(words, t.job)
	case t.other != nil:
		row := ui.Row{State: ui.Good, Name: cmp.Or(t.other.GetTitle(), t.other.GetKind()), About: t.other.GetAddress(), Status: "not connected"}
		if t.other.GetProvider() != "" {
			row.Status = "connected"
		}
		return row
	}
	m := t.model
	row := ui.Row{State: ui.Off, Name: cmp.Or(m.GetName(), m.GetId()), About: strings.Join(slices.DeleteFunc([]string{words.Size(float64(m.GetSize())), m.GetQuant(), reach(m)}, func(s string) bool { return s == "" }), ", "), Status: "downloaded"}
	if m.GetId() == primary {
		row.Status = "default"
	}
	switch {
	case t.loaded.GetStatus() == "loading":
		row.State, row.Status = ui.Working, fmt.Sprintf("loading %d%%", t.loaded.GetPercent())
	case t.loaded != nil:
		row.State = ui.Good
		if row.Status != "default" {
			row.Status = "in memory"
		}
	case m.GetProblem() != "":
		row.State, row.Status = ui.Failed, "cannot run"
	case m.GetReach() == 0:
		row.State, row.Status = ui.Failed, "will not fit"
	}
	return row
}

func reach(m *llamacppv1.Model) string {
	if m.GetReach() == 0 {
		return ""
	}
	return setup.Count(int64(m.GetReach())) + " context"
}

func (t thing) commands(p hereProps) []ui.Command {
	do := p.do
	switch {
	case t.job != nil:
		var out []ui.Command
		if t.job.GetState() == "running" && t.job.GetStoppable() {
			label := "Stop"
			if t.job.GetPauses() {
				label = "Pause"
			}
			out = append(out, ui.Do(label, "x", do.stop, setup.JobOf(t.job)))
		}
		if t.job.GetResumable() {
			out = append(out, ui.Do("Go on", "g", do.resume, setup.JobOf(t.job)))
		}
		if t.job.GetRemovable() {
			label := "Clear"
			if t.job.GetState() == "running" || t.job.GetState() == "paused" {
				label = "Cancel"
			}
			out = append(out, ui.Do(label, "d", do.forget, removal{setup.JobOf(t.job), t.job.GetDeletes()}))
		}
		return out
	case t.other != nil:
		if t.other.GetProvider() != "" {
			return nil
		}
		return []ui.Command{ui.Do("Connect it", "a", do.add, t.other.GetAddress())}
	}
	id := t.model.GetId()
	var out []ui.Command
	if t.loaded != nil {
		out = append(out, ui.Do("Unload it", "u", do.unload, id))
	} else if t.model.GetProblem() == "" && t.model.GetReach() > 0 {
		out = append(out, ui.Do("Start and use it", "g", do.use, id))
		if p.GetServer().GetRunning() {
			out = append(out, ui.Do("Load it", "l", do.load, id))
		}
	}
	if id != p.GetPrimary() && t.model.GetProblem() == "" {
		out = append(out, ui.Do("Use for new chats", "m", do.choose, id))
	}
	return append(out, ui.Do("Check its files", "c", do.check, id), ui.Do("Delete", "d", do.remove, id))
}

func (t thing) detail(words *lang.Language) element.Node {
	switch {
	case t.job != nil:
		return setup.Job(words, t.job)
	case t.other != nil:
		about := "Its models cannot be listed without a key."
		if !t.other.GetKeyed() {
			about = "It serves " + cmp.Or(strings.Join(t.other.GetModels(), ", "), "no model") + "."
		}
		return component.Text(about, ui.Prose)
	}
	m := t.model
	var top element.Node
	if m.GetProblem() != "" {
		top = ui.Status(ui.Failed, m.GetProblem())
	} else if m.GetReach() == 0 {
		top = ui.Status(ui.Failed, "It does not fit in the memory of this computer.")
	}
	can := []string{}
	for _, a := range []struct {
		on  bool
		can string
	}{{m.GetTools(), "calls tools"}, {m.GetThinks(), "reasons"}, {m.GetSees(), "reads images"}} {
		if a.on {
			can = append(can, a.can)
		}
	}
	facts := []ui.Fact{{Label: "Size on disk", Value: words.Size(float64(m.GetSize()))}, {Label: "It can", Value: cmp.Or(strings.Join(can, ", "), "Write text")}}
	if m.GetReach() > 0 {
		facts = append(facts, ui.Fact{Label: "Largest context here", Value: setup.Count(int64(m.GetReach())) + " tokens"})
	}
	if l := t.loaded; l != nil {
		memory := ui.Fact{Label: "Memory", Value: words.Size(float64(l.GetMemory())), Notes: []string{fmt.Sprintf("%d of %d layers on the GPU", l.GetLayers(), l.GetOf())}}
		if l.GetSpilled() {
			memory.State, memory.Notes = ui.Attention, append(memory.Notes, "Part of it is in system memory, which is slower.")
		}
		facts = append(facts, memory, ui.Fact{Label: "Context", Value: setup.Count(int64(cmp.Or(l.GetGranted(), l.GetWindow()))) + " tokens", Notes: some(l.GetReason())})
		if l.GetStage() != "" && l.GetStatus() == "loading" {
			facts = append(facts, ui.Fact{Label: "Loading", Value: l.GetStage(), State: ui.Working})
		}
		if l.GetUsedUnix() > 0 {
			facts = append(facts, ui.Fact{Label: "Last used", Value: words.Ago(time.Since(time.Unix(l.GetUsedUnix(), 0)))})
		}
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: off}, top, ui.Sheet(append(facts, ui.Fact{Label: "File", Value: m.GetPath()})...))
}

type catalogProps struct {
	*llamacppv1.OverviewResponse
	do localActions
}

// catalog lists models to download, with how each fits this computer.
var catalog = component.New(func(c *state.Ctx, p catalogProps) element.Node {
	words := link.Words(c)
	listed := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*llamacppv1.CatalogResponse), opts icebath.FollowOptions) error {
		return w.FollowModelCatalog(ctx, nil, emit, opts).Wait()
	})
	reading := ui.Status(ui.Working, "Reading which models this computer can run. The first time takes a few minutes.")
	refresh := ui.Do("Read it again", "r", p.do.refresh, struct{}{})
	return signin.SteadyAfter("catalog", listed, reading, func(all *llamacppv1.CatalogResponse) element.Node {
		return ui.Page(nil, ui.Browse(ui.Browser[*llamacppv1.Fit]{Label: "Models to download", Items: setup.Fitting(all.GetFits()), Key: (*llamacppv1.Fit).GetId, Page: []ui.Command{refresh},
			Row: func(f *llamacppv1.Fit) ui.Row { return setup.FitRow(words, f) },
			Commands: func(f *llamacppv1.Fit) []ui.Command {
				if f.GetDownloaded() != "" {
					return []ui.Command{ui.Do("Start and use it", "g", p.do.use, f.GetDownloaded())}
				}
				if !f.GetFits() {
					return nil
				}
				return []ui.Command{ui.Do("Download", "d", p.do.download, f.GetId()), ui.Do("Download, start and use it", "g", p.do.use, f.GetId())}
			},
			Detail: func(f *llamacppv1.Fit) element.Node {
				mark := ui.Good
				if !f.GetFits() {
					mark = ui.Failed
				} else if f.GetSpilled() {
					mark = ui.Attention
				}
				facts := []ui.Fact{{Label: "On this computer", Value: cmp.Or(f.GetWhy(), "It fits."), State: mark}, {Label: "Why this one", Value: f.GetReason()},
					{Label: "Download", Value: words.Size(float64(f.GetSize())) + ", " + f.GetQuant()}, {Label: "Free on the disk", Value: words.Size(float64(p.GetFree()))}, {Label: "From", Value: f.GetRepo(), Notes: some(f.GetDescription())},
					{Label: "Needs an engine from", Value: f.GetNeeds()}}
				return ui.Sheet(slices.DeleteFunc(facts, func(f ui.Fact) bool { return f.Value == "" })...)
			},
			Empty: ui.Empty("No models listed", "The server has read no catalog yet. It comes from Hugging Face.", refresh)}), ui.InBrowser("Search every model", "b", "local-models", ""))
	})
})

// engine says what runs the models and what the computer has for them.
var engine = component.New(func(c *state.Ctx, p hereProps) element.Node {
	words := link.Words(c)
	commands := serverCommands(p)
	size := func(n int64) string { return words.Size(float64(n)) }
	facts := []ui.Fact{{Label: "Engine", Value: cmp.Or(strings.TrimSpace(p.GetEngine()+" "+p.GetEngineVersion()), "None installed")}}
	if s := p.GetServer(); s.GetRunning() {
		running := "Running"
		if s.GetSinceUnix() > 0 {
			running += " for " + words.Span(time.Since(time.Unix(s.GetSinceUnix(), 0)).Round(time.Minute))
		}
		facts = append(facts, ui.Fact{Label: "Server", Value: running, State: ui.Good, Notes: []string{s.GetAddress()}})
		if s.GetRestarts() > 0 {
			facts = append(facts, ui.Fact{Label: "Restarts today", Value: fmt.Sprint(s.GetRestarts()), State: ui.Attention, Notes: some(s.GetLog())})
		}
	}
	facts = append(facts, ui.Fact{Label: "Memory", Value: size(p.GetMemoryAvailable()) + " free of " + size(p.GetMemoryTotal()), Notes: []string{"Models may use " + size(p.GetBudgetRam()) + "."}})
	for _, g := range p.GetGpus() {
		f := ui.Fact{Label: "GPU", Value: g.GetName()}
		if g.GetShared() {
			f.Notes = append(f.Notes, "It shares the computer's memory.")
		} else {
			f.Notes = append(f.Notes, size(g.GetFree())+" free of "+size(g.GetMemory()))
		}
		facts = append(facts, f)
	}
	facts = append(facts, ui.Fact{Label: "Models folder", Value: size(p.GetFolderSize()) + ", " + size(p.GetFree()) + " free on the disk", Notes: some(p.GetFolder())})
	var ladder []ui.Fact
	var retries []ui.Command
	for _, r := range p.GetLadder() {
		f := ui.Fact{Label: r.GetTitle(), Value: "Can run here", State: ui.Off, Notes: some(r.GetWhy())}
		switch {
		case r.GetFailed() != "":
			f.Value, f.State, f.Notes = "Failed to start", ui.Failed, some(r.GetFailed())
			retries = append(retries, ui.Do("Try "+r.GetTitle()+" again", "", p.do.retry, r.GetBackend()))
		case r.GetInstalled() != "":
			f.Value, f.State = "Installed, "+r.GetInstalled(), ui.Good
		case r.GetOut():
			f.Value, f.State = "Cannot run here", ui.Plain
		}
		ladder = append(ladder, f)
	}
	return scrolled("Engine and computer", ui.Sheet(facts...), signin.Buttons(false, commands...), ui.Heading("Engines, the best first"), ui.Sheet(ladder...), ui.Buttons(false, retries...))
})
