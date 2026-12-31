package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1/batchv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/jobs"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// batchOwner is the service whose background jobs are the batches. A batch's name is its job's ID.
const batchOwner = "batches"

// batches is the page of agent runs over a dataset, and of the training data they and the conversations leave.
var batches = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "batches")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case v.Target == "trajectory":
			show("data")
		default:
			show("batches")
		}
	})
	return ui.Parts("Batches", state.Bind(at, show),
		ui.Part{ID: "batches", Label: "Batches", Content: batchList(v)},
		ui.Part{ID: "data", Label: "Training data", Content: training()},
		settingsform.Part("batches", v))
})

// openedBatch is a dialog of the Batches page: what it does, and the batch it is about.
type openedBatch struct {
	what string
	job  *runnerv1.Job
}

var batchList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, controls := link.Words(c), jobs.Use(c)
	dialogs, open := state.UseState(c, openedBatch{})
	shut := func() { open(openedBatch{}) }
	data := jobs.Follow(c, batchOwner)
	all, _ := data.Value()
	seen := strings.Builder{}
	for _, j := range all {
		seen.WriteString(j.GetId() + "\n")
	}
	want := useAimed(c, v, seen.String(), func(wanted string) (string, string) {
		for _, j := range all {
			if j.GetId() == wanted {
				return j.GetId(), first(j.GetTitle())
			}
		}
		return "", ""
	})
	add := ui.Can("New batch", "n", func() { open(openedBatch{what: "start"}) })
	page := []ui.Command{add, ui.UseInBrowser(c, "Every option", "w", "batches", "")}
	var dialog element.Node
	switch dialogs.what {
	case "start":
		dialog = batchForm(batchFormProps{shut: shut, made: want})
	case "rows":
		dialog = rows(rowsProps{job: dialogs.job, shut: shut})
	}
	return ui.Show(data, func(all []*runnerv1.Job) element.Node {
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, ui.Browse(ui.Browser[*runnerv1.Job]{Label: "Batches", Items: all, Key: (*runnerv1.Job).GetId, Row: jobs.Row, Page: page,
			Commands: func(j *runnerv1.Job) []ui.Command {
				return append([]ui.Command{ui.Can("Its rows", "v", func() { open(openedBatch{"rows", j}) })}, controls.Commands(j)...)
			},
			Detail: func(j *runnerv1.Job) element.Node { return batchDetail(batchProps{words, j}) },
			Empty:  ui.Empty("No batch yet", "A batch has the agent answer every row of a dataset, and keeps each answer with its steps as training data.", add),
		}), dialog)
	})
})

type batchProps struct {
	words *lang.Language
	job   *runnerv1.Job
}

// batchDetail shows how a batch goes, with the statistics and the log that its job does not carry.
var batchDetail = component.New(func(c *state.Ctx, p batchProps) element.Node {
	words, name := p.words, p.job.GetId()
	record, _ := icebath.BatchOf(p.job)
	more := link.Load(c, func(ctx context.Context, conn link.Conn) (*batchv1.GetResponse, error) {
		return batchv1connect.NewBatchServiceClient(conn).Get(ctx, &batchv1.GetRequest{Name: name})
	}, name, p.job.GetState(), p.job.GetDone(), p.job.GetPhase())
	var next element.Node
	if r := record; r.GetFailed() > 0 && !jobs.Running(p.job) {
		text := words.N(int(r.GetFailed()), "One row failed.", "%d rows failed.", int(r.GetFailed())) + " Its rows say why (v)."
		if p.job.GetResumable() {
			text += " Resume runs the failed ones again (u)."
		}
		next = ui.Status(ui.Attention, text)
	}
	return stack(next, jobs.Detail(words, p.job), ui.Show(more, func(r *batchv1.GetResponse) element.Node {
		var parts []element.Node
		if s := r.GetStatistics(); s != nil {
			var facts sheet
			facts.add("Replies", words.Number(int(s.GetAssistantTurns())), words.N(int(s.GetWithReasoning()), "One with reasoning", "%d with reasoning", int(s.GetWithReasoning())))
			for _, t := range s.GetTools() {
				state := ui.Plain
				if t.GetFailure() > 0 {
					state = ui.Attention
				}
				facts.mark(state, t.GetName(), words.N(int(t.GetCount()), "One call", "%d calls", int(t.GetCount())), fmt.Sprintf("%.0f%% worked", t.GetSuccessRate()))
			}
			parts = append(parts, part("What the rows did", ui.Sheet(facts...)))
		}
		if len(r.GetLog()) > 0 {
			const most = 30
			parts = append(parts, part("The end of its log", prose(strings.Join(r.GetLog()[max(0, len(r.GetLog())-most):], "\n"))))
		}
		return stack(parts...)
	}))
})

