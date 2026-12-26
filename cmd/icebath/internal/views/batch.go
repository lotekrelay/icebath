package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	batchv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/batch/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/batch/v1/batchv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// batchView lists the profile's batch runs, which run the agent over each row in a dataset, with their rows, statistics and logs.
func batchView() View {
	return View{
		Target: "batch", Also: []string{"batches"}, Title: "Batch runs", About: "Run the agent over a dataset of prompts and keep the trajectories",
		Group: GroupAutomate, Words: "dataset jsonl rows trajectories distributions evaluation",
		Render: func(open Open) m.Node { return batchPage(open) },
	}
}

// The tabs in the batch runs view.
const (
	batchTabBatches       = "batches"
	batchTabDistributions = "distributions"
)

// batchState says in a word how a batch is doing, and the tone for its mark.
func batchState(w *lang.Language, state string) (string, core.Tone) {
	switch state {
	case "running":
		return w.T("running"), core.ToneGood
	case "stopped":
		return w.T("stopped"), core.ToneWarn
	case "done":
		return w.T("done"), core.ToneGood
	case "failed":
		return w.T("failed"), core.ToneError
	case "cut":
		return w.T("interrupted"), core.ToneWarn
	}
	return state, core.ToneInfo
}

// batchRowState says in a word how a dataset row went, and the tone for its mark.
func batchRowState(w *lang.Language, state string) (string, core.Tone) {
	switch state {
	case "running":
		return w.T("running"), core.ToneGood
	case "done":
		return w.T("done"), core.ToneGood
	case "discarded":
		return w.T("discarded"), core.ToneWarn
	case "failed":
		return w.T("failed"), core.ToneError
	case "stopped":
		return w.T("stopped"), core.ToneWarn
	}
	return state, core.ToneInfo
}

// batchProgress says how many of a batch's rows ran to an end, kept, discarded or failed, out of every row, and the tone for its mark:
// a batch that ended without keeping a single row needs attention even when its state says it is done.
func batchProgress(w *lang.Language, batch *batchv1.Batch) (string, core.Tone) {
	_, tone := batchState(w, batch.GetState())
	ran := batch.GetDone() + batch.GetSkipped() + batch.GetDiscarded() + batch.GetFailed()
	if batch.GetState() != "running" && ran > 0 && batch.GetDone()+batch.GetSkipped() == 0 && tone == core.ToneGood {
		tone = core.ToneWarn
	}
	return w.T("%[1]s of %[2]s rows", w.Number(ran), w.Number(batch.GetTotal())), tone
}

// batchUsage are the facts that tell the tokens, model calls and cost a batch or a row used.
func batchUsage(w *lang.Language, usage *batchv1.Usage) []kit.Fact {
	tokens, cache, calls := "", "", ""
	if usage.GetInput() > 0 || usage.GetOutput() > 0 {
		tokens = w.T("%[1]s in, %[2]s out", kit.Short(usage.GetInput()), kit.Short(usage.GetOutput()))
	}
	if usage.GetCacheRead() > 0 || usage.GetCacheWrite() > 0 {
		cache = w.T("%[1]s read, %[2]s written", kit.Short(usage.GetCacheRead()), kit.Short(usage.GetCacheWrite()))
	}
	if usage.GetApiCalls() > 0 {
		calls = w.Number(usage.GetApiCalls())
	}
	reasoning := ""
	if usage.GetReasoning() > 0 {
		reasoning = kit.Short(usage.GetReasoning())
	}
	return []kit.Fact{
		{Name: w.T("Tokens"), Value: tokens},
		{Name: w.T("Cache"), Value: cache},
		{Name: w.T("Reasoning tokens"), Value: reasoning},
		{Name: w.T("Model calls"), Value: calls},
		{Name: w.T("Cost"), Value: kit.Cost(usage.GetCost())},
	}
}

// batchDrillProps give the rows view, which opens instead of the tabs, its batch.
type batchDrillProps struct {
	// Batch is the batch from the last batches answer, nil once it is removed
	Batch *batchv1.Batch
	// Name is the batch's name
	Name string
	// Close goes back to the tabs
	Close func()
}

