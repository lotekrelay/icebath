package cron

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// jobPage is a job's own page. It updates when the job changes.
var jobPage = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	return kit.Load(useJobs(c), func(r *cronv1.ListResponse) element.Node {
		for _, j := range r.GetJobs() {
			if j.GetId() == id {
				return jobView(jobProps{job: j, tab: tabOverview, leave: func() { env.Back() }})
			}
		}
		return kit.Empty(kit.T("This job was removed."))
	})
})

// jobProps are the props for jobView.
type jobProps struct {
	job   *cronv1.Job
	tab   string // First tab to show
	open  int    // Output number to show first, starting at 1
	leave func() // Called after the job is removed
}

// jobView shows a job's status, runs, outputs, notes and incidents.
var jobView = component.New(func(c *state.Ctx, props jobProps) element.Node {
	job := props.job
	words, tone := standing(job)
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0), Gap: 1})},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
			kit.Strong(job.GetTitle()), kit.Badge(words, tone), kit.Quiet(job.GetSchedule())),
		kit.Tabs(props.tab,
			kit.Tab{ID: tabOverview, Label: kit.T("Overview"), Content: overview(props)},
			kit.Tab{ID: tabRuns, Label: kit.T("Runs"), Content: runsTab(job)},
			kit.Tab{ID: tabOutputs, Label: kit.T("Outputs"), Content: outputsTab(props)},
			kit.Tab{ID: tabNotes, Label: kit.T("Notes"), Content: notesTab(job)},
			kit.Tab{ID: tabIncidents, Label: kit.T("Incidents"), Content: incidentsTab(incidentsProps{job: job, marks: progress(job)})},
		),
	)
})

// overview shows a job's status and setup, with every available action.
var overview = component.New(func(c *state.Ctx, props jobProps) element.Node {
	env := kit.Use(c)
	job := props.job
	var prompt element.Node
	if job.GetPrompt() != "" {
		prompt = kit.Section(kit.T("Prompt"), component.Markdown(component.MarkdownProps{Content: job.GetPrompt()}))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("This job"), Actions: jobActions(env, job, true, props.leave)},
		scroll(kit.Facts(runFacts(job)...), prompt, kit.Section(kit.T("Setup"), kit.Facts(setupFacts(job)...))))
})

// runFacts returns a job's schedule, its last result and anything that delays the next run. The schedule and the next runs come first.
func runFacts(job *cronv1.Job) []kit.Fact {
	next := make([]string, len(job.GetNextRuns()))
	for i, at := range job.GetNextRuns() {
		next[i] = kit.Language().Day(local(at)) + ", " + when(at)
	}
	last, lastTone := outcome(job.GetLastStatus())
	if last != "" && job.GetLastRun() != nil {
		last += ", " + ago(job.GetLastRun())
	}
	facts := []kit.Fact{
		{Label: kit.T("Schedule"), Value: kit.Or(job.GetMeaning(), job.GetSchedule())},
		{Label: kit.T("Next runs"), Value: strings.Join(next, "\n")},
		{Label: kit.T("Last run"), Value: kit.Or(last, kit.T("It has not run yet.")), Tone: lastTone},
		{Label: kit.T("Why it failed"), Value: job.GetLastError(), Tone: style.Danger},
		{Label: kit.T("Not delivered"), Value: job.GetLastDeliveryError(), Tone: style.Danger},
		{Label: kit.T("Not started"), Value: job.GetLastFireError(), Tone: style.Warning, Hint: when(job.GetLastFireErrorAt())},
	}
	if job.GetFailureStreak() > 1 {
		facts = append(facts, kit.Fact{Label: kit.T("Failures"), Tone: style.Danger,
			Value: kit.N(job.GetFailureStreak(), "%d run in a row", "%d runs in a row", job.GetFailureStreak())})
	}
	if job.GetState() == "paused" {
		facts = append(facts, kit.Fact{Label: kit.T("Paused"), Value: kit.Or(job.GetPausedReason(), kit.T("Yes")), Tone: style.Warning},
			kit.Fact{Label: kit.T("Resumes"), Value: when(job.GetResumeAt())})
	}
	if job.GetHeldUntil() != nil {
		facts = append(facts, kit.Fact{Label: kit.T("Delayed"), Tone: style.Warning,
			Value: kit.T("The %s limit delays this job until %s.", job.GetHeldBy(), when(job.GetHeldUntil()))})
	}
	if job.GetRetryAt() != nil {
		why := kit.T("The model could not be reached.")
		if job.GetRetryCause() == "storage_busy" {
			why = kit.T("The storage was busy.")
		}
		facts = append(facts, kit.Fact{Label: kit.T("Next retry"), Tone: style.Warning,
			Value: kit.T("%s, attempt %d of %d. %s", when(job.GetRetryAt()), job.GetRetryAttempt(), job.GetRetries(), why)})
	}
	if job.GetQueued() != nil {
		facts = append(facts, kit.Fact{Label: kit.T("Waiting"),
			Value: kit.T("Another run was requested %s and starts when this run ends.", ago(job.GetQueued()))})
	}
	if i := job.GetIncident(); i != nil {
		facts = append(facts, kit.Fact{Label: kit.T("Incident"), Tone: style.Danger, Value: failureKind(i.GetKind()) + ", " +
			kit.N(i.GetFailures(), "%d failure", "%d failures", i.GetFailures()) + ". " + i.GetError()})
	}
	return facts
}

