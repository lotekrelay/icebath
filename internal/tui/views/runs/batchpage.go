package runs

import (
	"context"
	"fmt"
	"strings"
	"time"

	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// rowsPage is the number of rows shown at a time.
const rowsPage = 200

// batchPageProps are the props of batchPage.
type batchPageProps struct {
	profile string
	name    string
	tab     string // Tab to start on
	state   string // State of the rows to show first
	left    func() // Called after the batch is removed
}

// batchPage shows a batch in full: its progress, rows, statistics and log.
var batchPage = component.New(func(c *state.Ctx, props batchPageProps) element.Node {
	env := kit.Use(c)
	jobs := useJobs(c, props.profile, ownerBatches)
	marks := batchMarks(jobs.Value, props.name)
	whole := kit.UseQuery(c, func(ctx context.Context) (*batchv1.GetResponse, error) {
		return batchClient(env).Get(ctx, &batchv1.GetRequest{Profile: props.profile, Name: props.name})
	}, props.profile, props.name, marks)
	return kit.Load(whole, func(r *batchv1.GetResponse) element.Node {
		j := r.GetJob()
		s, step := stateOf(j.GetState()), j.GetPhase()
		if step == s.word {
			step = ""
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1, Padding: style.XY(1, 0)})},
			heading(jobTitle(j), s, step),
			progressBar(j),
			tabs(props.tab,
				kit.Tab{ID: tabOverview, Label: kit.T("Overview"), Content: batchOverview(batchViewProps{batchPageProps: props, whole: r, reload: whole.Reload})},
				kit.Tab{ID: tabRows, Label: kit.T("Rows"), Content: batchRows(batchRowsProps{batchPageProps: props, marks: marks})},
				kit.Tab{ID: tabStatistics, Label: kit.T("Statistics"), Content: batchStatistics(r.GetStatistics())},
				kit.Tab{ID: tabLog, Label: kit.T("Log"), Content: component.Stream(component.StreamProps{
					Props:   component.Props{Label: kit.T("Log"), Style: style.Merge(kit.Fill, style.Style{TextWrap: style.WrapWord})},
					Content: r.GetLog(), Search: component.Filter{Show: true},
				})},
			))
	})
})

// batchMarks returns a text that changes whenever a batch makes progress, so that its details load again.
func batchMarks(r *runnerv1.JobsResponse, name string) string {
	for _, j := range r.GetJobs() {
		if j.GetId() == name {
			b := batchOf(j)
			return fmt.Sprintf("%s %d %d %d %d %d %s %s", b.GetState(), b.GetDone(), b.GetDiscarded(), b.GetFailed(), b.GetRunning(),
				b.GetUsage().GetApiCalls(), b.GetTrajectories(), b.GetCompressed()+b.GetCompression())
		}
	}
	return ""
}

// batchViewProps are the props of batchOverview.
type batchViewProps struct {
	batchPageProps
	whole  *batchv1.GetResponse
	reload func()
}

// batchOverview shows a batch's progress and setup, with all available actions.
var batchOverview = component.New(func(c *state.Ctx, props batchViewProps) element.Node {
	env := kit.Use(c)
	j, b := props.whole.GetJob(), props.whole.GetBatch()
	compression := b.GetCompression()
	actions := append(jobActions(env, props.profile, j, props.reload, props.left),
		kit.Action{Label: kit.T("Show the compression"), Key: "m", Hidden: compression == "", Run: func(ctx context.Context) error {
			answer, err := runner(env).Jobs(ctx, &runnerv1.JobsRequest{Profile: props.profile, Owner: ownerTrajectories})
			if err != nil {
				return err
			}
			for _, found := range answer.GetJobs() {
				if found.GetId() == compression {
					openJob(env, props.profile, found)
					return nil
				}
			}
			env.Notify(style.Warning, kit.T("Compression"), kit.T("The job that compressed these trajectories was removed."))
			return nil
		}},
		kit.Action{Label: kit.T("Copy the folder path"), Key: "y", Do: func() { env.Copy(b.GetFolder()) }},
		kit.Action{Label: kit.T("Reload"), Key: "r", Do: props.reload})
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This batch"), Actions: actions},
		scroll(component.Selectable(component.SelectableProps{}, component.Col(component.Props{Gap: 1},
			kit.Facts(batchFacts(j, b)...),
			kit.Section(kit.T("Usage"), kit.Facts(usageFacts(b.GetUsage())...)),
			kit.Section(kit.T("Setup"), kit.Facts(setupFacts(b, props.whole.GetOptions())...)),
		))))
})

