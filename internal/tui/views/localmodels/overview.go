package localmodels

import (
	"context"
	"path"
	"strings"

	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// overviewProps are the props of overviewTab.
type overviewProps struct {
	overview *llamacppv1.OverviewResponse
	again    kit.Action
	show     func(tab string) // Opens another tab
}

// overviewTab shows the engine's and the server's status, the loaded models, the running jobs and the server's computer.
var overviewTab = component.New(func(c *state.Ctx, props overviewProps) element.Node {
	env := kit.Use(c)
	d, r := desk{env}, props.overview
	server, none := r.GetServer(), r.GetEngine() == ""
	log := strings.TrimSuffix(path.Base(strings.ReplaceAll(server.GetLog(), `\`, "/")), ".log")
	actions := []kit.Action{
		{Label: kit.T("Install the engine"), Key: "i", Primary: true, Hidden: !none, Confirm: installQuestion(), Run: d.install},
		{Label: kit.T("Get a model"), Key: "a", Primary: !none, Hidden: len(r.GetModels()) > 0, Do: func() { props.show(tabCatalog) }},
		{Label: kit.T("Start the server"), Key: "s", Hidden: server.GetRunning(), Run: func(ctx context.Context) error {
			return d.control(ctx, kit.T("Start the server"), "up")
		}},
		{Label: kit.T("Restart the server"), Key: "t", Hidden: !server.GetRunning(),
			Confirm: kit.T("Restart the server? Its models are unloaded, and replies in progress that use them fail."),
			Run: func(ctx context.Context) error {
				return d.control(ctx, kit.T("Restart the server"), "restart")
			}},
		{Label: kit.T("Stop the server"), Key: "s", Tone: style.Danger, Hidden: !server.GetRunning(),
			Confirm: kit.T("Stop the server? Its models are unloaded, and replies in progress that use them fail."),
			Run: func(ctx context.Context) error {
				return d.control(ctx, kit.T("Stop the server"), "down")
			}},
		{Label: kit.T("Other servers"), Key: "n", Do: func() { env.Push(kit.T("Other servers"), serversPage("")) }},
		{Label: kit.T("Server log"), Key: "o", Hidden: log == "" || log == ".", Do: func() { env.Open("logs", log) }},
		{Label: kit.T("Settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, settingsKey) }},
		props.again,
	}
	var unready, memory, work element.Node
	if r.GetUnready() != "" {
		unready = kit.Banner(style.Warning, r.GetUnready())
	}
	if len(r.GetLoaded()) > 0 {
		memory = kit.Section(kit.T("In memory"), loadedTable(r))
	}
	if n := running(r.GetJobs()); n > 0 {
		var rows []element.Node
		for _, j := range r.GetJobs() {
			if j.GetState() == "running" {
				rows = append(rows, jobLine(j).Key(j.GetId()))
			}
		}
		work = kit.Section(kit.T("In progress"), rows...)
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: actions}, unready, scroll(
		kit.Facts(standing(r)...), memory, work,
		kit.Section(kit.T("The server's computer"), kit.Facts(computer(r)...))))
})

// standing lists the status of the engine, the server and the models.
func standing(r *llamacppv1.OverviewResponse) []kit.Fact {
	engine := kit.Fact{Label: kit.T("Engine"), Value: kit.T("No engine is installed. Models need an engine to run."), Tone: style.Warning}
	if r.GetEngine() != "" {
		engine.Value, engine.Tone = engineTitle(r, r.GetEngine()), style.Success
		if r.GetEngineVersion() != "" {
			engine.Value = kit.T("%s, build %s", engine.Value, r.GetEngineVersion())
		}
	}
	chosen := kit.T("The best engine that works here")
	if r.GetChoice() != "" && r.GetChoice() != anyEngine {
		chosen = engineTitle(r, r.GetChoice())
	}
	s := r.GetServer()
	server := kit.Fact{Label: kit.T("Server"), Value: kit.T("Stopped. Start it here before you use a model.")}
	if r.GetEnabled() {
		server.Value = kit.T("Stopped. It starts automatically when a session uses a local model.")
	}
	facts := []kit.Fact{engine, {Label: kit.T("Chosen engine"), Value: chosen}}
	if s.GetRunning() {
		server.Value, server.Tone = kit.T("Running on port %d", s.GetPort()), style.Success
		facts = append(facts, server,
			kit.Fact{Label: kit.T("Runs on"), Value: kit.T("%s, build %s", engineTitle(r, s.GetBackend()), s.GetVersion())},
			kit.Fact{Label: kit.T("Running since"), Value: moment(kit.Epoch(s.GetSinceUnix()))},
			kit.Fact{Label: kit.T("Address"), Value: s.GetAddress(), Hint: kit.T("Requests need the server's own key.")},
			kit.Fact{Label: kit.T("Process"), Value: kit.Number(s.GetPid())},
			kit.Fact{Label: kit.T("Maximum models in memory"), Value: kit.Number(s.GetMost())})
	} else {
		facts = append(facts, server)
	}
	if s.GetRestarts() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Restarts"), Tone: style.Warning,
			Value: kit.T("%d unexpected in the last 24 hours", s.GetRestarts())})
	}
	n := len(r.GetModels())
	return append(facts,
		kit.Fact{Label: kit.T("Default model"), Value: kit.Or(r.GetPrimary(), kit.T("New sessions do not start with a local model."))},
		kit.Fact{Label: kit.T("Models on disk"), Value: list(kit.N(n, "%d model", "%d models", n), size(r.GetFolderSize()))},
		kit.Fact{Label: kit.T("Models folder"), Value: r.GetFolder()},
		kit.Fact{Label: kit.T("Free disk space"), Value: size(r.GetFree())})
}

// computer lists the hardware on the server's computer that matters for running models.
func computer(r *llamacppv1.OverviewResponse) []kit.Fact {
	var facts []kit.Fact
	for _, g := range r.GetGpus() {
		memory := kit.T("shares the system memory")
		if !g.GetShared() {
			memory = size(g.GetMemory())
			if g.GetFree() > 0 {
				memory = kit.T("%s free of %s", size(g.GetFree()), size(g.GetMemory()))
			}
		}
		busy, cuda := "", ""
		if g.GetBusy() >= 0 {
			busy = kit.T("%d%% busy", g.GetBusy())
		}
		if g.GetCuda() != "" {
			cuda = kit.T("CUDA %s", g.GetCuda())
		}
		facts = append(facts, kit.Fact{Label: kit.T("GPU"), Value: list(g.GetName(), memory, busy, g.GetDriver(), cuda)})
	}
	if len(facts) == 0 {
		facts = append(facts, kit.Fact{Label: kit.T("GPU"), Value: kit.T("No GPU that an engine can use")})
	}
	if r.GetMemoryTotal() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("System memory"),
			Value: kit.T("%s free of %s", kit.Size(float64(r.GetMemoryAvailable())), size(r.GetMemoryTotal()))})
	}
	if r.GetUnified() {
		facts = append(facts, kit.Fact{Label: kit.T("Models may use"), Value: size(r.GetBudgetGpu()),
			Hint: kit.T("The GPU and the processor share the same memory.")})
	} else {
		graphics, system := "", ""
		if r.GetBudgetGpu() > 0 {
			graphics = kit.T("%s of GPU memory", size(r.GetBudgetGpu()))
		}
		if r.GetBudgetRam() > 0 {
			system = kit.T("%s of system memory", size(r.GetBudgetRam()))
		}
		facts = append(facts, kit.Fact{Label: kit.T("Models may use"), Value: list(graphics, system)})
	}
	if b := r.GetBattery(); b.GetPresent() {
		charge := kit.T("%d%%, plugged in", b.GetPercent())
		if b.GetDraining() {
			charge = kit.T("%d%%, on battery", b.GetPercent())
		}
		facts = append(facts, kit.Fact{Label: kit.T("Battery"), Value: charge})
	}
	return append(facts, kit.Fact{Label: kit.T("Processor features"), Value: strings.Join(r.GetCpu(), ", ")})
}

// loadedTable lists the models in the server's memory.
var loadedTable = component.New(func(c *state.Ctx, r *llamacppv1.OverviewResponse) element.Node {
	env := kit.Use(c)
	d := desk{env}
	return kit.Table(kit.TableProps[*llamacppv1.Loaded]{
		Label: kit.T("In memory"), Items: r.GetLoaded(), Key: (*llamacppv1.Loaded).GetId, Rows: 5,
		OnOpen: func(l *llamacppv1.Loaded) { env.Push(l.GetId(), modelPage(l.GetId())) },
		Columns: []kit.Column[*llamacppv1.Loaded]{
			{Title: kit.T("Model"), Width: style.Fr(2), Text: (*llamacppv1.Loaded).GetId},
			{Title: kit.T("State"), Width: 14, Text: func(l *llamacppv1.Loaded) string { return first(loadWords(l)) },
				Tone: func(l *llamacppv1.Loaded) style.Tone { return second(loadWords(l)) }},
			{Title: kit.T("Context"), Width: 9, Align: style.End, Text: func(l *llamacppv1.Loaded) string {
				return tokens(int64(max(l.GetGranted(), l.GetWindow())))
			}},
			{Title: kit.T("Memory"), Width: 10, Align: style.End, Text: func(l *llamacppv1.Loaded) string { return size(l.GetMemory()) }},
			{Title: kit.T("Last used"), Width: style.Fr(1), Quiet: true, Text: func(l *llamacppv1.Loaded) string {
				return kit.Ago(kit.Epoch(l.GetUsedUnix()))
			}},
		},
		Actions: func(l *llamacppv1.Loaded) []kit.Action {
			return []kit.Action{{Label: kit.T("Unload"), Key: "u", Run: func(ctx context.Context) error { return d.unload(ctx, l.GetId()) }}}
		},
	})
})

// control starts, stops or restarts the server. If the server answers with a job, control opens its page.
func (d desk) control(ctx context.Context, title, verb string) error {
	answer, err := d.runner().Control(ctx, &runnerv1.ControlRequest{Name: jobOwner, Unit: serverUnit, Verb: verb, RequestId: requestID()})
	if err != nil {
		return err
	}
	switch {
	case answer.GetRefusal() != "":
		d.env.Notify(style.Warning, title, sentences(answer.GetDone(), answer.GetRefusal(), answer.GetHint()))
	case answer.GetJob() != nil:
		d.watch(answer.GetJob())
	default:
		d.env.Notify(good, title, sentences(append([]string{answer.GetDone()}, answer.GetNotes()...)...))
	}
	return nil
}