// setupFacts returns a job's setup. Most settings are empty at their default, and an empty value is not shown.
func setupFacts(job *cronv1.Job) []kit.Fact {
	model := kit.T("The jobs model")
	if job.GetPinned() {
		model = kit.Or(job.GetModel(), kit.T("The provider's default model"))
		if job.GetProvider() != "" {
			model = kit.T("%s from %s", model, job.GetProvider())
		}
	}
	tools := ""
	if job.GetRestricted() {
		tools = kit.Or(strings.Join(job.GetToolsets(), ", "), kit.T("None"))
	}
	facts := []kit.Fact{
		{Label: kit.T("Delivers to"), Value: job.GetDeliverShown()},
		{Label: kit.T("Reports failures to"), Value: job.GetFailureDeliverShown()},
		{Label: kit.T("Model"), Value: model},
		{Label: kit.T("Effort"), Value: job.GetEffort()},
		{Label: kit.T("Speed"), Value: speedWords(job.GetSpeed())},
		{Label: kit.T("Runs"), Value: job.GetRepeat()},
		{Label: kit.T("Time zone"), Value: job.GetTimezone()},
		{Label: kit.T("Skills"), Value: strings.Join(job.GetSkills(), ", ")},
		{Label: kit.T("Script"), Value: job.GetScript()},
		{Label: kit.T("Interpreter"), Value: job.GetInterpreter()},
		{Label: kit.T("Script only"), Value: yes(job.GetNoAgent())},
		{Label: kit.T("Watches"), Value: job.GetMonitor()},
		{Label: kit.T("Reads other jobs"), Value: strings.Join(job.GetContextFrom(), ", ")},
		{Label: kit.T("Reads the previous answer"), Value: yes(job.GetContinuity())},
		{Label: kit.T("One chat for all runs"), Value: yes(job.GetAttach())},
		{Label: kit.T("Toolsets"), Value: tools},
		{Label: kit.T("Folder"), Value: job.GetWorkdir()},
		{Label: kit.T("May write to"), Value: strings.Join(job.GetWritable(), ", ")},
		{Label: kit.T("Late start"), Value: seconds(job.GetGrace())},
		{Label: kit.T("Missed runs"), Value: catchUpWords(job.GetCatchUp())},
		{Label: kit.T("Longest run"), Value: seconds(job.GetLimit())},
		{Label: kit.T("Heading"), Value: switchWords(job.GetWrap())},
		{Label: kit.T("Joins the chat"), Value: switchWords(job.GetMirror())},
	}
	if t := job.GetTriage(); t != nil {
		facts = append(facts, kit.Fact{Label: kit.T("Keeps items"),
			Value: kit.T("%s (score %d or higher, as %s)", t.GetCriteria(), t.GetThreshold(), kit.Or(t.GetFormat(), "text"))})
	}
	return append(facts,
		kit.Fact{Label: kit.T("Created"), Value: when(job.GetCreated())},
		kit.Fact{Label: kit.T("ID"), Value: job.GetId()})
}