// batchPage draws the batch runs view: the batches and the toolset distributions they sample from, or one batch's rows in their
// place.
var batchPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	verb, rest, _ := strings.Cut(strings.TrimSpace(open.Argument), " ")
	first, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	tab, setTab := m.UseState(c, batchTabBatches)
	chosen, setChosen := m.UseState(c, "")
	drill, setDrill := m.UseState(c, "")
	seq, bump := m.UseUpdater(c, 0)
	ended, hear := cronEnded(c)
	listed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*batchv1.ListResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowBatches(ctx, &batchv1.ListRequest{}, each, icebath.FollowOptions{Events: hear}).Stop
	})
	batches := listed.GetBatches()
	find := func(name string) *batchv1.Batch {
		for _, batch := range batches {
			if batch.GetOptions().GetName() == name {
				return batch
			}
		}
		return nil
	}
	choose := chosen
	if choose == "" {
		switch strings.ToLower(verb) {
		case "show", "rows", "stop", "continue", "remove":
			choose = first
		case "":
		default:
			choose = verb
		}
	}
	current := find(choose)
	if current == nil && len(batches) > 0 {
		current = batches[0]
	}
	name := current.GetOptions().GetName()
	detail := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (cronFor[*batchv1.GetResponse], error) {
		if name == "" {
			return cronFor[*batchv1.GetResponse]{}, nil
		}
		answer, err := batchv1connect.NewBatchServiceClient(conn).Get(ctx, &batchv1.NameRequest{Name: name})
		return cronFor[*batchv1.GetResponse]{key: name, value: answer}, err
	}, nil, name, current.GetState(), current.GetDone(), current.GetFailed(), current.GetDiscarded(), current.GetRunning(), current.GetCompressed())

	// The rows the argument asks for open once, when the batches first arrive.
	started := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if started.Current || !ready {
			return nil
		}
		started.Current = true
		switch strings.ToLower(verb) {
		case "rows":
			if find(first) != nil {
				setDrill(first)
			}
		case "distributions":
			setTab(batchTabDistributions)
		case "start":
			nav.Ask(func(close func()) m.Node {
				return batchStarter(batchStarterProps{Listed: listed, Dataset: first, Close: close})
			})
		}
		return nil
	}, ready)

	start := func(distribution string) {
		nav.Ask(func(close func()) m.Node {
			return batchStarter(batchStarterProps{Listed: listed, Distribution: distribution, Close: close, Done: func(name string) {
				setTab(batchTabBatches)
				setChosen(name)
				bump(func(n int) int { return n + 1 })
			}})
		})
	}
	change := func(fn func(ctx context.Context, service batchv1connect.BatchServiceClient) (string, error)) {
		run.Do(w.T("Batch runs"), func(ctx context.Context, conn core.Conn) error {
			said, err := fn(ctx, batchv1connect.NewBatchServiceClient(conn))
			if err == nil {
				cronSaid(app, w.T("Batch runs"), said)
			}
			return err
		})
	}

	frame := kit.PageProps{Title: w.T("Batch runs"), Close: open.Close, Busy: run.Busy, Tab: tab, OnTab: setTab,
		Tabs: []kit.Tab{
			{ID: batchTabBatches, Title: w.T("Batches"), Count: len(batches)},
			{ID: batchTabDistributions, Title: w.T("Distributions"), Count: len(listed.GetDistributions())},
		},
		Actions: []kit.Action{
			{Key: "n", Title: w.T("start a batch"), Run: func() { start("") }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("batch") }},
		}}
	if drill != "" {
		return batchRows(batchDrillProps{Batch: find(drill), Name: drill, Close: func() { setDrill("") }})
	}
	if !ready {
		return kit.Page(frame, kit.Empty(kit.EmptyProps{Loading: ended == "", Problem: ended}))
	}
	if tab == batchTabDistributions {
		return kit.Browse(kit.BrowseProps[*batchv1.Distribution]{
			Page: frame, ID: "batch-distributions", Items: listed.GetDistributions(),
			Empty: kit.EmptyProps{Title: w.T("No distributions"),
				About: w.T("A distribution gives each batch row its toolsets by chance. Add your own under the batch settings.")},
			Row: func(distribution *batchv1.Distribution) kit.Row {
				badge := ""
				if distribution.GetOwn() {
					badge = w.T("yours")
				}
				return kit.Row{Key: distribution.GetName(), Title: distribution.GetName(), Note: kit.OneLine(distribution.GetDescription()), Badge: badge, Plain: true}
			},
			Detail: func(distribution *batchv1.Distribution) m.Node {
				chances := make([]string, 0, len(distribution.GetChances()))
				for _, chance := range distribution.GetChances() {
					chances = append(chances, w.T("%[1]s: %[2]d%%", chance.GetToolsets(), chance.GetPercent()))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, distribution.GetName(), distribution.GetDescription()),
					kit.Part(th, w.T("Toolset chances for each row"), kit.Items(th, core.ToneInfo, chances...)),
				)
			},
			Actions: func(distribution *batchv1.Distribution) []kit.Action {
				name := distribution.GetName()
				return []kit.Action{{Key: "enter", Title: w.T("start a batch with it"), Main: true, Run: func() { start(name) }}}
			},
		})
	}

	page := frame
	running := 0
	for _, batch := range batches {
		if batch.GetState() == "running" {
			running++
		}
	}
	if running > 0 {
		page.Note = w.T("%d running", running)
	}
	return m.Box(m.Props{Key: "batches-" + strconv.Itoa(seq), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*batchv1.Batch]{
		Page: page, ID: "batches", Items: batches, Choose: choose,
		Chosen: func(batch *batchv1.Batch) { setChosen(batch.GetOptions().GetName()) },
		Empty: kit.EmptyProps{Title: w.T("No batch runs"),
			About:  w.T("A batch runs the agent on each prompt in a JSONL dataset and keeps every trajectory, for evaluation or training data."),
			Action: &kit.Action{Title: w.T("Start a batch"), Run: func() { start("") }}},
		Row: func(batch *batchv1.Batch) kit.Row {
			state, _ := batchState(w, batch.GetState())
			progress, tone := batchProgress(w, batch)
			return kit.Row{Key: batch.GetOptions().GetName(), Title: batch.GetOptions().GetName(), Note: cronJoin(progress, kit.Cost(batch.GetUsage().GetCost())),
				Badge: state, Tone: tone, Busy: batch.GetState() == "running", Find: batch.GetOptions().GetDataset()}
		},
		Detail: func(batch *batchv1.Batch) m.Node {
			var got *batchv1.GetResponse
			if detail.Value.key == batch.GetOptions().GetName() {
				got = detail.Value.value
			}
			return batchDetail(batchDetailProps{Batch: batch, Got: got})
		},
		Actions: func(batch *batchv1.Batch) []kit.Action {
			name := batch.GetOptions().GetName()
			acts := []kit.Action{{Key: "enter", Title: w.T("rows"), Main: true, Run: func() { setDrill(name) }}}
			for _, verb := range batch.GetActions() {
				switch verb {
				case "stop":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("stop"), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop %s?", name), Action: w.T("Stop"), Close: close,
								About: w.T("Rows that are done stay done, and the rows that run stop within 45 seconds. You can continue the batch later."),
								Run: func(context.Context) error {
									answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*batchv1.ChangeResponse, error) {
										return batchv1connect.NewBatchServiceClient(conn).Stop(ctx, &batchv1.ChangeRequest{Name: name, RequestId: uuid.NewString()})
									})
									if err == nil {
										cronSaid(app, w.T("Batch runs"), answer.GetMessage())
									}
									return err
								}})
						})
					}})
				case "continue":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("continue"), Run: func() {
						change(func(ctx context.Context, service batchv1connect.BatchServiceClient) (string, error) {
							answer, err := service.Continue(ctx, &batchv1.ChangeRequest{Name: name, RequestId: uuid.NewString()})
							return w.T("%s continues, skipping the rows that are done.", answer.GetBatch().GetOptions().GetName()), err
						})
					}})
				case "remove":
					acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", name), Danger: true, Action: w.T("Remove"), Close: close,
								About: w.T("Its output files, its trajectories and every row's session are deleted with it."),
								Run: func(context.Context) error {
									answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*batchv1.ChangeResponse, error) {
										return batchv1connect.NewBatchServiceClient(conn).Remove(ctx, &batchv1.ChangeRequest{Name: name, RequestId: uuid.NewString()})
									})
									if err == nil {
										cronSaid(app, w.T("Batch runs"), answer.GetMessage())
									}
									return err
								}})
						})
					}})
				}
			}
			log := ""
			if detail.Value.key == name {
				log = strings.Join(detail.Value.value.GetLog(), "\n")
			}
			acts = append(acts, kit.Action{Key: "o", Title: w.T("log"), Off: off(log == "", w.T("The batch has written no log yet.")), Run: func() {
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Log for %s", name), Text: log, Close: close})
				})
			}})
			if compression := batch.GetCompression(); compression != "" {
				acts = append(acts, kit.Action{Title: w.T("compression job"), Run: func() { nav.Open("trajectory", compression) }})
			}
			folder := batch.GetFolder()
			acts = append(acts, kit.Action{Key: "c", Title: w.T("copy the folder"), Quiet: true, Off: off(folder == "", w.T("The batch has no folder yet.")),
				Run: func() {
					clip.Copy(folder)
					cronSaid(app, w.T("Copied"), w.T("Copied %s.", kit.Tilde(folder)))
				}})
			return acts
		},
	}))
})

