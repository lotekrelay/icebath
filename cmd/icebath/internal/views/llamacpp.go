package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	logsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/logs/v1/logsv1connect"
	packagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1"
	llamacppv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// llamacppView shows the models the host runs with llama.cpp, with no provider in between.
func llamacppView() View {
	return View{
		Target: "llamacpp", Title: "llama.cpp", About: "Run models on the host with llama.cpp: the engine, the models, the catalog and downloads",
		Group: GroupModels, Words: "llama.cpp gguf offline hugging face download engine gpu catalog server",
		Render: func(open Open) m.Node { return llamacppPage(open) },
	}
}

// The parts of the local models view, in the order it shows them.
const (
	llamacppStatusTab  = "status"
	llamacppModelsTab  = "models"
	llamacppCatalogTab = "catalog"
	llamacppJobsTab    = "jobs"
	llamacppEnginesTab = "engines"
	llamacppServersTab = "servers"
)

// The settings the local models view changes in place, besides the settings section it opens.
const (
	llamacppSection     = "llamacpp"
	llamacppBackend     = "llamacpp.backend"
	llamacppEnabled     = "llamacpp.enabled"
	llamacppDetectPorts = "llamacpp.detect_ports"
)

// llamacppClient calls the service that manages the local models.
type llamacppClient = llamacppv1connect.LocalModelsServiceClient

// llamacppOpening says where the argument given to /llamacpp opens the view: the part to show, the item to choose there, and the
// words or the repository to look up on Hugging Face.
type llamacppOpening struct {
	// tab is the part to show
	tab string
	// choose is the chosen item's key
	choose string
	// search is the words to look up on Hugging Face, and repo the repository to show the builds in
	search, repo string
}

// llamacppOpened reads the /llamacpp verb the view opened with, and returns what to show first.
func llamacppOpened(argument string) llamacppOpening {
	words := strings.Fields(argument)
	if len(words) == 0 {
		return llamacppOpening{tab: llamacppStatusTab}
	}
	verb, rest := strings.ToLower(words[0]), strings.Join(words[1:], " ")
	first := ""
	if len(words) > 1 {
		first = words[1]
	}
	switch verb {
	case "models", "use", "choose", "load", "unload", "delete", "check":
		return llamacppOpening{tab: llamacppModelsTab, choose: first}
	case "catalog", "refresh":
		return llamacppOpening{tab: llamacppCatalogTab}
	case "search":
		return llamacppOpening{tab: llamacppCatalogTab, search: rest}
	case "files", "license", "download":
		return llamacppOpening{tab: llamacppCatalogTab, choose: first, repo: first}
	case "jobs", "pause", "resume":
		return llamacppOpening{tab: llamacppJobsTab, choose: first}
	case "engine", "retry":
		return llamacppOpening{tab: llamacppEnginesTab, choose: first}
	case "servers", "add":
		return llamacppOpening{tab: llamacppServersTab, choose: first}
	}
	return llamacppOpening{tab: llamacppStatusTab}
}

// llamacppProps configure each part of the local models view.
type llamacppProps struct {
	// open closes the view and gives the argument it opened with
	open Open
	// tabs are the parts of the view, tab the one that shows, and onTab switches to another
	tabs  []kit.Tab
	tab   string
	onTab func(id string)
	// note is the quiet line beside the title
	note string
	// overview is the overview the server sent last, nil until it sent one, and problem says why its stream failed
	overview *llamacppv1.OverviewResponse
	problem  string
	// opening says where the view opened, and first reports once, to the part that acts on the opening, that the view just opened
	opening llamacppOpening
	first   func() bool
}

// frame returns a part's frame with the part's own actions and busy state, and the actions every part shares.
func (p llamacppProps) frame(w *lang.Language, nav kit.Nav, busy bool, actions ...kit.Action) kit.PageProps {
	actions = append(actions, kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(llamacppSection) }})
	return kit.PageProps{Title: "llama.cpp", Note: p.note, Tabs: p.tabs, Tab: p.tab, OnTab: p.onTab, Close: p.open.Close, Busy: busy,
		Actions: actions}
}