// speedWords returns the label for a provider speed.
func speedWords(speed string) string {
	switch speed {
	case "normal":
		return kit.T("Normal")
	case "slow":
		return kit.T("Slow")
	case "fast":
		return kit.T("Fast")
	case "ultrafast":
		return kit.T("Ultrafast")
	}
	return speed
}

// catchUpWords returns the label for a missed runs setting.
func catchUpWords(word string) string {
	switch word {
	case "run":
		return kit.T("Run late")
	case "skip":
		return kit.T("Skipped")
	}
	return word
}

// switchWords returns the label for an on or off setting. It is empty when the job follows the settings.
func switchWords(word string) string {
	switch word {
	case "on":
		return kit.T("On")
	case "off":
		return kit.T("Off")
	}
	return word
}

// runsTab lists a job's runs and delivery attempts from the server's ledger.
var runsTab = component.New(func(c *state.Ctx, job *cronv1.Job) element.Node {
	env := kit.Use(c)
	most, setMost := state.UseState(c, 100)
	ran := kit.UseQuery(c, func(ctx context.Context) (*runnerv1.AttemptsResponse, error) {
		return runnerv1connect.NewRunnerServiceClient(env.Conn()).Attempts(ctx, &runnerv1.AttemptsRequest{
			Source: "cron", Origin: job.GetId(), Limit: int32(most),
		})
	}, progress(job), most)
	more := kit.Action{Label: kit.T("Show more"), Key: "m", Hidden: most >= 500 || int(ran.Value.GetTotal()) <= most,
		Do: func() { setMost(500) }}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{more, {Label: kit.T("Reload"), Key: "r", Do: ran.Reload}}},
		kit.Load(ran, func(r *runnerv1.AttemptsResponse) element.Node {
			return kit.Table(kit.TableProps[*runnerv1.Attempt]{
				Label: kit.T("Runs"), Items: r.GetAttempts(), Key: (*runnerv1.Attempt).GetId, Empty: kit.T("The job has not run yet."),
				Columns: []kit.Column[*runnerv1.Attempt]{
					{Title: kit.T("When"), Width: 17, Text: attemptTime},
					{Title: kit.T("What"), Width: style.Fr(1), Text: attemptWhat},
					{Title: kit.T("Result"), Width: 14, Text: func(a *runnerv1.Attempt) string { return first(attemptResult(a)) },
						Tone: func(a *runnerv1.Attempt) style.Tone { return second(attemptResult(a)) }},
					{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: (*runnerv1.Attempt).GetError},
				},
				OnOpen: func(a *runnerv1.Attempt) {
					env.Show(attemptWhat(a), kit.Detail(kit.DetailProps{Message: a, Skip: []string{"source", "origin", "title"}}))
				},
				Actions: func(a *runnerv1.Attempt) []kit.Action {
					return []kit.Action{{Label: kit.T("Open the run's chat"), Key: "o", Disabled: a.GetSession() == "",
						Do: func() { env.OpenSession(a.GetSession(), "") }}}
				},
			})
		}))
})

// attemptTime returns the time a run or delivery started, or the time it was claimed if it has not started.
func attemptTime(a *runnerv1.Attempt) string {
	if a.GetStarted() != nil {
		return short(a.GetStarted())
	}
	return short(a.GetClaimed())
}