// batchDetailProps give the detail pane for one batch its data.
type batchDetailProps struct {
	// Batch is the batch, and Got its statistics and log as last read, nil until they are read
	Batch *batchv1.Batch
	Got   *batchv1.GetResponse
}

// batchDetail draws what a batch is and how far it got: its progress, its usage, the options it runs with, the statistics for its
// trajectories, and its newest log lines.
var batchDetail = m.Component(func(c *m.Ctx, p batchDetailProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	batch, options := p.Batch, p.Batch.GetOptions()
	state, _ := batchState(w, batch.GetState())
	progress, tone := batchProgress(w, batch)
	if batch.GetReason() != "" {
		state = cronJoin(state, batch.GetReason())
	}
	count := func(n int32) string {
		if n <= 0 {
			return ""
		}
		return w.Number(n)
	}
	kept := ""
	if n := batch.GetDone() + batch.GetSkipped(); n > 0 || batch.GetState() != "running" {
		kept = w.Number(n)
		if batch.GetSkipped() > 0 {
			kept = w.T("%[1]s, %[2]s of them from an earlier run", kept, w.Number(batch.GetSkipped()))
		}
	}
	parts := ""
	if batch.GetBatches() > 0 {
		parts = w.T("%[1]s of %[2]s", w.Number(batch.GetBatchesDone()), w.Number(batch.GetBatches()))
	}
	where := w.T("Another icebath process")
	if batch.GetHere() {
		where = w.T("This icebath process")
	}
	if batch.GetState() != "running" {
		where = ""
	}
	toolsets := options.GetDistribution()
	if options.GetRestricted() {
		toolsets = cmp.Or(strings.Join(options.GetToolsets(), ", "), w.T("None"))
	}
	model := strings.TrimSpace(options.GetProvider() + " " + options.GetModel())
	timeout := ""
	if options.GetRowTimeout() > 0 {
		timeout = w.Span(time.Duration(options.GetRowTimeout()) * time.Second)
	}
	retries := ""
	if options != nil && options.Retries != nil {
		retries = w.Number(options.GetRetries())
	}
	reasoning, compress := "", ""
	if options != nil && options.RequireReasoning != nil {
		reasoning = w.OnOff(options.GetRequireReasoning())
	}
	if options != nil && options.Compress != nil {
		compress = w.OnOff(options.GetCompress())
	}
	facts := []kit.Fact{
		{Name: w.T("State"), Value: w.Capital(state), Tone: tone},
		{Name: w.T("Progress"), Value: progress},
		{Name: w.T("Kept rows"), Value: kept},
		{Name: w.T("Running rows"), Value: count(batch.GetRunning())},
		{Name: w.T("Failed rows"), Value: count(batch.GetFailed()), Tone: core.ToneError},
		{Name: w.T("Discarded rows"), Value: count(batch.GetDiscarded()), Tone: core.ToneWarn},
		{Name: w.T("Sub-batches"), Value: parts},
		{Name: w.T("Started"), Value: cronAt(w, batch.GetStarted())},
		{Name: w.T("Ended"), Value: cronAt(w, batch.GetEnded())},
		{Name: w.T("Took"), Value: runsTook(batch.GetStarted(), batch.GetEnded())},
		{Name: w.T("Runs in"), Value: where},
	}
	facts = append(facts, batchUsage(w, batch.GetUsage())...)
	facts = append(facts,
		kit.Fact{Name: w.T("Dataset"), Value: kit.Tilde(options.GetDataset()), Code: true},
		kit.Fact{Name: w.T("Folder"), Value: kit.Tilde(batch.GetFolder()), Code: true},
		kit.Fact{Name: w.T("Trajectories"), Value: kit.Tilde(batch.GetTrajectories()), Code: true},
		kit.Fact{Name: w.T("Compressed"), Value: kit.Tilde(batch.GetCompressed()), Code: true},
		kit.Fact{Name: w.T("Compression job"), Value: batch.GetCompression(), Code: true},
	)
	settings := []kit.Fact{
		{Name: w.T("Workers"), Value: count(options.GetWorkers())},
		{Name: w.T("Rows per worker"), Value: count(options.GetBatchSize())},
		{Name: w.T("Toolsets"), Value: toolsets},
		{Name: w.T("Turns per row"), Value: count(options.GetMaxTurns())},
		{Name: w.T("Model"), Value: model},
		{Name: w.T("Reasoning"), Value: options.GetEffort()},
		{Name: w.T("Speed"), Value: options.GetSpeed()},
		{Name: w.T("Rows at most"), Value: count(options.GetMaxSamples())},
		{Name: w.T("Row time limit"), Value: timeout},
		{Name: w.T("Retries"), Value: retries},
		{Name: w.T("Needs reasoning"), Value: reasoning},
		{Name: w.T("Compresses"), Value: compress},
		{Name: w.T("Prefill"), Value: kit.Tilde(options.GetPrefill()), Code: true},
		{Name: w.T("Writable"), Value: strings.Join(options.GetWritable(), ", "), Code: true},
	}
	// The three sheets share one name column, so their values start in one column.
	var trajectories []kit.Fact
	var tools []string
	if stats := p.Got.GetStatistics(); stats != nil {
		for _, tool := range stats.GetTools() {
			tools = append(tools, w.T("%[1]s: %[2]s calls, %[3]s%% worked", tool.GetName(), w.Number(tool.GetCount()), w.Number(tool.GetSuccessRate())))
		}
		turns := ""
		if stats.GetAssistantTurns() > 0 {
			turns = w.T("%[1]s, %[2]s with reasoning and %[3]s without", w.Number(stats.GetAssistantTurns()), w.Number(stats.GetWithReasoning()),
				w.Number(stats.GetWithoutReasoning()))
		}
		took := ""
		if stats.GetDurationSeconds() > 0 {
			took = kit.Took(time.Duration(stats.GetDurationSeconds() * float64(time.Second)))
		}
		trajectories = append([]kit.Fact{
			{Name: w.T("Turns"), Value: turns},
			{Name: w.T("Without reasoning"), Value: count(stats.GetDiscarded()), Tone: core.ToneWarn},
			{Name: w.T("Wall time"), Value: took},
		}, batchUsage(w, stats.GetUsage())...)
	}
	width := kit.FactsWidth(facts, settings, trajectories)
	var statistics, log m.Node
	if trajectories != nil {
		statistics = kit.Part(th, w.T("Trajectories"), kit.FactsWide(trajectories, width), kit.Items(th, core.ToneInfo, tools...))
	}
	if lines := p.Got.GetLog(); len(lines) > 0 {
		log = kit.Part(th, w.T("Newest log lines"), kit.Block(th, strings.Join(lines[max(0, len(lines)-12):], "\n")))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, options.GetName(), kit.Tilde(options.GetDataset())),
		kit.FactsWide(facts, width),
		kit.Part(th, w.T("Runs with"), kit.FactsWide(settings, width)),
		kit.Part(th, w.T("Instructions"), kit.Quiet(th, options.GetInstructions())),
		statistics,
		log,
	)
})

