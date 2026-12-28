package kanban

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// again is how often a worker's activity is fetched while it works, because the board's events do not cover all of it.
const again = 5 * time.Second

// fileText shows a file's content, or a note if the file is not text.
func fileText(name string, content []byte) element.Node {
	const most = 256 << 10
	cut := len(content) > most
	if cut {
		content = content[:most]
	}
	if strings.ContainsRune(string(content), 0) || !cut && !utf8.Valid(content) {
		return kit.Quiet(kit.T("This file is not text. Save it to open it with another program."))
	}
	var more element.Node
	if cut {
		more = kit.Quiet(kit.T("Only the start of the file is shown. Save it to read the rest."))
	}
	if strings.HasSuffix(strings.ToLower(name), ".md") {
		return component.Col(component.Props{Gap: 1}, prose(string(content)), more)
	}
	return component.Col(component.Props{Gap: 1}, component.CodeBlock(component.CodeBlockProps{
		Props: component.Props{Style: style.Style{TextWrap: style.WrapWord}}, Code: string(content), Language: name,
	}), more)
}

// runKey identifies an attempt in a table.
func runKey(r *kanbanv1.Run) string { return strconv.FormatInt(r.GetId(), 10) }

// openRun opens an attempt's page.
func (d desk) openRun(id int64) {
	d.env.Push(kit.T("Attempt %d", id), attemptPage(attemptProps{desk: d, run: id}))
}

// stop ends a running attempt.
func (d desk) stop(r *kanbanv1.Run) {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Stop attempt %d", r.GetId()), Label: kit.T("Reason"), Optional: true, Yes: kit.T("Stop the worker"),
		Hint: kit.T("The task goes back to its queue. The reason is optional and is kept with the attempt."),
		Submit: func(ctx context.Context, reason string) error {
			answer, err := d.client().Terminate(ctx, &kanbanv1.TerminateRequest{
				Board: d.board, Run: r.GetId(), Reason: reason, RequestId: uuid.NewString(),
			})
			return d.told(answer.GetMessage(), err)
		},
	})
}

// runActions returns the actions for an attempt.
func (d desk) runActions(r *kanbanv1.Run) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Open the chat"), Key: "o", Hidden: r.GetSession() == "", Do: func() { d.env.OpenSession(r.GetSession(), r.GetProfile()) }},
		{Label: kit.T("Stop the worker"), Key: "u", Tone: style.Danger, Hidden: r.GetEnded() != nil, Do: func() { d.stop(r) }},
	}
}

// attemptsPart lists the attempts at a task, newest first.
var attemptsPart = component.New(func(c *state.Ctx, props partProps) element.Node {
	d, id := props.desk, props.whole.GetTask().GetId()
	only, setOnly := state.UseState(c, "")
	runs := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.RunsResponse, error) {
		return d.client().Runs(ctx, &kanbanv1.RunsRequest{Board: d.board, Id: id, Outcome: only})
	}, d.board, id, only, props.happened)
	narrow := kit.Action{Label: kit.T("Filter"), Key: "f", Do: func() {
		options := []kit.Choice{{Value: "all", Label: kit.T("All attempts")}, {Value: "running", Label: kit.T("Still running")}}
		for _, o := range outcomes {
			options = append(options, kit.Choice{Value: o, Label: first(outcome(o))})
		}
		d.env.Choose(kit.Choosing{Title: kit.T("Show attempts by outcome"), Options: options, Pick: func(_ context.Context, picked string) error {
			if picked == "all" {
				picked = ""
			}
			setOnly(picked)
			return nil
		}})
	}}
	empty := kit.T("Nobody has worked on this task.")
	if only != "" {
		narrow.Label = kit.T("Filter: %s", first(outcome(only)))
		empty = kit.T("No attempts have this outcome.")
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{narrow}},
		kit.Load(runs, func(r *kanbanv1.RunsResponse) element.Node {
			newest := make([]*kanbanv1.Run, 0, len(r.GetRuns()))
			for i := len(r.GetRuns()) - 1; i >= 0; i-- {
				newest = append(newest, r.GetRuns()[i])
			}
			return kit.Table(kit.TableProps[*kanbanv1.Run]{
				Label: kit.T("Attempts"), Items: newest, Key: runKey, Empty: empty,
				Columns: []kit.Column[*kanbanv1.Run]{
					{Title: kit.T("No."), Width: 6, Text: runKey},
					{Title: kit.T("Outcome"), Width: 17, Text: func(r *kanbanv1.Run) string { return first(outcome(r.GetOutcome())) },
						Tone: func(r *kanbanv1.Run) style.Tone { return second(outcome(r.GetOutcome())) }},
					{Title: kit.T("Worker"), Width: 14, Text: (*kanbanv1.Run).GetProfile},
					{Title: kit.T("Started"), Width: 17, Text: func(r *kanbanv1.Run) string { return kit.Short(at(r.GetStarted())) }},
					{Title: kit.T("Result"), Width: style.Fr(1), Quiet: true,
						Text: func(r *kanbanv1.Run) string { return kit.Or(r.GetError(), r.GetSummary()) }},
				},
				OnOpen: func(r *kanbanv1.Run) { d.openRun(r.GetId()) }, Actions: d.runActions,
			})
		}))
})