// llamacppPage draws the local models view: the part the user switched to, over the overview the server streams.
var llamacppPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	opening := m.UseMemo(c, func() llamacppOpening { return llamacppOpened(open.Argument) }, open.Argument)
	tab, setTab := m.UseState(c, opening.tab)
	problem, setProblem := m.UseState(c, "")
	used := m.UseRef(c, false)
	first := func() bool {
		if used.Current {
			return false
		}
		used.Current = true
		return true
	}
	overview, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*llamacppv1.OverviewResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowLocalModels(ctx, &llamacppv1.OverviewRequest{}, each, llamacppWatch(setProblem)).Stop
	})

	running := 0
	for _, job := range overview.GetJobs() {
		if job.GetState() == "running" {
			running++
		}
	}
	tabs := []kit.Tab{
		{ID: llamacppStatusTab, Title: w.T("Status")},
		{ID: llamacppModelsTab, Title: w.T("Models"), Count: len(overview.GetModels())},
		{ID: llamacppCatalogTab, Title: w.T("Catalog")},
		{ID: llamacppJobsTab, Title: w.T("Jobs"), Count: running},
		{ID: llamacppEnginesTab, Title: w.T("Engines")},
		{ID: llamacppServersTab, Title: w.T("Other servers")},
	}
	note := ""
	switch server := overview.GetServer(); {
	case overview == nil:
	case server.GetRunning():
		note = w.N(len(overview.GetLoaded()), "server running, %d model in memory", "server running, %d models in memory", len(overview.GetLoaded()))
	case overview.GetEngine() == "":
		note = w.T("no engine installed")
	default:
		note = w.T("server stopped")
	}
	props := llamacppProps{open: open, tabs: tabs, tab: tab, onTab: setTab, note: note, overview: overview, problem: problem, opening: opening,
		first: first}
	switch tab {
	case llamacppModelsTab:
		return llamacppModels(props)
	case llamacppCatalogTab:
		return llamacppCatalog(props)
	case llamacppJobsTab:
		return llamacppJobs(props)
	case llamacppEnginesTab:
		return llamacppEngines(props)
	case llamacppServersTab:
		return llamacppServers(props)
	}
	return llamacppStatus(props)
})