// batchFacts returns a batch's progress and the location of its files.
func batchFacts(j *runnerv1.Job, b *batchv1.Batch) []kit.Fact {
	rows := func(n int32) string {
		if n == 0 {
			return ""
		}
		return kit.N(n, "%d row", "%d rows", n)
	}
	parts := ""
	if b.GetBatches() > 0 {
		parts = kit.T("%d of %d done", b.GetBatchesDone(), b.GetBatches())
	}
	where := ""
	if b.GetState() == "running" && !b.GetHere() {
		where = kit.T("Another icebath process")
	}
	return []kit.Fact{
		{Label: kit.T("Why it ended"), Value: b.GetReason(), Tone: style.Warning},
		{Label: kit.T("Details"), Value: j.GetDetail()},
		{Label: kit.T("Progress"), Value: progressWords(j)},
		{Label: kit.T("Running"), Value: rows(b.GetRunning()), Tone: style.Primary},
		{Label: kit.T("Done"), Value: rows(b.GetDone()), Tone: style.Success},
		{Label: kit.T("Done in an earlier run"), Value: rows(b.GetSkipped())},
		{Label: kit.T("Failed"), Value: rows(b.GetFailed()), Tone: style.Danger},
		{Label: kit.T("Discarded"), Value: rows(b.GetDiscarded()), Tone: style.Warning},
		{Label: kit.T("Sub-batches"), Value: parts},
		{Label: kit.T("Runs in"), Value: where},
		{Label: kit.T("Started"), Value: when(b.GetStarted())},
		{Label: kit.T("Ended"), Value: when(b.GetEnded())},
		{Label: kit.T("Took"), Value: took(b.GetStarted(), b.GetEnded())},
		{Label: kit.T("Folder"), Value: b.GetFolder()},
		{Label: kit.T("Trajectories"), Value: b.GetTrajectories()},
		{Label: kit.T("Compressed"), Value: b.GetCompressed()},
	}
}

// usageFacts returns the usage recorded for a batch, a row or its trajectories.
func usageFacts(u *batchv1.Usage) []kit.Fact {
	return []kit.Fact{
		{Label: kit.T("Model calls"), Value: kit.Number(u.GetApiCalls())},
		{Label: kit.T("Tokens sent"), Value: kit.Number(u.GetInput())},
		{Label: kit.T("Tokens received"), Value: kit.Number(u.GetOutput())},
		{Label: kit.T("Tokens read from cache"), Value: number(u.GetCacheRead())},
		{Label: kit.T("Tokens written to cache"), Value: number(u.GetCacheWrite())},
		{Label: kit.T("Reasoning tokens"), Value: number(u.GetReasoning())},
		{Label: kit.T("Cost"), Value: kit.Or(money(u.GetCost()), "$0")},
	}
}

// setupFacts returns a batch's options.
func setupFacts(b *batchv1.Batch, o *batchv1.Options) []kit.Fact {
	tools := kit.T("Drawn from the %s distribution", o.GetDistribution())
	if o.GetRestricted() {
		tools = kit.Or(strings.Join(o.GetToolsets(), ", "), kit.T("None"))
	}
	yes := func(on bool) string {
		if on {
			return kit.T("Yes")
		}
		return kit.T("No")
	}
	limit, most := "", ""
	if o.GetRowTimeout() > 0 {
		limit = kit.Span(time.Duration(o.GetRowTimeout()) * time.Second)
	}
	if o.GetMaxSamples() > 0 {
		most = kit.T("The first %d", o.GetMaxSamples())
	}
	return []kit.Fact{
		{Label: kit.T("Dataset"), Value: o.GetDataset()},
		{Label: kit.T("Rows to run"), Value: most},
		{Label: kit.T("Model"), Value: kit.Or(b.GetModel(), o.GetModel(), kit.T("The default model"))},
		{Label: kit.T("Provider"), Value: o.GetProvider()},
		{Label: kit.T("Effort"), Value: words(o.GetEffort())},
		{Label: kit.T("Speed"), Value: words(o.GetSpeed())},
		{Label: kit.T("Tools"), Value: tools},
		{Label: kit.T("Workers"), Value: number(o.GetWorkers())},
		{Label: kit.T("Rows per sub-batch"), Value: number(o.GetBatchSize())},
		{Label: kit.T("Model calls per row"), Value: number(o.GetMaxTurns())},
		{Label: kit.T("Time limit per row"), Value: limit},
		{Label: kit.T("Retries"), Value: kit.Number(o.GetRetries())},
		{Label: kit.T("Require reasoning"), Value: yes(o.GetRequireReasoning())},
		{Label: kit.T("Compress at the end"), Value: yes(o.GetCompress())},
		{Label: kit.T("Instructions"), Value: o.GetInstructions()},
		{Label: kit.T("Opening messages"), Value: o.GetPrefill()},
		{Label: kit.T("Writable folders"), Value: strings.Join(o.GetWritable(), "\n")},
	}
}