// attemptProps are the props of attemptPage.
type attemptProps struct {
	desk desk
	run  int64
}

// attemptPage shows one attempt at a task and, while the attempt is running, what its worker is doing.
var attemptPage = component.New(func(c *state.Ctx, props attemptProps) element.Node {
	d := props.desk
	happened := usePulse(c, d)
	got := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.RunResponse, error) {
		return d.client().Run(ctx, &kanbanv1.RunRequest{Board: d.board, Run: props.run})
	}, d.board, props.run, happened)
	run := got.Value.GetRun()
	open := run != nil && run.GetEnded() == nil
	life := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.InspectResponse, error) {
		if !open {
			return nil, nil
		}
		return d.client().Inspect(ctx, &kanbanv1.RunRequest{Board: d.board, Run: props.run})
	}, d.board, props.run, happened, open)
	every := time.Duration(0)
	if open {
		every = again
	}
	state.UseInterval(c, every, life.Reload)
	return kit.Load(got, func(r *kanbanv1.RunResponse) element.Node {
		run := r.GetRun()
		words, tone := outcome(run.GetOutcome())
		var worker, summary, facts element.Node
		if open {
			worker = kit.Section(kit.T("Worker status"), alive(life))
		}
		if run.GetSummary() != "" {
			summary = kit.Section(kit.T("Summary"), prose(run.GetSummary()))
		}
		if run.GetMetadata() != "" && run.GetMetadata() != "{}" {
			facts = kit.Section(kit.T("Facts"), code(run.GetMetadata()))
		}
		lane := kit.T("Work")
		if run.GetLane() == "review" {
			lane = kit.T("Review")
		}
		actions := append([]kit.Action{{Label: kit.T("Open the task"), Key: "t", Do: func() { d.open(run.GetTask(), "") }},
			{Label: kit.T("Show the log"), Key: "l", Do: func() {
				d.env.Push(kit.T("Log"), taskPage(taskProps{desk: d, id: run.GetTask(), tab: partLog, leave: func() { d.env.Back() }}))
			}}}, d.runActions(run)...)
		return kit.Body(kit.BodyProps{Group: kit.T("This attempt"), Actions: actions}, scroll(
			component.Row(component.Props{Gap: 1}, kit.Strong(kit.T("Attempt %d", run.GetId())), kit.Badge(words, tone)),
			kit.Facts(
				kit.Fact{Label: kit.T("Kind"), Value: lane},
				kit.Fact{Label: kit.T("Worker"), Value: run.GetProfile()},
				kit.Fact{Label: kit.T("Started"), Value: when(run.GetStarted())},
				kit.Fact{Label: kit.T("Ended"), Value: when(run.GetEnded())},
				kit.Fact{Label: kit.T("Took"), Value: took(run)},
				kit.Fact{Label: kit.T("Error"), Value: run.GetError(), Tone: style.Danger},
				kit.Fact{Label: kit.T("Claimed by"), Value: run.GetClaim()},
				kit.Fact{Label: kit.T("Claimed until"), Value: when(run.GetExpires())},
				kit.Fact{Label: kit.T("Each heartbeat extends it by"), Value: seconds(run.GetLeaseSeconds())},
				kit.Fact{Label: kit.T("Last heartbeat"), Value: ago(run.GetHeartbeat())},
				kit.Fact{Label: kit.T("Turns"), Value: count(int(run.GetTurns()))},
				kit.Fact{Label: kit.T("Resumed"), Value: count(int(run.GetResumes()))},
				kit.Fact{Label: kit.T("Time limit"), Value: seconds(run.GetMaxRuntimeSeconds())},
				kit.Fact{Label: kit.T("Session"), Value: run.GetSession()},
			), worker, summary, facts))
	})
})