// batchRowsPage is how many rows one read asks for.
const batchRowsPage = 200

// batchRows draws one batch's rows in dataset order, narrowed to one state by its tabs, page by page.
var batchRows = m.Component(func(c *m.Ctx, p batchDrillProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	state, setState := m.UseState(c, "")
	pages, setPages := m.UseState(c, 1)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*batchv1.RowsResponse, error) {
		service := batchv1connect.NewBatchServiceClient(conn)
		all := &batchv1.RowsResponse{}
		for page := range pages {
			answer, err := service.Rows(ctx, &batchv1.RowsRequest{Name: p.Name, State: state, Offset: int32(page * batchRowsPage), Limit: batchRowsPage})
			if err != nil {
				return nil, err
			}
			all.Rows, all.Total = append(all.Rows, answer.GetRows()...), answer.GetTotal()
			if len(answer.GetRows()) < batchRowsPage {
				break
			}
		}
		return all, nil
	}, nil, p.Name, state, pages, p.Batch.GetDone(), p.Batch.GetFailed(), p.Batch.GetDiscarded(), p.Batch.GetRunning(), p.Batch.GetState())
	rows := listed.Value.GetRows()
	total := int(listed.Value.GetTotal())
	tab := cmp.Or(state, "all")
	// The note counts the rows in the tab, and how many of them are listed while more wait to be read.
	count := w.N(total, "%d row", "%d rows", total)
	if len(rows) < total {
		count = w.T("%[1]s of %[2]s rows", w.Number(len(rows)), w.Number(total))
	}
	page := kit.PageProps{Title: w.T("Rows"), Note: cronJoin(p.Name, count), Close: p.Close,
		Busy: listed.Loading && listed.Ready, Tab: tab,
		OnTab: func(id string) {
			if id == "all" {
				id = ""
			}
			setState(id)
			setPages(1)
		},
		Tabs: []kit.Tab{
			{ID: "all", Title: w.T("All")},
			{ID: "running", Title: w.T("Running"), Count: int(p.Batch.GetRunning())},
			{ID: "done", Title: w.As("state", "Done")},
			{ID: "failed", Title: w.T("Failed"), Count: int(p.Batch.GetFailed())},
			{ID: "discarded", Title: w.T("Discarded"), Count: int(p.Batch.GetDiscarded())},
			{ID: "stopped", Title: w.T("Stopped")},
		},
		Actions: []kit.Action{{Key: "m", Title: w.T("more rows"), Off: off(len(rows) >= total, w.T("Every row is listed.")), Run: func() { setPages(pages + 1) }}}}
	return m.Box(m.Props{Key: "batch-rows-" + tab, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*batchv1.Row]{
		Page: page, ID: "batch-rows", Items: rows,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No rows here"),
			About: w.T("Rows show here once the batch reaches them.")},
		Row: func(row *batchv1.Row) kit.Row {
			word, tone := batchRowState(w, row.GetState())
			return kit.Row{Key: strconv.Itoa(int(row.GetIndex())), Title: w.T("Line %d", row.GetIndex()+1), Note: kit.OneLine(cmp.Or(row.GetError(), row.GetPrompt())),
				Badge: word, Tone: tone, Busy: row.GetState() == "running", Find: row.GetPrompt() + " " + row.GetSession()}
		},
		Detail: func(row *batchv1.Row) m.Node {
			word, tone := batchRowState(w, row.GetState())
			ending := ""
			switch {
			case row.GetCompleted():
				ending = w.T("With a final answer")
			case row.GetPartial():
				ending = w.T("At the turn limit")
			}
			attempts := ""
			if row.GetAttempts() > 1 {
				attempts = w.Number(row.GetAttempts())
			}
			calls := ""
			if row.GetToolCalls() > 0 {
				calls = w.Number(row.GetToolCalls())
			}
			facts := []kit.Fact{
				{Name: w.T("State"), Value: w.Capital(word), Tone: tone},
				{Name: w.T("Why"), Value: row.GetError(), Tone: core.ToneError},
				{Name: w.T("Ended"), Value: ending},
				{Name: w.T("Attempts"), Value: attempts},
				{Name: w.T("Started"), Value: cronAt(w, row.GetStarted())},
				{Name: w.T("Took"), Value: runsTook(row.GetStarted(), row.GetEnded())},
				{Name: w.T("Tool calls"), Value: calls},
				{Name: w.T("Toolsets"), Value: strings.Join(row.GetToolsets(), ", ")},
			}
			facts = append(facts, batchUsage(w, row.GetUsage())...)
			facts = append(facts,
				kit.Fact{Name: w.T("Session"), Value: row.GetSession(), Code: true},
				kit.Fact{Name: w.As("noun", "Run"), Value: row.GetRun(), Code: true},
			)
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, w.T("Line %d", row.GetIndex()+1), p.Name),
				kit.Facts(facts),
				kit.Part(th, w.T("Prompt"), kit.Quiet(th, row.GetPrompt())),
			)
		},
		Actions: func(row *batchv1.Row) []kit.Action {
			session, ran := row.GetSession(), row.GetRun()
			return []kit.Action{
				{Key: "enter", Title: w.T("open its session"), Main: true, Off: off(session == "", w.T("The row has no session yet.")),
					Run: func() { nav.Session(session) }},
				{Key: "o", Title: w.T("show its run"), Off: off(ran == "", w.T("The row has no run yet.")), Run: func() { nav.Open("runs", ran) }},
			}
		},
	}))
})