// llamacppStatus draws the state of the llama.cpp server icebath runs, the models in its memory, the running jobs, and the computer
// the server runs on.
var llamacppStatus = m.Component(func(c *m.Ctx, p llamacppProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	o := p.overview
	server := o.GetServer()

	start := func() {
		llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
			return service.Start(ctx, &llamacppv1.StartRequest{RequestId: uuid.NewString()})
		})
	}
	stop := func() {
		run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
			answer, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Stop(ctx, &llamacppv1.StopRequest{})
			llamacppSaid(app, answer.GetSaid())
			return err
		})
	}
	install := func() { llamacppInstall(run, nav, w, o) }
	toggle := kit.Action{Key: "space", Title: w.T("start"), Run: start, Main: o.GetEngine() != "" && !server.GetRunning(),
		Off: off(o.GetEngine() == "" && !server.GetRunning(), w.T("Install an engine first."))}
	if server.GetRunning() {
		toggle = kit.Action{Key: "space", Title: w.T("stop"), Run: stop}
	}
	installTitle := w.T("install engine")
	if o.GetEngine() != "" {
		installTitle = w.T("install best engine")
	}
	autoTitle := w.T("start on demand")
	if o.GetEnabled() {
		autoTitle = w.T("start only when asked")
	}
	actions := []kit.Action{
		toggle,
		{Key: "i", Title: installTitle, Run: install, Main: o.GetEngine() == ""},
		{Key: "a", Title: autoTitle, Run: func() {
			enabled := !o.GetEnabled()
			run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
				said, err := llamacppSet(ctx, conn, llamacppEnabled, enabled)
				llamacppSaid(app, said)
				return err
			})
		}},
		{Key: "o", Title: w.T("log"), Off: off(server.GetLog() == "", w.T("The server has written no log yet.")), Run: func() {
			llamacppLog(run, nav, app, w, server.GetLog())
		}},
		{Key: "c", Title: w.T("copy address"), Off: off(server.GetAddress() == "", w.T("The server is not running.")), Run: func() {
			clip.Copy(server.GetAddress())
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Copied"), Text: w.T("Copied llama.cpp server address to clipboard.")})
		}},
	}
	page := p.frame(w, nav, run.Busy, actions...)
	if o == nil {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: p.problem == "", Problem: p.problem}))
	}

	heading := kit.Heading(th, w.T("The llama.cpp server is stopped"), llamacppStopped(w, o))
	if server.GetRunning() {
		heading = kit.Heading(th, w.T("The llama.cpp server is running"), w.T("On %s, listening at %s.",
			strings.TrimSpace(cmp.Or(server.GetBackend(), o.GetEngine())+" "+server.GetVersion()), server.GetAddress()))
	}
	choice := o.GetChoice()
	if choice == "" || strings.EqualFold(choice, "auto") {
		choice = w.T("Automatic")
	}
	engine := strings.TrimSpace(o.GetEngine() + " " + o.GetEngineVersion())
	facts := []kit.Fact{
		{Name: w.T("Supervision"), Value: o.GetUnready(), Tone: core.ToneWarn},
		{Name: w.T("Engine"), Value: cmp.Or(engine, w.T("None installed")), Tone: llamacppToneIf(engine == "", core.ToneWarn)},
		{Name: w.T("Engine choice"), Value: choice},
		{Name: w.T("Starts on demand"), Value: w.OnOff(o.GetEnabled())},
		{Name: w.T("Default model"), Value: o.GetPrimary(), Code: true},
	}
	if server.GetRunning() {
		facts = append(facts,
			kit.Fact{Name: w.T("Address"), Value: server.GetAddress(), Code: true},
			kit.Fact{Name: w.T("Port"), Value: w.Number(server.GetPort())},
			kit.Fact{Name: w.T("Process"), Value: w.Number(server.GetPid())},
			kit.Fact{Name: w.T("Running since"), Value: llamacppSince(w, server.GetSinceUnix())},
			kit.Fact{Name: w.T("Holds at most"), Value: llamacppMost(w, server.GetMost())},
		)
		if restarts := server.GetRestarts(); restarts > 0 {
			facts = append(facts, kit.Fact{Name: w.T("Restarts today"), Value: w.Number(restarts), Tone: core.ToneWarn})
		}
	}
	facts = append(facts, kit.Fact{Name: w.T("Log"), Value: kit.Tilde(server.GetLog()), Code: true})

	// The page's sheets share one name column, so their values start in one column.
	gpus, computer := llamacppHardware(w, o)
	folder := []kit.Fact{
		{Name: w.T("Folder"), Value: kit.Tilde(o.GetFolder()), Code: true},
		{Name: w.T("Size"), Value: llamacppSize(w, o.GetFolderSize())},
		{Name: w.T("Free disk"), Value: llamacppSize(w, o.GetFree())},
	}
	width := kit.FactsWidth(facts, computer, folder)
	parts := []m.Node{heading, kit.FactsWide(facts, width), kit.Buttons("llamacpp-status-act", actions...)}
	var memory []m.Node
	for _, loaded := range o.GetLoaded() {
		memory = append(memory, llamacppLoadedPart(loaded).Key(loaded.GetId()))
	}
	if part := kit.Part(th, w.T("In memory"), memory...); part != nil {
		parts = append(parts, part)
	}
	var jobs []m.Node
	for _, job := range o.GetJobs() {
		if job.GetState() != "running" {
			continue
		}
		jobs = append(jobs, llamacppJobLine(llamacppJobLineProps{job: job, open: func() { llamacppShowJob(nav, job) }}).Key(job.GetId()))
	}
	if part := kit.Part(th, w.T("Running jobs"), jobs...); part != nil {
		parts = append(parts, part)
	}
	parts = append(parts, kit.Part(th, w.T("This computer"), kit.Items(th, core.ToneInfo, gpus...), kit.FactsWide(computer, width)))
	parts = append(parts, kit.Part(th, w.T("Models folder"), kit.FactsWide(folder, width)))
	return kit.Page(page, kit.Scroll("llamacpp-status", parts...))
})

// llamacppStopped says why the server is stopped and how it starts.
func llamacppStopped(w *lang.Language, o *llamacppv1.OverviewResponse) string {
	switch {
	case o.GetEngine() == "":
		return w.T("No engine is installed yet. Install an engine to run models on this computer.")
	case o.GetEnabled():
		return w.T("It starts automatically when a session uses a local model.")
	}
	return w.T("It starts when you start it here or use a model.")
}