// alive shows whether an attempt's worker is alive and what it is doing.
func alive(q kit.Query[*kanbanv1.InspectResponse]) element.Node {
	r := q.Value
	switch {
	case q.Err != nil:
		return kit.Banner(style.Warning, kit.Said(q.Err))
	case !q.Loaded:
		return kit.Loading("")
	}
	state := kit.Fact{Label: kit.T("State"), Value: kit.T("Alive"), Tone: style.Success}
	if !r.GetAlive() {
		state.Value, state.Tone = kit.Or(r.GetReason(), kit.T("Not alive")), style.Warning
	}
	return kit.Facts(state,
		kit.Fact{Label: kit.T("Running for"), Value: seconds(r.GetRuntimeSeconds())},
		kit.Fact{Label: kit.T("Silent for"), Value: seconds(r.GetHeartbeatAgeSeconds())},
		kit.Fact{Label: kit.T("Turns"), Value: count(int(r.GetTurns()))},
		kit.Fact{Label: kit.T("Resumed"), Value: count(int(r.GetResumes()))},
	)
}

// logTail is how many bytes from the end of a log show at first.
const logTail = 64 << 10

// logPart shows the log that a task's workers have written, and keeps loading it while a worker is running.
var logPart = component.New(func(c *state.Ctx, props partProps) element.Node {
	d, t := props.desk, props.whole.GetTask()
	tail, setTail := state.UseState(c, int64(logTail))
	text := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.LogResponse, error) {
		return d.client().Log(ctx, &kanbanv1.LogRequest{Board: d.board, Id: t.GetId(), Tail: tail})
	}, d.board, t.GetId(), tail, props.happened)
	every := time.Duration(0)
	if t.GetStatus() == "running" {
		every = again
	}
	state.UseInterval(c, every, text.Reload)
	r := text.Value
	if refused, ok := icebath.RefusalOf(text.Err); ok && refused.Code == connect.CodeNotFound {
		// A task that no worker has started does not have a log yet, which is not a failure.
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: text.Reload}}},
			kit.Empty(kit.Said(text.Err)))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Show the whole log"), Key: "w", Hidden: !r.GetTruncated(), Do: func() { setTail(0) }},
		{Label: kit.T("Copy"), Key: "y", Disabled: r.GetText() == "", Do: func() { d.env.Copy(r.GetText()) }},
		{Label: kit.T("Save to this computer"), Key: "s", Disabled: r.GetText() == "", Run: func(ctx context.Context) error {
			whole, err := d.client().Log(ctx, &kanbanv1.LogRequest{Board: d.board, Id: t.GetId()})
			if err == nil {
				d.keep(t.GetId()+".log", []byte(whole.GetText()))
			}
			return err
		}},
		{Label: kit.T("Reload"), Key: "r", Do: text.Reload},
	}}, kit.Load(text, func(r *kanbanv1.LogResponse) element.Node {
		if r.GetText() == "" {
			return kit.Empty(kit.T("This task's log is empty."))
		}
		var cut element.Node
		if r.GetTruncated() {
			cut = kit.Quiet(kit.T("Only the end of the log is shown. The whole log is %s.", kit.Size(float64(r.GetSize()))))
		}
		return component.Col(component.Props{Style: kit.Fill}, cut, component.Stream(component.StreamProps{
			Props: component.Props{Key: "log", Label: kit.T("Log"), Style: kit.Fill}, ANSI: true, Search: component.Filter{Show: true},
			Content: strings.Split(strings.TrimRight(strings.ReplaceAll(r.GetText(), "\r\n", "\n"), "\n"), "\n"),
		}))
	}))
})

// contextPart shows the context that a task's worker receives.
var contextPart = component.New(func(c *state.Ctx, props partProps) element.Node {
	d, id := props.desk, props.whole.GetTask().GetId()
	text := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.TextResponse, error) {
		return d.client().Context(ctx, &kanbanv1.ContextRequest{Board: d.board, Id: id})
	}, d.board, id, props.happened)
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("A worker reads this when it starts on the task."), Actions: []kit.Action{
		{Label: kit.T("Copy"), Key: "y", Disabled: text.Value.GetText() == "", Do: func() { d.env.Copy(text.Value.GetText()) }},
	}}, kit.Load(text, func(r *kanbanv1.TextResponse) element.Node { return scroll(prose(r.GetText())) }))
})