// attemptWhat returns the label for a ledger entry: a run, or a delivery with its address.
func attemptWhat(a *runnerv1.Attempt) string {
	if a.GetKind() == "delivery" {
		return kit.T("Delivery to %s", a.GetAddress())
	}
	return kit.T("Run")
}

// attemptResult returns the label and tone for the result of a run or delivery.
func attemptResult(a *runnerv1.Attempt) (string, style.Tone) {
	switch a.GetStatus() {
	case "claimed", "running":
		return kit.T("Running"), style.Primary
	case "completed":
		return kit.T("Finished"), style.Success
	case "failed":
		return kit.T("Failed"), style.Danger
	case "cancelled":
		return kit.T("Stopped"), style.Warning
	case "interrupted":
		return kit.T("Interrupted"), style.Warning
	case "missed":
		return kit.T("Missed"), style.Warning
	case "unknown":
		return kit.T("Unknown"), style.Warning
	}
	return kit.Humanize(a.GetStatus()), style.Neutral
}

// outputsTab lists a job's saved outputs beside the selected output's text.
var outputsTab = component.New(func(c *state.Ctx, props jobProps) element.Node {
	env := kit.Use(c)
	job := props.job
	saved := kit.UseQuery(c, func(ctx context.Context) (*cronv1.OutputsResponse, error) {
		return service(env).Outputs(ctx, &cronv1.JobRequest{Id: job.GetId()})
	}, progress(job))
	outputs := saved.Value.GetOutputs()
	selected, current := useRow(c, outputs, (*cronv1.Output).GetPath)
	asked := state.UseRef(c, props.open)
	state.UseEffect(c, func() state.Cleanup {
		// The view's argument can include an output number, which can be used only after the outputs have loaded.
		if n := asked.Current; n > 0 && len(outputs) > 0 {
			asked.Current = 0
			selected.Set(outputs[min(n, len(outputs))-1].GetPath())
		}
		return nil
	}, state.On(len(outputs)))
	path := ""
	if current != nil {
		path = (*current).GetPath()
	}
	text := kit.UseQuery(c, func(ctx context.Context) (*cronv1.OutputResponse, error) {
		if path == "" {
			return nil, nil
		}
		return service(env).Output(ctx, &cronv1.OutputRequest{Id: job.GetId(), Path: path})
	}, path)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Copy text"), Key: "y", Disabled: text.Value.GetText() == "", Do: func() { env.Copy(text.Value.GetText()) }},
		{Label: kit.T("Open full page"), Key: "v", Disabled: text.Value.GetText() == "", Do: func() {
			env.Push(kit.T("Output"), outputText(text.Value.GetText()))
		}},
		{Label: kit.T("Reload"), Key: "r", Do: saved.Reload},
	}},
		kit.Load(saved, func(r *cronv1.OutputsResponse) element.Node {
			table := kit.Table(kit.TableProps[*cronv1.Output]{
				Label: kit.T("Outputs"), Items: outputs, Key: (*cronv1.Output).GetPath, Selected: selected,
				Empty: kit.T("This job has no outputs yet."),
				Columns: []kit.Column[*cronv1.Output]{
					{Title: kit.T("When"), Width: style.Fr(1), Text: func(o *cronv1.Output) string { return short(o.GetAt()) }},
					{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(o *cronv1.Output) string { return kit.Size(float64(o.GetSize())) }},
				},
			})
			if path == "" {
				return table
			}
			return kit.Split("cron-outputs", 0.35, table, kit.Load(text, func(t *cronv1.OutputResponse) element.Node {
				return outputText(t.GetText())
			}))
		}))
})

// outputText shows a run's output as Markdown.
func outputText(text string) element.Node {
	return scroll(component.Selectable(component.SelectableProps{}, component.Markdown(component.MarkdownProps{Content: text})))
}