// rowsPage is how many rows of a batch show at once.
const rowsPage = 200

type rowsProps struct {
	job  *runnerv1.Job
	shut func()
}

// rows is a dialog with the rows of a batch, each with what the agent answered.
var rows = component.New(func(c *state.Ctx, p rowsProps) element.Node {
	return reading("Rows of "+first(p.job.GetTitle()), p.shut, func() element.Node { return rowList(p) })
})

var rowList = component.New(func(c *state.Ctx, p rowsProps) element.Node {
	words, chat, name := link.Words(c), useChat(c), p.job.GetId()
	offset, move := state.UseState(c, 0)
	only, setOnly := state.UseState(c, "")
	page := link.Load(c, func(ctx context.Context, conn link.Conn) (*batchv1.RowsResponse, error) {
		return batchv1connect.NewBatchServiceClient(conn).Rows(ctx, &batchv1.RowsRequest{Name: name, State: only, Offset: int32(offset), Limit: rowsPage})
	}, name, only, offset)
	state.UseInterval(c, readEvery, page.Reload)
	return ui.Show(page, func(r *batchv1.RowsResponse) element.Node {
		turn := ui.Can("Failed rows only", "f", func() { setOnly("failed"); move(0) })
		if only != "" {
			turn = ui.Can("Every row", "f", func() { setOnly(""); move(0) })
		}
		older, newer := ui.Can("Next rows", "n", func() { move(offset + rowsPage) }), ui.Can("Rows before", "b", func() { move(max(offset-rowsPage, 0)) })
		older.Disabled, newer.Disabled = offset+rowsPage >= int(r.GetTotal()), offset == 0
		bar := []ui.Command{turn}
		if r.GetTotal() > rowsPage {
			bar = append(bar, newer, older)
		}
		empty := ui.Empty("No row ran yet", "Each row is here once it started.", ui.Can("Close", "", p.shut))
		if only != "" {
			empty = ui.Empty("No row failed", "Every row that ended has an answer, or was left out for having no reasoning.", ui.Can("Every row", "", func() { setOnly("") }))
		}
		return ui.Page([]element.Node{ui.Quiet(words.N(int(r.GetTotal()), "One row", "%d rows", int(r.GetTotal()))), ui.Buttons(false, bar...)}, ui.Browse(ui.Browser[*batchv1.Row]{Label: "Rows", Items: r.GetRows(), Page: bar,
			Key: func(r *batchv1.Row) string { return strconv.Itoa(int(r.GetIndex())) },
			Row: func(r *batchv1.Row) ui.Row {
				return ui.Row{State: marks[r.GetState()], Name: strconv.Itoa(int(r.GetIndex())+1) + "  " + first(r.GetPrompt()), Status: r.GetState()}
			},
			Commands: func(r *batchv1.Row) []ui.Command {
				if r.GetSession() == "" {
					return nil
				}
				return []ui.Command{ui.Can("Open the conversation", "o", func() { p.shut(); chat(r.GetSession()) })}
			},
			Detail: func(r *batchv1.Row) element.Node {
				var why element.Node
				if r.GetError() != "" {
					why = ui.Status(cmp.Or(marks[r.GetState()], ui.Attention), reveal(r.GetError()))
				}
				var facts sheet
				facts.add("Took", took(words, r.GetStarted(), r.GetEnded()))
				facts.add("Tries", strconv.Itoa(int(r.GetAttempts())))
				facts.add("Tool calls", words.Number(int(r.GetToolCalls())))
				facts.add("Toolsets", strings.Join(r.GetToolsets(), ", "))
				facts.add("Used", spent(words, r.GetUsage().GetInput(), r.GetUsage().GetOutput(), r.GetUsage().GetCost()))
				if r.GetPartial() {
					facts.mark(ui.Attention, "Ended early", "It reached the limit of model calls")
				}
				return stack(why, part("The row", prose(r.GetPrompt())), ui.Sheet(facts...),
					part("What it said", said(spoken{session: r.GetSession(), source: "batch", active: r.GetState() == "running"})))
			},
			Empty: empty}))
	})
})