// llamacppHardware describes the computer the server runs on: a line for each of its GPUs, and the facts about its memory, what models
// may use of it, its battery and its processor.
func llamacppHardware(w *lang.Language, o *llamacppv1.OverviewResponse) ([]string, []kit.Fact) {
	var gpus []string
	for _, gpu := range o.GetGpus() {
		words := []string{cmp.Or(gpu.GetName(), gpu.GetVendor())}
		switch {
		case gpu.GetShared():
			words = append(words, w.T("shares system memory"))
		case gpu.GetFree() > 0:
			words = append(words, w.T("%s free of %s", llamacppSize(w, gpu.GetFree()), llamacppSize(w, gpu.GetMemory())))
		case gpu.GetMemory() > 0:
			words = append(words, llamacppSize(w, gpu.GetMemory()))
		}
		if busy := gpu.GetBusy(); busy >= 0 {
			words = append(words, w.T("%d%% busy", busy))
		}
		if driver := gpu.GetDriver(); driver != "" {
			words = append(words, driver)
		}
		if cuda := gpu.GetCuda(); cuda != "" {
			words = append(words, w.T("CUDA %s", cuda))
		}
		gpus = append(gpus, strings.Join(words, ", "))
	}
	budget := w.T("%s of GPU memory and %s of system memory", llamacppSize(w, o.GetBudgetGpu()), llamacppSize(w, o.GetBudgetRam()))
	if o.GetUnified() {
		budget = w.T("%s of the memory the GPU and the processor share", llamacppSize(w, o.GetBudgetGpu()))
	}
	battery := ""
	if b := o.GetBattery(); b.GetPresent() {
		battery = w.T("%d%%, plugged in", b.GetPercent())
		if b.GetDraining() {
			battery = w.T("%d%%, on battery", b.GetPercent())
		}
	}
	return gpus, []kit.Fact{
		{Name: w.As("computer", "Memory"), Value: w.T("%s free of %s", llamacppSize(w, o.GetMemoryAvailable()), llamacppSize(w, o.GetMemoryTotal()))},
		{Name: w.T("Models may use"), Value: budget},
		{Name: w.T("Battery"), Value: battery},
		{Name: w.T("Processor features"), Value: strings.Join(o.GetCpu(), " ")},
	}
}

// llamacppLoadedPart draws one model in the server's memory: how far it loaded, the context window it got and the memory it takes.
var llamacppLoadedPart = m.Component(func(c *m.Ctx, loaded *llamacppv1.Loaded) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	state := llamacppLoadedState(w, loaded.GetStatus())
	head := m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)},
		m.Text(loaded.GetId(), kit.Line().FGColor(th.FG).Shrink(1).MinW(8)),
		m.Text(state, kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
	)
	rows := []m.Node{head}
	if loaded.GetStatus() == "loading" {
		rows = append(rows, m.Progress(m.ProgressProps{Value: float64(loaded.GetPercent()), Max: 100, ShowPercent: true, Role: m.RolePrimary,
			Label: kit.OneLine(loaded.GetStage()), Style: m.NewStyle().WPct(100)}))
	}
	rows = append(rows, kit.Facts(llamacppLoadedFacts(w, loaded)))
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).MarginTRBL(0, 0, 1, 0)}, rows...)
})

// llamacppLoadedState returns the word for the state the server reports for a model in its memory.
func llamacppLoadedState(w *lang.Language, status string) string {
	switch status {
	case "loaded":
		return w.T("loaded")
	case "loading":
		return w.T("loading")
	}
	return status
}