// note is an entry in a job's notepad.
type note struct {
	key, value, updated string
}

// notesTab shows a job's notepad, which its runs read and write.
var notesTab = component.New(func(c *state.Ctx, job *cronv1.Job) element.Node {
	env := kit.Use(c)
	client, id := service(env), job.GetId()
	pad := kit.UseQuery(c, func(ctx context.Context) (*cronv1.NotesResponse, error) {
		return client.Notes(ctx, &cronv1.JobRequest{Id: id})
	}, progress(job))
	// write changes the notepad and reloads it.
	write := func(ctx context.Context, request *cronv1.NoteRequest) error {
		request.Id, request.RequestId = id, uuid.NewString()
		_, err := client.Note(ctx, request)
		if err == nil {
			pad.Reload()
		}
		return err
	}
	add := kit.Action{Label: kit.T("New note"), Key: "a", Primary: true, Do: func() {
		env.Ask(kit.T("New note"), kit.FormProps{
			Message: &cronv1.NoteRequest{}, Only: []string{"key", "value"}, Lines: []string{"value"}, Yes: kit.T("Save"),
			Labels: map[string]string{"key": kit.T("Name"), "value": kit.T("Text")},
			Hints:  map[string]string{"key": kit.T("Runs use this name to find the note."), "value": kit.T("Runs read this text.")},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				return write(ctx, m.(*cronv1.NoteRequest))
			},
		})
	}}
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("The job's runs read and write these notes, so each run can see what other runs have found."),
		Actions: []kit.Action{add, {Label: kit.T("Reload"), Key: "r", Do: pad.Reload}},
	},
		kit.Load(pad, func(r *cronv1.NotesResponse) element.Node {
			notes := make([]note, 0, len(r.GetNotes()))
			for key, value := range r.GetNotes() {
				notes = append(notes, note{key: key, value: value, updated: ago(r.GetUpdated()[key])})
			}
			sort.Slice(notes, func(i, j int) bool { return notes[i].key < notes[j].key })
			edit := func(n note) {
				env.Prompt(kit.Prompt{
					Title: kit.T("Edit %s", n.key), Label: kit.T("Text"), Value: n.value, Lines: true, Yes: kit.T("Save"),
					Submit: func(ctx context.Context, value string) error {
						return write(ctx, &cronv1.NoteRequest{Key: n.key, Value: value})
					},
				})
			}
			return kit.Table(kit.TableProps[note]{
				Label: kit.T("Notes"), Items: notes, Key: func(n note) string { return n.key }, Filter: len(notes) > 8,
				Empty: kit.T("The notepad is empty."),
				Columns: []kit.Column[note]{
					{Title: kit.T("Name"), Width: style.Fr(1), Text: func(n note) string { return n.key }},
					{Title: kit.T("Text"), Width: style.Fr(3), Text: func(n note) string { return n.value }},
					{Title: kit.T("Changed"), Width: 22, Quiet: true, Text: func(n note) string { return n.updated }},
				},
				OnOpen: edit,
				Actions: func(n note) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Edit"), Key: "e", Do: func() { edit(n) }},
						{Label: kit.T("Rename"), Key: "m", Do: func() {
							env.Prompt(kit.Prompt{
								Title: kit.T("Rename %s", n.key), Label: kit.T("Name"), Value: n.key, Yes: kit.T("Rename"),
								Submit: func(ctx context.Context, key string) error {
									return write(ctx, &cronv1.NoteRequest{Key: key, From: n.key})
								},
							})
						}},
						{Label: kit.T("Delete"), Key: "d", Tone: style.Danger,
							Confirm: kit.T("Delete the note %s? The job's runs will not be able to read it anymore.", n.key),
							Run:     func(ctx context.Context) error { return write(ctx, &cronv1.NoteRequest{Key: n.key}) }},
					}
				},
			})
		}))
})