// batchRowsProps are the props of batchRows.
type batchRowsProps struct {
	batchPageProps
	marks string // Changes when the rows may have changed
}

// batchRows lists a batch's rows.
var batchRows = component.New(func(c *state.Ctx, props batchRowsProps) element.Node {
	env := kit.Use(c)
	filter, setFilter := state.UseState(c, props.state)
	offset, setOffset := state.UseState(c, 0)
	listed := kit.UseQuery(c, func(ctx context.Context) (*batchv1.RowsResponse, error) {
		return batchClient(env).Rows(ctx, &batchv1.RowsRequest{
			Profile: props.profile, Name: props.name, State: filter, Offset: int32(offset), Limit: rowsPage,
		})
	}, props.profile, props.name, props.marks, filter, offset)
	shown, total := len(listed.Value.GetRows()), int(listed.Value.GetTotal())
	where := ""
	switch {
	case shown > 0 && filter != "":
		where = kit.T("%d to %d of %d rows in the state %s", offset+1, offset+shown, total, stateOf(filter).word)
	case shown > 0:
		where = kit.T("%d to %d of %d rows", offset+1, offset+shown, total)
	case filter != "" && listed.Loaded:
		where = kit.T("Only rows in the state %s.", stateOf(filter).word)
	}
	open := func(r *batchv1.Row) { env.Push(rowTitle(r), rowPage(rowPageProps{profile: props.profile, row: r})) }
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Filter"), Key: "f", Do: func() {
			env.Choose(kit.Choosing{
				Title: kit.T("Filter the rows"),
				Options: append([]kit.Choice{{Value: anything, Label: kit.T("All rows")}},
					choices("running", "done", "discarded", "failed", "stopped")...),
				Pick: func(_ context.Context, value string) error {
					setOffset(0)
					setFilter(chosen(value))
					return nil
				}})
		}},
		{Label: kit.T("Next rows"), Key: "n", Hidden: shown == 0 || offset+shown >= total, Do: func() { setOffset(offset + rowsPage) }},
		{Label: kit.T("Previous rows"), Key: "p", Hidden: offset == 0, Do: func() { setOffset(max(offset-rowsPage, 0)) }},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}},
		kit.Quiet(where),
		kit.Load(listed, func(r *batchv1.RowsResponse) element.Node {
			key := func(r *batchv1.Row) string { return fmt.Sprint(r.GetIndex()) }
			return lead(len(r.GetRows()), kit.Table(kit.TableProps[*batchv1.Row]{
				Label: kit.T("Rows"), Items: r.GetRows(), Key: key, Selected: firstRow(r.GetRows(), key), NoSort: true,
				Empty: kit.T("There are no matching rows yet."),
				Columns: []kit.Column[*batchv1.Row]{
					{Title: kit.T("Row"), Width: 6, Align: style.End, Text: func(r *batchv1.Row) string { return kit.Number(r.GetIndex() + 1) }},
					stateColumn((*batchv1.Row).GetState),
					{Title: kit.T("Prompt"), Width: style.Fr(3), Text: (*batchv1.Row).GetPrompt},
					{Title: kit.T("Took"), Width: 8, Align: style.End, Text: func(r *batchv1.Row) string { return took(r.GetStarted(), r.GetEnded()) }},
					{Title: kit.T("Tools"), Width: 6, Align: style.End, Text: func(r *batchv1.Row) string { return kit.Number(r.GetToolCalls()) }},
					{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: (*batchv1.Row).GetError},
				},
				OnOpen:  open,
				Actions: func(r *batchv1.Row) []kit.Action { return rowActions(env, props.profile, r) },
			}))
		}))
})

// rowTitle returns a row's title.
func rowTitle(r *batchv1.Row) string {
	return kit.T("Row %d", r.GetIndex()+1)
}