// llamacppLoadedFacts lists what the server reports about a model in its memory.
func llamacppLoadedFacts(w *lang.Language, loaded *llamacppv1.Loaded) []kit.Fact {
	window := ""
	switch planned, granted := loaded.GetWindow(), loaded.GetGranted(); {
	case granted > 0 && granted != planned:
		window = w.T("%s tokens, %s planned", w.Number(granted), w.Number(planned))
	case granted > 0:
		window = w.T("%s tokens", w.Number(granted))
	case planned > 0:
		window = w.T("%s tokens planned", w.Number(planned))
	}
	layers := ""
	if of := loaded.GetOf(); of > 0 {
		layers = w.T("%d of %d layers", loaded.GetLayers(), of)
	}
	spilled := ""
	if loaded.GetSpilled() {
		spilled = w.T("The weights spill from GPU memory into system memory, which runs slower.")
	}
	return []kit.Fact{
		{Name: w.T("Context window"), Value: window},
		{Name: w.T("Why that window"), Value: loaded.GetReason()},
		{Name: w.As("computer", "Memory"), Value: llamacppSize(w, loaded.GetMemory())},
		{Name: w.T("On the GPU"), Value: layers},
		{Name: w.T("Spills"), Value: spilled, Tone: core.ToneWarn},
		{Name: w.T("Last used"), Value: llamacppSince(w, loaded.GetUsedUnix())},
	}
}

// llamacppJobLineProps configure one running job's line in the status part.
type llamacppJobLineProps struct {
	// job is the job
	job *llamacppv1.Job
	// open shows the job in its own dialog
	open func()
}

// llamacppJobLine draws one running job as its title, its step and a bar of how far it got. Clicking it shows the job.
var llamacppJobLine = m.Component(func(c *m.Ctx, p llamacppJobLineProps) m.Node {
	th := m.UseTheme(c)
	job := p.job
	rows := []m.Node{
		m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text(kit.OneLine(cmp.Or(job.GetTitle(), job.GetModel(), job.GetId())), kit.Line().FGColor(th.FG).Shrink(1).MinW(8)),
			m.Text(kit.OneLine(job.GetPhase()), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		),
	}
	if bar := llamacppBar(job); bar != nil {
		rows = append(rows, bar)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).CursorShape(m.MouseShapePointer), OnClick: func(*m.MouseEvent) { p.open() }}, rows...)
})

// llamacppBar draws how far a job got as a bar, and a moving bar while progress is unknown. A job that ended without a measure
// gets nil.
func llamacppBar(job *llamacppv1.Job) m.Node {
	role := m.RolePrimary
	switch job.GetState() {
	case "failed":
		role = m.RoleDanger
	case "paused":
		role = m.RoleWarning
	case "done":
		role = m.RoleSuccess
	}
	switch {
	case job.GetTotal() > 0:
		return m.Progress(m.ProgressProps{Value: float64(job.GetDone()), Max: float64(job.GetTotal()), ShowPercent: true, Role: role,
			Style: m.NewStyle().WPct(100)})
	case job.GetState() == "running":
		return m.Progress(m.ProgressProps{Indeterminate: true, Role: role, Style: m.NewStyle().WPct(100)})
	}
	return nil
}

// llamacppJobProps configure one background job's dialog.
type llamacppJobProps struct {
	// id is the job's ID, and first is the job in the answer to the call that started it
	id    string
	first *llamacppv1.Job
	// close closes the dialog
	close func()
}