// batchStarterProps describe the form that starts a batch.
type batchStarterProps struct {
	// Listed is the last answer the batches stream sent, with the default options and the distributions
	Listed *batchv1.ListResponse
	// Dataset and Distribution are the values the form shows when it opens
	Dataset, Distribution string
	// Done hears the name of the batch that started
	Done func(name string)
	// Close closes the form
	Close func()
}

// batchStarter draws the form that starts a batch: the dataset, then every option a batch takes, folded under more options, with the
// profile's defaults as hints.
var batchStarter = m.Component(func(c *m.Ctx, p batchStarterProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	models := cronModels(c)
	toolsets := cronToolsetOptions(c)
	defaults := p.Listed.GetDefaults()
	hint := func(n int32, fallback string) string {
		if n > 0 {
			return w.T("%s by default", w.Number(n))
		}
		return fallback
	}
	distributions := []kit.Option{{Value: "", Title: w.T("Default"), About: defaults.GetDistribution()}}
	for _, distribution := range p.Listed.GetDistributions() {
		distributions = append(distributions, kit.Option{Value: distribution.GetName(), Title: distribution.GetName(),
			About: kit.OneLine(distribution.GetDescription())})
	}
	modelOptions := []kit.Option{{Value: "", Title: w.T("Default"), About: strings.TrimSpace(defaults.GetProvider() + " " + defaults.GetModel())}}
	for _, model := range models {
		modelOptions = append(modelOptions, kit.Option{Value: model.provider + "\x00" + model.id, Title: model.title, About: model.about, Group: model.group})
	}
	defaulted := func(options ...kit.Option) []kit.Option {
		return append([]kit.Option{{Value: "", Title: w.T("Default")}}, options...)
	}
	onOff := defaulted(kit.Option{Value: "on", Title: w.T("On")}, kit.Option{Value: "off", Title: w.T("Off")})
	retries := w.T("The profile's setting")
	if defaults != nil && defaults.Retries != nil {
		retries = w.T("%s by default", w.Number(defaults.GetRetries()))
	}
	timeout := w.T("The profile's row time limit")
	if defaults.GetRowTimeout() > 0 {
		timeout = cronLength(int64(defaults.GetRowTimeout()))
	}
	fields := []cronField{
		{Field: kit.Field{Key: "dataset", Label: w.T("Dataset"), Value: p.Dataset, Hint: "~/data/prompts.jsonl", Needed: true,
			Help: w.T("A JSONL file on the host, with a prompt object on each line.")}},
		{Field: kit.Field{Key: "name", Label: w.T("Name"), Hint: w.T("Named after the dataset"),
			Help: w.T("The batch and its folder take this name.")}},
		{Field: kit.Field{Key: "workers", Label: w.T("Workers"), Hint: hint(defaults.GetWorkers(), w.T("The profile's setting")),
			Help: w.T("How many rows run at the same time.")}},
		{Field: kit.Field{Key: "samples", Label: w.T("Rows at most"), Hint: w.T("Every row"), Help: w.T("Runs only this many rows from the start of the dataset.")}},
		{Field: kit.Field{Key: "distribution", Label: w.T("Toolset distribution"), Kind: kit.FieldChoice, Options: distributions, Value: p.Distribution,
			Hint: w.T("Default"), Help: w.T("Gives each row its toolsets by chance.")}, More: true},
		{Field: kit.Field{Key: "restricted", Label: w.T("Give every row the same toolsets instead"), Kind: kit.FieldToggle, Value: "false"}, More: true},
		{Field: kit.Field{Key: "toolsets", Label: w.T("Toolsets"), Options: toolsets}, Many: true, More: true,
			When: func(values map[string]string) bool { return values["restricted"] == "true" }},
		{Field: kit.Field{Key: "size", Label: w.T("Rows per worker"), Hint: hint(defaults.GetBatchSize(), w.T("The profile's setting"))}, More: true},
		{Field: kit.Field{Key: "turns", Label: w.T("Turns per row"), Hint: hint(defaults.GetMaxTurns(), w.T("The profile's setting"))}, More: true},
		{Field: kit.Field{Key: "model", Label: w.T("Model"), Kind: kit.FieldChoice, Options: modelOptions, Hint: w.T("Default")}, Custom: true, More: true},
		{Field: kit.Field{Key: "effort", Label: w.T("Reasoning effort"), Kind: kit.FieldChoice, Hint: cmp.Or(defaults.GetEffort(), w.T("Default"))},
			Custom: true, More: true,
			Choices: func(values map[string]string) []kit.Option {
				var efforts []kit.Option
				for _, model := range models {
					if model.provider+"\x00"+model.id == values["model"] {
						for _, effort := range model.efforts {
							efforts = append(efforts, kit.Option{Value: effort, Title: effort})
						}
					}
				}
				return defaulted(efforts...)
			}},
		{Field: kit.Field{Key: "speed", Label: w.T("Speed"), Kind: kit.FieldChoice, Hint: cmp.Or(defaults.GetSpeed(), w.T("Default")), Options: defaulted(
			kit.Option{Value: "normal", Title: w.T("Normal")}, kit.Option{Value: "slow", Title: w.T("Slow")},
			kit.Option{Value: "fast", Title: w.T("Fast")}, kit.Option{Value: "ultrafast", Title: w.T("Ultrafast")})}, More: true},
		{Field: kit.Field{Key: "instructions", Label: w.T("Instructions"), Kind: kit.FieldLong, Value: defaults.GetInstructions(),
			Help: w.T("More system instructions for every row. The saved trajectories leave them out.")}, More: true},
		{Field: kit.Field{Key: "prefill", Label: w.T("Prefill"), Hint: cmp.Or(defaults.GetPrefill(), "~/data/prefill.json"),
			Help: w.T("A JSON file with messages to put before every model call.")}, More: true},
		{Field: kit.Field{Key: "timeout", Label: w.T("Row time limit"), Hint: timeout, Help: w.T("Seconds, or a duration such as 10m.")}, More: true},
		{Field: kit.Field{Key: "retries", Label: w.T("Retries"), Hint: retries, Help: w.T("How often a failed row is tried again.")}, More: true},
		{Field: kit.Field{Key: "reasoning", Label: w.T("Keep only rows with reasoning"), Kind: kit.FieldChoice, Options: onOff, Hint: w.T("Default")},
			More: true},
		{Field: kit.Field{Key: "compress", Label: w.T("Compress the trajectories at the end"), Kind: kit.FieldChoice, Options: onOff, Hint: w.T("Default")},
			More: true},
		{Field: kit.Field{Key: "writable", Label: w.T("Writable folders"), Value: strings.Join(defaults.GetWritable(), ", "), Hint: "~/notes, ~/drafts",
			Help: w.T("Folders rows may change without asking, besides their own folder, separated by commas.")}, More: true},
	}
	return cronForm(cronFormProps{
		Title: w.T("Start a batch"), Action: w.T("Start"), Fields: fields, Close: p.Close,
		About: w.T("The agent answers each prompt in the dataset in its own session, and the batch keeps each trajectory."),
		Submit: func(_ context.Context, values map[string]string) error {
			number := func(key, label string) (int32, error) {
				given := strings.TrimSpace(values[key])
				if given == "" {
					return 0, nil
				}
				n, err := strconv.ParseInt(given, 10, 32)
				if err != nil || n < 0 {
					return 0, errors.New(w.T("%s takes a whole number, such as 10.", label))
				}
				return int32(n), nil
			}
			options := &batchv1.Options{Name: strings.TrimSpace(values["name"]), Dataset: strings.TrimSpace(values["dataset"]),
				Distribution: values["distribution"], Restricted: values["restricted"] == "true", Effort: strings.TrimSpace(values["effort"]),
				Speed: values["speed"], Instructions: strings.TrimSpace(values["instructions"]), Prefill: strings.TrimSpace(values["prefill"]),
				Writable: cronSplit(values["writable"])}
			if options.Restricted {
				options.Toolsets = cronSplit(values["toolsets"])
			}
			if provider, model, found := strings.Cut(values["model"], "\x00"); found {
				options.Provider, options.Model = provider, model
			} else {
				options.Model = strings.TrimSpace(values["model"])
			}
			var err error
			if options.Workers, err = number("workers", w.T("Workers")); err != nil {
				return err
			}
			if options.MaxSamples, err = number("samples", w.T("Rows at most")); err != nil {
				return err
			}
			if options.BatchSize, err = number("size", w.T("Rows per worker")); err != nil {
				return err
			}
			if options.MaxTurns, err = number("turns", w.T("Turns per row")); err != nil {
				return err
			}
			if strings.TrimSpace(values["retries"]) != "" {
				retries, err := number("retries", w.T("Retries"))
				if err != nil {
					return err
				}
				options.Retries = &retries
			}
			seconds, ok := cronSeconds(values["timeout"])
			if !ok {
				return errors.New(w.T("Write the row time limit as seconds or as a duration, such as 600 or 10m."))
			}
			options.RowTimeout = int32(seconds)
			switch values["reasoning"] {
			case "on":
				options.RequireReasoning = new(true)
			case "off":
				options.RequireReasoning = new(false)
			}
			switch values["compress"] {
			case "on":
				options.Compress = new(true)
			case "off":
				options.Compress = new(false)
			}
			answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*batchv1.BatchResponse, error) {
				return batchv1connect.NewBatchServiceClient(conn).Start(ctx, &batchv1.StartRequest{Options: options, RequestId: uuid.NewString()})
			})
			if err != nil {
				return err
			}
			name := answer.GetBatch().GetOptions().GetName()
			cronSaid(app, w.T("Batch runs"), w.T("Started %s.", name))
			if p.Done != nil {
				p.Done(name)
			}
			return nil
		},
	})
})