// workersTab lists the busy workers and starts ready tasks.
var workersTab = component.New(func(c *state.Ctx, d desk) element.Node {
	happened := usePulse(c, d)
	busy := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.WorkersResponse, error) {
		return d.client().Workers(ctx, &kanbanv1.WorkersRequest{Board: d.board})
	}, d.board, happened)
	state.UseInterval(c, again, busy.Reload)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Start ready tasks"), Key: "s", Primary: true, Do: d.dispatch},
		{Label: kit.T("Who can work"), Key: "w", Run: d.prepare},
		{Label: kit.T("Reload"), Key: "r", Do: busy.Reload},
	}}, kit.Load(busy, func(r *kanbanv1.WorkersResponse) element.Node {
		return kit.Table(kit.TableProps[*kanbanv1.Worker]{
			Label: kit.T("Workers"), Items: r.GetWorkers(), Key: func(w *kanbanv1.Worker) string { return runKey(w.GetRun()) },
			Empty: kit.T("No worker is busy. A ready task with an assignee starts automatically. To start it right away, use \"Start ready tasks\"."),
			Columns: []kit.Column[*kanbanv1.Worker]{
				{Title: kit.T("Worker"), Width: 14, Text: func(w *kanbanv1.Worker) string {
					return kit.Or(w.GetRun().GetProfile(), w.GetAssignee())
				}},
				{Title: kit.T("Task"), Width: style.Fr(1), Text: (*kanbanv1.Worker).GetTitle},
				{Title: kit.T("Runs on"), Width: 15, Text: func(w *kanbanv1.Worker) string {
					switch {
					case w.GetLive():
						return kit.T("This server")
					case w.GetRun().GetClaim() != "":
						return w.GetRun().GetClaim()
					}
					return kit.T("Another server")
				}},
				{Title: kit.T("Running for"), Width: 14, Text: func(w *kanbanv1.Worker) string { return took(w.GetRun()) }},
				{Title: kit.T("Last heartbeat"), Width: 16, Quiet: true, Text: func(w *kanbanv1.Worker) string { return ago(w.GetRun().GetHeartbeat()) }},
			},
			OnOpen: func(w *kanbanv1.Worker) { d.openRun(w.GetRun().GetId()) },
			Actions: func(w *kanbanv1.Worker) []kit.Action {
				return append([]kit.Action{{Label: kit.T("Open the task"), Key: "t", Do: func() { d.open(w.GetRun().GetTask(), w.GetTitle()) }}},
					d.runActions(w.GetRun())...)
			},
		})
	}))
})

// prepare sets the board up and shows which profiles can take its tasks and why ready tasks would wait.
func (d desk) prepare(ctx context.Context) error {
	r, err := d.client().InitBoard(ctx, &kanbanv1.InitBoardRequest{Board: d.board})
	if err != nil {
		return err
	}
	starts := kit.Fact{Label: kit.T("Starts ready tasks"), Value: kit.T("No. The \"Start tasks\" setting is off."), Tone: style.Warning}
	if r.GetDispatching() {
		starts.Value, starts.Tone = kit.T("Yes, it checks for them every %s.", r.GetInterval()), style.Success
	}
	d.env.Show(kit.T("Who can work"), component.Col(component.Props{Gap: 1},
		component.Text(kit.T("You can assign the board's tasks to these profiles.")),
		kit.Facts(
			kit.Fact{Label: kit.T("Profiles"), Value: strings.Join(r.GetProfiles(), ", ")}, starts,
			kit.Fact{Label: kit.T("Why tasks would wait"), Value: strings.Join(r.GetWaits(), "\n"), Tone: style.Warning},
			kit.Fact{Label: kit.T("Board file"), Value: r.GetFile()},
		)))
	return nil
}