// llamacppJob follows one background job and shows how far it got, with the ways to pause and resume it. Closing the dialog leaves
// the job running on the server.
var llamacppJob = m.Component(func(c *m.Ctx, p llamacppJobProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	round, setRound := m.UseUpdater(c, 0)
	problem, setProblem := m.UseState(c, "")
	busy, setBusy := m.UseState(c, false)
	life := m.UseRef(c, context.Context(nil))
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return func() { cancel() }
	}, m.OnMount)
	followed, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*llamacppv1.Job)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowModelJob(ctx, &llamacppv1.JobRequest{Id: p.id}, each, llamacppWatch(setProblem)).Stop
	}, p.id, round)
	job := followed
	if job == nil {
		job = p.first
	}
	act := func(fn func(ctx context.Context, service llamacppClient) error) {
		if busy {
			return
		}
		base := life.Current
		if base == nil {
			base = app.Context()
		}
		setBusy(true)
		setProblem("")
		go func() {
			_, err := core.Call(app, func(_ context.Context, conn core.Conn) (bool, error) {
				return true, fn(base, llamacppv1connect.NewLocalModelsServiceClient(conn))
			})
			if base.Err() != nil {
				return
			}
			setBusy(false)
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			setRound(func(n int) int { return n + 1 })
		}()
	}

	rows := []m.Node{m.Text(kit.OneLine(cmp.Or(job.GetPhase(), llamacppStateWord(w, job.GetState()))), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord))}
	if detail := job.GetDetail(); detail != "" {
		rows = append(rows, kit.Quiet(th, detail))
	}
	if bar := llamacppBar(job); bar != nil {
		rows = append(rows, bar)
	}
	rows = append(rows, kit.Facts(llamacppJobFacts(w, job)))
	if job.GetError() != "" {
		rows = append(rows, m.Text(kit.Clean(job.GetError()), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	buttons := []m.Node{m.Spacer()}
	if job.GetState() == "running" && job.GetPausable() {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "llamacpp-job-pause", Label: w.T("Pause"), Variant: m.ButtonFlat, Compact: true, Loading: busy,
			OnClick: func() {
				act(func(ctx context.Context, service llamacppClient) error {
					answer, err := service.Pause(ctx, &llamacppv1.PauseRequest{Id: p.id, RequestId: uuid.NewString()})
					llamacppSaid(app, answer.GetSaid())
					return err
				})
			}}))
	}
	if job.GetResumable() && job.GetState() != "running" {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "llamacpp-job-resume", Label: w.T("Resume"), Variant: m.ButtonFlat, Compact: true,
			Loading: busy, OnClick: func() {
				act(func(ctx context.Context, service llamacppClient) error {
					_, err := service.Resume(ctx, &llamacppv1.ResumeRequest{Id: p.id, RequestId: uuid.NewString()})
					return err
				})
			}}))
	}
	closeLabel := w.T("Close")
	if job.GetState() == "running" {
		closeLabel = w.T("Keep running and close")
	}
	buttons = append(buttons, m.Button(m.ButtonProps{ID: "llamacpp-job-close", Label: closeLabel, Variant: m.ButtonSolid, Compact: true,
		AutoFocus: true, OnClick: p.close}))
	return m.Dialog(m.DialogProps{Open: true, Title: kit.OneLine(cmp.Or(job.GetTitle(), job.GetModel(), w.T("Job"))), Width: kit.DialogWidth(win.W, 84),
		OnClose: p.close, HideClose: true, Role: llamacppJobRole(job),
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, buttons...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// llamacppJobRole returns the color role for a job's dialog: danger for a failed job.
func llamacppJobRole(job *llamacppv1.Job) m.ColorRole {
	if job.GetState() == "failed" {
		return m.RoleDanger
	}
	return m.RoleDefault
}

// llamacppJobFacts lists what a job is, how far it got and when it ran.
func llamacppJobFacts(w *lang.Language, job *llamacppv1.Job) []kit.Fact {
	facts := []kit.Fact{
		{Name: w.T("What"), Value: llamacppKind(w, job.GetKind())},
		{Name: w.T("Model"), Value: job.GetModel(), Code: true},
		{Name: w.T("State"), Value: llamacppStateWord(w, job.GetState()), Tone: llamacppJobTone(job)},
		{Name: w.As("progress", "Done"), Value: llamacppAmount(w, job)},
	}
	if rate := job.GetRate(); rate > 0 && job.GetState() == "running" {
		facts = append(facts, kit.Fact{Name: w.T("Speed"), Value: w.T("%s a second", w.Size(rate))})
	}
	if left := job.GetLeftSeconds(); left > 0 && job.GetState() == "running" {
		facts = append(facts, kit.Fact{Name: w.T("Time left"), Value: kit.Took(time.Duration(left) * time.Second)})
	}
	facts = append(facts,
		kit.Fact{Name: w.T("Started"), Value: llamacppSince(w, job.GetStartedUnix())},
		kit.Fact{Name: w.T("Ended"), Value: llamacppSince(w, job.GetEndedUnix())},
		kit.Fact{Name: w.T("Job"), Value: job.GetId(), Code: true},
	)
	return facts
}

// llamacppAmount says how much of its work a job did, in bytes for the jobs that move files and in units for the others.
func llamacppAmount(w *lang.Language, job *llamacppv1.Job) string {
	done, total := job.GetDone(), job.GetTotal()
	if done <= 0 && total <= 0 {
		return ""
	}
	bytes := job.GetKind() != "load" && job.GetKind() != "serve"
	if !bytes {
		if total > 0 {
			return w.T("%s of %s", w.Number(done), w.Number(total))
		}
		return w.Number(done)
	}
	if total > 0 {
		return w.T("%s of %s", w.Size(float64(done)), w.Size(float64(total)))
	}
	return w.Size(float64(done))
}

// llamacppKind says what a job does.
func llamacppKind(w *lang.Language, kind string) string {
	switch kind {
	case "install":
		return w.T("Installs the engine")
	case "download":
		return w.T("Downloads a model")
	case "use":
		return w.T("Makes a model the default")
	case "check":
		return w.T("Checks a model's files")
	case "load":
		return w.T("Loads a model")
	case "serve":
		return w.T("Starts the server")
	}
	return kind
}

// llamacppStateWord returns the word for a job's state.
func llamacppStateWord(w *lang.Language, state string) string {
	switch state {
	case "running":
		return w.T("running")
	case "paused":
		return w.T("paused")
	case "done":
		return w.T("done")
	case "failed":
		return w.T("failed")
	}
	return state
}

// llamacppJobTone returns the tone that colors a job's state.
func llamacppJobTone(job *llamacppv1.Job) core.Tone {
	switch job.GetState() {
	case "failed":
		return core.ToneError
	case "paused":
		return core.ToneWarn
	case "done":
		return core.ToneGood
	}
	return core.ToneInfo
}

// llamacppToneIf returns tone when cond is true, and the neutral tone otherwise.
func llamacppToneIf(cond bool, tone core.Tone) core.Tone {
	if cond {
		return tone
	}
	return core.ToneInfo
}

// llamacppSize returns a count of bytes in the window's language, and nothing when n is zero.
func llamacppSize(w *lang.Language, n int64) string {
	if n <= 0 {
		return ""
	}
	return w.Size(float64(n))
}

// llamacppSince returns how long ago a moment given in Unix seconds was, and nothing when unix is zero.
func llamacppSince(w *lang.Language, unix int64) string {
	if unix <= 0 {
		return ""
	}
	return kit.Since(w, time.Unix(unix, 0))
}

// llamacppMost says how many models the server keeps in memory at once.
func llamacppMost(w *lang.Language, most int32) string {
	if most <= 0 {
		return ""
	}
	return w.N(most, "%d model at once", "%d models at once", most)
}

// llamacppWatch returns follower options that tell problem why the stream broke or ended, and clear the problem once the stream
// delivers again.
func llamacppWatch(problem func(string)) icebath.FollowOptions {
	return icebath.FollowOptions{Events: func(event icebath.FollowEvent) {
		switch event.Kind {
		case icebath.FollowOpened, icebath.FollowResumed:
			problem("")
		case icebath.FollowBroke, icebath.FollowEnded:
			if event.Err != nil && !errors.Is(event.Err, context.Canceled) {
				problem(core.Said(event.Err))
			}
		}
	}}
}

// llamacppBegin starts a background job with start, then shows how far the job gets in a dialog. Closing the dialog leaves the job
// running.
func llamacppBegin(run kit.Run, nav kit.Nav, title string,
	start func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error)) {
	var job *llamacppv1.Job
	run.Do(title, func(ctx context.Context, conn core.Conn) error {
		answer, err := start(ctx, llamacppv1connect.NewLocalModelsServiceClient(conn))
		job = answer.GetJob()
		return err
	}, func() {
		if job.GetId() != "" {
			llamacppShowJob(nav, job)
		}
	})
}

// llamacppAsk asks the user to go ahead with something that downloads or installs on the host, and does it with then.
// detail is what it works on, and about says what happens.
func llamacppAsk(nav kit.Nav, title, detail, about, action string, then func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: title, Detail: detail, About: about, Action: action, Close: close,
			Run: func(context.Context) error {
				then()
				return nil
			}})
	})
}