type batchFormProps struct {
	shut func()
	made func(name string)
}

// lot is a batch while the person writes it.
type lot struct {
	dataset, name, distribution string
	size, workers, turns, most  int32
	compress, reasoning         bool
	model                       model
}

// batchForm starts a batch from the options the server gives.
var batchForm = component.New(func(c *state.Ctx, p batchFormProps) element.Node {
	options := link.Load(c, func(ctx context.Context, conn link.Conn) (*batchv1.StartOptionsResponse, error) {
		return batchv1connect.NewBatchServiceClient(conn).StartOptions(ctx, &batchv1.StartOptionsRequest{})
	})
	return dialog("New batch", p.shut, func() element.Node {
		return ui.Show(options, func(o *batchv1.StartOptionsResponse) element.Node { return lotForm(lotProps{p, o}) })
	})
})

type lotProps struct {
	batchFormProps
	offered *batchv1.StartOptionsResponse
}

var lotForm = component.New(func(c *state.Ctx, p lotProps) element.Node {
	d := p.offered.GetDefaults()
	start := link.Do(c, link.Act[lot]{Name: "Start the batch", Call: func(ctx context.Context, conn link.Conn, v lot) (link.Outcome, error) {
		done, err := batchv1connect.NewBatchServiceClient(conn).Start(ctx, &batchv1.StartRequest{RequestId: rand.Text(), Options: &batchv1.Options{Name: strings.TrimSpace(v.name), Dataset: strings.TrimSpace(v.dataset),
			Distribution: v.distribution, BatchSize: v.size, Workers: v.workers, MaxTurns: v.turns, MaxSamples: v.most, Compress: &v.compress, RequireReasoning: &v.reasoning, Provider: v.model.provider, Model: v.model.name}})
		if err != nil {
			return quoted(err, map[string]string{"dataset": v.dataset, "name": v.name})
		}
		p.shut()
		p.made(done.GetJob().GetId())
		return link.Outcome{}, nil
	}})
	first := lot{distribution: d.GetDistribution(), size: d.GetBatchSize(), workers: d.GetWorkers(), turns: d.GetMaxTurns(), compress: d.GetCompress(), reasoning: d.GetRequireReasoning(), model: model{d.GetProvider(), d.GetModel()}}
	return component.Form(component.FormProps[lot]{Field: component.Field[lot]{Value: state.Default(first)}, Action: start.Submit, Render: func(v state.Binding[lot]) element.Node {
		var mixes []component.Choice[string]
		about := ""
		for _, m := range p.offered.GetDistributions() {
			mixes = append(mixes, option(m.GetName(), m.GetName(), m.GetDescription()))
			if m.GetName() == v.Get().distribution {
				about = m.GetDescription()
			}
		}
		return component.Col(component.Props{Gap: 1},
			component.Input(component.InputProps{TextField: component.TextField{Placeholder: "/home/me/questions.jsonl", Field: component.Field[string]{Props: component.Props{Label: "Dataset", AutoFocus: true}, Required: true, Err: refusal(start, "dataset"),
				Hint: "A file on the server's computer with one JSON object on each line, which has a prompt.", Value: v.Field(func(v *lot) *string { return &v.dataset })}}}),
			input("Name", "The name of the file", "", v.Field(func(v *lot) *string { return &v.name }), refusal(start, "name")),
			seek("Tools the rows get", about, v.Field(func(v *lot) *string { return &v.distribution }), nil, mixes...),
			modelField(modelProps{unset: "The profile's model", value: v.Field(func(v *lot) *model { return &v.model })}),
			count("Rows to run", "0 runs every row.", v.Field(func(v *lot) *int32 { return &v.most }), 0, 1_000_000_000),
			more(count("Workers", "How many rows run at once.", v.Field(func(v *lot) *int32 { return &v.workers }), 1, 1000),
				count("Rows in a lot", "How many rows a worker takes at a time.", v.Field(func(v *lot) *int32 { return &v.size }), 1, 1_000_000),
				count("Model calls for a row", "", v.Field(func(v *lot) *int32 { return &v.turns }), 1, 100_000),
				check("Leave out rows without reasoning", "", v.Field(func(v *lot) *bool { return &v.reasoning })),
				check("Compress the results when it is done", "", v.Field(func(v *lot) *bool { return &v.compress }))), submit("Start it"))
	}})
})