// dispatch looks for ready tasks right away and starts them, or only lists the tasks that would start.
func (d desk) dispatch() {
	d.env.Ask(kit.T("Start ready tasks"), kit.FormProps{
		Message: &kanbanv1.DispatchRequest{Board: d.board}, Hide: []string{"board"}, Yes: kit.T("Start"),
		Labels: map[string]string{
			"dry_run": kit.T("Only show what would start"), "max": kit.T("Task limit"), "failure_limit": kit.T("Failure limit"),
		},
		Hints: map[string]string{
			"max":           kit.T("Leave it empty to use the value from the settings."),
			"failure_limit": kit.T("A task is blocked after this many failures in a row. Leave it empty to use the value from the settings."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			d.env.Task(kit.Task{Title: kit.T("Start ready tasks"), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Looking for ready tasks"), 0, 0)
				r, err := d.client().Dispatch(ctx, m.(*kanbanv1.DispatchRequest))
				if err == nil {
					dispatched(r, d.titles(ctx), log)
				}
				return err
			}})
			return nil
		},
	})
}

// dispatched logs the result of a dispatch. The name function returns a task's display name.
func dispatched(r *kanbanv1.DispatchResponse, name func(id string) string, log *kit.Log) {
	if len(r.GetStarted()) == 0 {
		log.Line(kit.T("There were no tasks to start."))
	}
	for _, s := range r.GetStarted() {
		if r.GetDryRun() {
			log.Say(style.Primary, kit.T("%s would start for %s.", name(s.GetTask()), s.GetAssignee()))
			continue
		}
		log.Say(style.Success, kit.T("%s started for %s in %s.", name(s.GetTask()), s.GetAssignee(), kit.Or(s.GetWorkspace(), "-")))
	}
	for _, g := range []struct {
		tone  style.Tone
		said  string
		tasks []string
	}{
		{style.Warning, kit.T("These have no assignee"), r.GetUnassigned()},
		{style.Warning, kit.T("The assignees for these cannot run workers"), r.GetNonspawnable()},
		{style.Primary, kit.T("These were unassigned and went to %s", r.GetFallback()), r.GetDefaulted()},
		{style.Danger, kit.T("The workers for these crashed"), r.GetCrashedTasks()},
		{style.Danger, kit.T("These took too long"), r.GetTimedOutTasks()},
		{style.Danger, kit.T("The workers for these stopped responding"), r.GetStaleTasks()},
		{style.Danger, kit.T("These failed too often and are blocked"), r.GetGaveUpTasks()},
		{style.Warning, kit.T("These were put back because of a rate limit"), r.GetRateLimitedTasks()},
	} {
		if len(g.tasks) > 0 {
			log.Say(g.tone, g.said+": "+all(name, g.tasks))
		}
	}
	for _, t := range r.GetCapped() {
		log.Say(style.Warning, kit.T("%s is waiting because %s is already running %d tasks.", name(t.GetTask()), t.GetAssignee(), t.GetRunning()))
	}
	for _, t := range r.GetGuarded() {
		log.Say(style.Warning, kit.T("%s is held back: %s.", name(t.GetTask()), guardWords(t.GetReason())))
	}
	for _, n := range []struct {
		count int32
		said  string
	}{
		{r.GetReclaimed(), kit.T("Attempts reclaimed")}, {r.GetPromoted(), kit.T("Tasks that became ready")},
		{r.GetWoke(), kit.T("Tasks that woke up")}, {r.GetReconciled(), kit.T("Tasks without a worker that were put back into their queue")},
		{r.GetInterrupted(), kit.T("Attempts interrupted")},
	} {
		if n.count > 0 {
			log.Quiet(n.said + ": " + strconv.Itoa(int(n.count)))
		}
	}
	if r.GetWaited() {
		log.Say(style.Warning, kit.T("Another icebath server was managing the board, so this pass waited for it."))
	}
	if r.GetPressure() != "" {
		log.Say(style.Warning, kit.T("Memory is low (%s), so fewer workers start.", r.GetPressure()))
	}
	if r.GetStuck() != "" {
		log.Say(style.Warning, r.GetStuck())
	}
}

// guardWords returns the reason why a task does not start again right away.
func guardWords(reason string) string {
	switch reason {
	case "infrastructure_cooldown":
		return kit.T("something it needs just failed")
	case "rate_limit_cooldown":
		return kit.T("it just reached a rate limit")
	case "blocker_auth":
		return kit.T("a sign-in is missing")
	case "recent_success":
		return kit.T("it just succeeded")
	case "active_pr":
		return kit.T("its pull request is open")
	}
	return kit.Humanize(reason)
}