// llamacppBest returns the title of the engine that runs best on this computer, which an install picks, and nothing when no engine
// runs here.
func llamacppBest(o *llamacppv1.OverviewResponse) string {
	for _, rung := range o.GetLadder() {
		if !rung.GetOut() {
			return kit.OneLine(cmp.Or(rung.GetTitle(), rung.GetBackend()))
		}
	}
	return ""
}

// llamacppInstall asks whether to install the engine that runs best on this computer, and installs it.
func llamacppInstall(run kit.Run, nav kit.Nav, w *lang.Language, o *llamacppv1.OverviewResponse) {
	about := w.T("icebath downloads the llama.cpp engine that runs best on this computer and installs it for the profile. " +
		"It can take a few minutes, and you can follow it in Jobs.")
	if o.GetEngine() != "" {
		about = w.T("icebath downloads the llama.cpp engine that runs best on this computer and installs it beside the engine in use. " +
			"It can take a few minutes, and you can follow it in Jobs.")
	}
	llamacppAsk(nav, w.T("Install the llama.cpp engine?"), llamacppBest(o), about, w.T("Install"), func() {
		llamacppBegin(run, nav, "llama.cpp", func(ctx context.Context, service llamacppClient) (*llamacppv1.JobResponse, error) {
			return service.Install(ctx, &llamacppv1.InstallRequest{RequestId: uuid.NewString()})
		})
	})
}