// rowActions returns the actions that open a row's chat and run.
func rowActions(env *kit.Env, profile string, r *batchv1.Row) []kit.Action {
	return []kit.Action{openChat(env, profile, r.GetSession()), showRun(env, profile, r.GetRun(), rowTitle(r))}
}

// rowPageProps are the props of rowPage.
type rowPageProps struct {
	profile string
	row     *batchv1.Row
}

// rowPage shows a batch row in full.
var rowPage = component.New(func(c *state.Ctx, props rowPageProps) element.Node {
	env, r := kit.Use(c), props.row
	ended := ""
	switch {
	case r.GetPartial():
		ended = kit.T("At the model call limit")
	case r.GetCompleted():
		ended = kit.T("With an answer")
	}
	return kit.Body(kit.BodyProps{Group: kit.T("This row"), Actions: rowActions(env, props.profile, r)},
		heading(rowTitle(r), stateOf(r.GetState()), ""),
		scroll(component.Selectable(component.SelectableProps{}, component.Col(component.Props{Gap: 1},
			kit.Facts(
				kit.Fact{Label: kit.T("Why"), Value: r.GetError(), Tone: style.Danger},
				kit.Fact{Label: kit.T("Ended"), Value: ended},
				kit.Fact{Label: kit.T("Toolsets"), Value: strings.Join(r.GetToolsets(), ", ")},
				kit.Fact{Label: kit.T("Tool calls"), Value: kit.Number(r.GetToolCalls())},
				kit.Fact{Label: kit.T("Attempts"), Value: kit.Number(r.GetAttempts())},
				kit.Fact{Label: kit.T("Started"), Value: when(r.GetStarted())},
				kit.Fact{Label: kit.T("Took"), Value: took(r.GetStarted(), r.GetEnded())},
				kit.Fact{Label: kit.T("Session"), Value: r.GetSession()},
				kit.Fact{Label: kit.T("Run"), Value: r.GetRun()},
			),
			kit.Section(kit.T("Prompt"), component.Text(r.GetPrompt())),
			kit.Section(kit.T("Usage"), kit.Facts(usageFacts(r.GetUsage())...)),
		))))
})

// batchStatistics shows how the tools performed in a batch's trajectories.
var batchStatistics = component.New(func(_ *state.Ctx, s *batchv1.Statistics) element.Node {
	if s == nil {
		return kit.Empty(kit.T("Statistics appear here once a row has ended."))
	}
	return column(
		kit.Facts(
			kit.Fact{Label: kit.T("Replies"), Value: kit.T("%d, %d with reasoning and %d without", s.GetAssistantTurns(), s.GetWithReasoning(), s.GetWithoutReasoning())},
			kit.Fact{Label: kit.T("Discarded rows"), Value: kit.Number(s.GetDiscarded())},
			kit.Fact{Label: kit.T("Took"), Value: length(time.Duration(s.GetDurationSeconds() * float64(time.Second)))},
			kit.Fact{Label: kit.T("Model calls"), Value: kit.Number(s.GetUsage().GetApiCalls())},
			kit.Fact{Label: kit.T("Tokens"), Value: kit.T("%s sent, %s received", kit.Number(s.GetUsage().GetInput()), kit.Number(s.GetUsage().GetOutput()))},
			kit.Fact{Label: kit.T("Cost"), Value: kit.Or(money(s.GetUsage().GetCost()), "$0")},
		),
		kit.Table(kit.TableProps[*batchv1.ToolStat]{
			Label: kit.T("Tools"), Items: s.GetTools(), Key: (*batchv1.ToolStat).GetName, NoSort: true,
			Empty: kit.T("No row has called a tool."),
			Columns: []kit.Column[*batchv1.ToolStat]{
				{Title: kit.T("Tool"), Width: style.Fr(2), Text: (*batchv1.ToolStat).GetName},
				{Title: kit.T("Calls"), Width: 10, Align: style.End, Text: func(t *batchv1.ToolStat) string { return kit.Number(t.GetCount()) }},
				{Title: kit.T("Succeeded"), Width: 18, Align: style.End, Text: func(t *batchv1.ToolStat) string {
					return kit.T("%d (%.0f%%)", t.GetSuccess(), t.GetSuccessRate())
				}},
				{Title: kit.T("Failed"), Width: 18, Align: style.End, Text: func(t *batchv1.ToolStat) string {
					return kit.T("%d (%.0f%%)", t.GetFailure(), t.GetFailureRate())
				}},
			},
		}),
	)
})