// llamacppShowJob shows one job in its own dialog.
func llamacppShowJob(nav kit.Nav, job *llamacppv1.Job) {
	nav.Ask(func(close func()) m.Node {
		return llamacppJob(llamacppJobProps{id: job.GetId(), first: job, close: close})
	})
}

// llamacppSaid tells the user the sentence an action on the local models answered with.
func llamacppSaid(app *core.App, said string) {
	if strings.TrimSpace(said) == "" {
		return
	}
	app.Notify(core.Note{Tone: core.ToneGood, Title: "llama.cpp", Text: said})
}

// llamacppSet saves value to the setting key in the window's profile, and returns the server's note about the change.
func llamacppSet(ctx context.Context, conn core.Conn, key string, value any) (string, error) {
	encoded, err := icebath.EncodeValue(value)
	if err != nil {
		return "", err
	}
	answer, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: key, Value: encoded})
	return answer.GetNote(), err
}

// llamacppLog finds the llama.cpp server's log among the logs the profile reads, and shows it in the logs view.
func llamacppLog(run kit.Run, nav kit.Nav, app *core.App, w *lang.Language, path string) {
	run.Do("llama.cpp", func(ctx context.Context, conn core.Conn) error {
		files, err := logsv1connect.NewLogsServiceClient(conn).Files(ctx, &logsv1.FilesRequest{})
		if err != nil {
			return err
		}
		for _, file := range files.GetFiles() {
			if slices.Contains(file.GetPaths(), path) {
				nav.Open("logs", file.GetName())
				return nil
			}
		}
		app.Notify(core.Note{Tone: core.ToneInfo, Title: "llama.cpp", Text: w.T("The llama.cpp server has written no log yet.")})
		return nil
	})
}

// llamacppEvents is the stream of events a package operation sends.
type llamacppEvents interface {
	Receive() (*packagesv1.Event, error)
	Close() error
}

// llamacppDrain tells each line a package operation sends, in order, and returns the operation's final result. opened is the error
// that opening the stream returned.
func llamacppDrain(w *lang.Language, stream llamacppEvents, opened error, tell func(string)) (string, error) {
	if opened != nil {
		return "", opened
	}
	defer stream.Close()
	told := ""
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		switch {
		case event.GetLine() != nil:
			tell(event.GetLine().GetText())
		case event.GetProgress() != nil:
			progress := event.GetProgress()
			if step := progress.GetStage().String() + "\x00" + progress.GetProgram(); progress.GetText() != "" && step != told {
				told = step
				tell(progress.GetText())
			}
		case event.GetStep() != nil:
			step := event.GetStep()
			tell(strings.TrimSpace(step.GetName() + ": " + step.GetDetail()))
			if !step.GetOk() && step.GetLogTail() != "" {
				tell(step.GetLogTail())
			}
		case event.GetWarning() != "":
			tell(event.GetWarning())
		case event.GetRefusal() != "":
			tell(event.GetRefusal())
		case event.GetDone() != nil:
			done := event.GetDone()
			if !done.GetOk() {
				return "", errors.New(cmp.Or(done.GetError(), w.T("The operation failed. The lines above say why.")))
			}
			return done.GetResult(), nil
		}
	}
}
