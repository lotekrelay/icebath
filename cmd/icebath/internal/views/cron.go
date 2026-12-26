package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	cronv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// cronView lists the scheduled jobs in the profile with their runs and outputs, and the suggestions, blueprints, inbox, incidents and
// scheduler health that go with them.
func cronView() View {
	return View{
		Target: "cron", Title: "Scheduled jobs", About: "Jobs that the agent runs on a schedule, with their inbox, incidents and health",
		Group: GroupAutomate, Words: "timer schedule recurring automation blueprint suggestions inbox incidents delays",
		Render: func(open Open) m.Node { return cronPage(open) },
	}
}

// The tabs in the scheduled jobs view.
const (
	cronTabJobs        = "jobs"
	cronTabSuggestions = "suggestions"
	cronTabBlueprints  = "blueprints"
	cronTabInbox       = "inbox"
	cronTabIncidents   = "incidents"
	cronTabHealth      = "health"
)

// The parts of one job the view opens instead of its tabs.
const (
	cronDrillOutputs = "outputs"
	cronDrillNotes   = "notes"
	cronDrillRuns    = "runs"
)

// cronOpening is what a scheduled jobs view is asked to show when it opens.
type cronOpening struct {
	// tab is the tab to show
	tab string
	// ref points at the item to choose in that tab: a job by ID, name or ID prefix, an incident, a suggestion or a blueprint
	ref string
	// filter is a job ID that narrows the incidents tab to that job
	filter string
	// drill is the part of the job to open instead of the tabs
	drill string
	// create opens the form for a new job
	create bool
}

// cronOpen reads the argument a scheduled jobs view opens with: a verb that /cron, /blueprint or /suggestions takes, with the job
// it is about, or only a job.
func cronOpen(argument string) cronOpening {
	verb, rest, _ := strings.Cut(strings.TrimSpace(argument), " ")
	first, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	switch strings.ToLower(verb) {
	case "", "list":
		return cronOpening{tab: cronTabJobs}
	case "suggestions", "suggest":
		return cronOpening{tab: cronTabSuggestions, ref: first}
	case "blueprints", "blueprint", "bp":
		return cronOpening{tab: cronTabBlueprints, ref: first}
	case "inbox":
		return cronOpening{tab: cronTabInbox}
	case "incidents":
		return cronOpening{tab: cronTabIncidents, filter: first}
	case "ack":
		return cronOpening{tab: cronTabIncidents, ref: first}
	case "status", "doctor", "tick", "delays", "lift", "health":
		return cronOpening{tab: cronTabHealth}
	case "create", "new":
		return cronOpening{tab: cronTabJobs, create: true}
	case "outputs":
		return cronOpening{tab: cronTabJobs, ref: first, drill: cronDrillOutputs}
	case "notepad", "notes":
		return cronOpening{tab: cronTabJobs, ref: first, drill: cronDrillNotes}
	case "runs":
		return cronOpening{tab: cronTabJobs, ref: first, drill: cronDrillRuns}
	case "edit", "run", "stop", "cancel", "remove", "pause", "resume", "show":
		return cronOpening{tab: cronTabJobs, ref: first}
	}
	return cronOpening{tab: cronTabJobs, ref: strings.TrimSpace(argument)}
}

// cronFind returns the job that matches ref: by ID, by name or title in any letter case, or by an ID prefix of at least four
// characters. It returns nil when no job matches.
func cronFind(jobs []*cronv1.Job, ref string) *cronv1.Job {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	for _, job := range jobs {
		if job.GetId() == ref {
			return job
		}
	}
	for _, job := range jobs {
		if strings.EqualFold(job.GetName(), ref) || strings.EqualFold(job.GetTitle(), ref) {
			return job
		}
	}
	if len(ref) >= 4 {
		for _, job := range jobs {
			if strings.HasPrefix(job.GetId(), ref) {
				return job
			}
		}
	}
	return nil
}

// cronDrill is the part of one job that the view shows instead of its tabs.
type cronDrill struct {
	// kind is cronDrillOutputs, cronDrillNotes or cronDrillRuns, and empty while the tabs show
	kind string
	// job is the job's ID
	job string
}

// cronTabProps give every tab in the scheduled jobs view its data and its ways to act.
type cronTabProps struct {
	// Frame is the frame around the view, with its tabs
	Frame kit.PageProps
	// Listed is the last answer the jobs stream sent
	Listed *cronv1.ListResponse
	// Choose is the item key to choose when the tab opens, and Chosen hears which item the user chose
	Choose string
	Chosen func(key string)
	// Seq changes each time the view chooses an item itself, which draws the list again with Choose chosen
	Seq int
	// Show switches to a tab and chooses the item key there
	Show func(tab, key string)
	// Drill opens a part of the job with the ID job instead of the tabs
	Drill func(kind, job string)
	// Inbox is the profile inbox as last read
	Inbox kit.Load[*cronv1.InboxResponse]
	// Filter is a job ID that narrows the incidents tab to that job, and SetFilter changes it
	Filter    string
	SetFilter func(job string)
}

// cronPage draws the scheduled jobs view: the tabs over the jobs stream, or one part of a job instead.
var cronPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	opening := m.UseMemo(c, func() cronOpening { return cronOpen(open.Argument) }, open.Argument)
	tab, setTab := m.UseState(c, opening.tab)
	drill, setDrill := m.UseState(c, cronDrill{})
	picked, setPicked := m.UseUpdater(c, map[string]string{})
	filter, setFilter := m.UseState(c, "")
	ended, hear := cronEnded(c)
	listed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*cronv1.ListResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowCron(ctx, &cronv1.ListRequest{}, each, icebath.FollowOptions{Events: hear}).Stop
	})
	inbox := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*cronv1.InboxResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Inbox(ctx, &cronv1.InboxRequest{Limit: 200})
	}, []string{"cron"})
	seq, bump := m.UseUpdater(c, 0)
	pickIn := func(in, key string) {
		setPicked(func(old map[string]string) map[string]string {
			if old[in] == key {
				return old
			}
			next := make(map[string]string, len(old)+1)
			maps.Copy(next, old)
			next[in] = key
			return next
		})
	}
	// show switches to a tab and chooses key there, drawing the tab's list again so a list already shown chooses it too.
	show := func(to, key string) {
		if key != "" {
			pickIn(to, key)
		}
		setTab(to)
		bump(func(n int) int { return n + 1 })
	}

	// The part of a job and the form the argument asks for open once, when the jobs first arrive.
	started := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if started.Current || !ready {
			return nil
		}
		started.Current = true
		jobs := listed.GetJobs()
		if job := cronFind(jobs, opening.ref); job != nil && opening.drill != "" {
			setDrill(cronDrill{kind: opening.drill, job: job.GetId()})
		}
		if job := cronFind(jobs, opening.filter); job != nil {
			setFilter(job.GetId())
		}
		if opening.create {
			nav.Ask(func(close func()) m.Node {
				return cronEditor(cronEditorProps{Jobs: jobs, Close: close, Done: func(job string) { show(cronTabJobs, job) }})
			})
		}
		return nil
	}, ready)

	jobs := listed.GetJobs()
	choose := picked[tab]
	if choose == "" && tab == opening.tab && opening.ref != "" {
		choose = opening.ref
		if tab == cronTabJobs {
			choose = cronFind(jobs, opening.ref).GetId()
		}
	}
	incidents := 0
	for _, job := range jobs {
		if job.GetIncident() != nil {
			incidents++
		}
	}
	frame := kit.PageProps{
		Title: w.T("Scheduled jobs"), Tab: tab, OnTab: setTab, Close: open.Close,
		Tabs: []kit.Tab{
			{ID: cronTabJobs, Title: w.T("Jobs"), Count: len(jobs)},
			{ID: cronTabSuggestions, Title: w.T("Suggestions"), Count: len(listed.GetSuggestions())},
			{ID: cronTabBlueprints, Title: w.T("Blueprints")},
			{ID: cronTabInbox, Title: w.T("Inbox"), Count: int(inbox.Value.GetUnread())},
			{ID: cronTabIncidents, Title: w.T("Incidents"), Count: incidents},
			{ID: cronTabHealth, Title: w.T("Health"), Count: cronAttention(listed)},
		},
	}

	if drill.kind != "" {
		props := cronDrillProps{ID: drill.job, Job: cronFind(jobs, drill.job), Listed: listed, Close: func() { setDrill(cronDrill{}) }}
		switch drill.kind {
		case cronDrillOutputs:
			return cronOutputs(props)
		case cronDrillNotes:
			return cronNotes(props)
		case cronDrillRuns:
			return cronRuns(props)
		}
	}
	if !ready {
		return kit.Page(frame, kit.Empty(kit.EmptyProps{Loading: ended == "", Problem: ended}))
	}
	props := cronTabProps{
		Frame: frame, Listed: listed, Choose: choose, Seq: seq, Inbox: inbox, Filter: filter, SetFilter: setFilter, Show: show,
		Chosen: func(key string) { pickIn(tab, key) },
		Drill:  func(kind, job string) { setDrill(cronDrill{kind: kind, job: job}) },
	}
	switch tab {
	case cronTabSuggestions:
		return cronSuggestions(props)
	case cronTabBlueprints:
		return cronBlueprints(props)
	case cronTabInbox:
		return cronInbox(props)
	case cronTabIncidents:
		return cronIncidents(props)
	case cronTabHealth:
		return cronHealth(props)
	}
	return cronJobs(props)
})

// cronAttention counts what the scheduler reports as needing attention: a profile no scheduler serves, a scheduler problem, a job
// store that refuses writes or runs low on space, and each provider delay that holds jobs back.
func cronAttention(listed *cronv1.ListResponse) int {
	count := len(listed.GetHolds())
	if listed.GetNotice() != "" {
		count++
	}
	if listed.GetSchedulerProblem() != "" {
		count++
	}
	if store := listed.GetStore(); store != nil && (!store.GetWritable() || store.GetLow()) {
		count++
	}
	return count
}

// cronRank orders jobs into their groups: scheduled jobs first, then paused, then completed.
func cronRank(job *cronv1.Job) int {
	switch job.GetState() {
	case "paused":
		return 1
	case "completed":
		return 2
	}
	return 0
}

// cronGroup returns the heading for a job's group.
func cronGroup(w *lang.Language, job *cronv1.Job) string {
	switch cronRank(job) {
	case 1:
		return w.T("Paused")
	case 2:
		return w.T("Completed")
	}
	return w.T("Scheduled")
}

// cronHealthOf returns the tone for a job's mark and the word or two that end its row.
func cronHealthOf(w *lang.Language, job *cronv1.Job) (core.Tone, string) {
	switch {
	case job.GetRunning():
		return core.ToneGood, w.T("running")
	case job.GetHeldBy() != "":
		return core.ToneWarn, w.T("delayed")
	case job.GetIncident() != nil || job.GetFailureStreak() > 0:
		return core.ToneError, w.T("failing")
	case job.GetRetryAt() != nil:
		return core.ToneWarn, w.T("retrying")
	case job.GetState() == "paused":
		return core.ToneInfo, w.T("paused")
	case job.GetState() == "completed":
		return core.ToneInfo, w.T("done")
	case job.GetLastStatus() == "error":
		return core.ToneError, w.T("failed")
	case job.GetLastDeliveryError() != "":
		return core.ToneWarn, w.T("undelivered")
	case job.GetLastRun() == nil:
		return core.ToneInfo, ""
	}
	return core.ToneGood, ""
}

// cronStateText says in a few words how a job is doing right now.
func cronStateText(w *lang.Language, job *cronv1.Job) string {
	switch {
	case job.GetRunning():
		return w.T("Running now")
	case job.GetState() == "paused" && job.GetResumeAt() != nil:
		return w.T("Paused until %s", cronWhen(w, job.GetResumeAt()))
	case job.GetState() == "paused":
		return w.T("Paused")
	case job.GetState() == "completed":
		return w.T("Completed")
	}
	return w.T("Scheduled")
}

// cronOutcome says in words how a run ended, from the outcome word the server reports.
func cronOutcome(w *lang.Language, outcome string) string {
	switch outcome {
	case "ok":
		return w.T("Worked")
	case "error":
		return w.T("Failed")
	case "silent":
		return w.T("Had nothing to deliver")
	case "no_change":
		return w.T("Found nothing new")
	case "stopped":
		return w.T("Stopped")
	case "busy":
		return w.T("Skipped because the run before had not ended")
	}
	return outcome
}

// cronKind says in words what kind of failure an incident groups.
func cronKind(w *lang.Language, kind string) string {
	switch kind {
	case "rate_limit":
		return w.T("Provider limit")
	case "timeout":
		return w.T("Time limit")
	case "auth":
		return w.T("Sign-in")
	case "delivery":
		return w.T("Delivery")
	case "config":
		return w.T("Job settings")
	case "script":
		return w.T("Script")
	case "agent":
		return w.T("Agent")
	case "undelivered":
		return w.T("Not delivered")
	case "unknown":
		return w.T("Unknown")
	}
	return kind
}

// cronSwitch says what an on, off or default override word means for a job.
func cronSwitch(w *lang.Language, value string) string {
	switch value {
	case "on":
		return w.T("On")
	case "off":
		return w.T("Off")
	}
	return ""
}

// cronFor is a value read for one item, so a detail never shows what was read for the item chosen before.
type cronFor[T any] struct {
	// key is the item the value came from
	key string
	// value is what was read
	value T
}

// cronJobs draws the jobs tab: every job with its schedule and health, what it did last, and everything a user does with a job.
var cronJobs = m.Component(func(c *m.Ctx, p cronTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	all := p.Listed.GetJobs()
	jobs := slices.Clone(all)
	slices.SortStableFunc(jobs, func(a, b *cronv1.Job) int { return cronRank(a) - cronRank(b) })
	grouped := len(jobs) > 0 && cronRank(jobs[0]) != cronRank(jobs[len(jobs)-1])
	chosen := cronFind(jobs, p.Choose)
	if chosen == nil && len(jobs) > 0 {
		chosen = jobs[0]
	}
	id := chosen.GetId()
	failed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (cronFor[*cronv1.IncidentsResponse], error) {
		if id == "" {
			return cronFor[*cronv1.IncidentsResponse]{}, nil
		}
		answer, err := cronv1connect.NewCronServiceClient(conn).Incidents(ctx, &cronv1.IncidentsRequest{Job: id})
		return cronFor[*cronv1.IncidentsResponse]{key: id, value: answer}, err
	}, []string{"cron"}, id, chosen.GetLastRun().GetSeconds(), chosen.GetFailureStreak())
	last := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (cronFor[string], error) {
		if id == "" {
			return cronFor[string]{}, nil
		}
		service := cronv1connect.NewCronServiceClient(conn)
		outputs, err := service.Outputs(ctx, &cronv1.JobRequest{Id: id})
		if err != nil || len(outputs.GetOutputs()) == 0 {
			return cronFor[string]{key: id}, err
		}
		read, err := service.Output(ctx, &cronv1.OutputRequest{Id: id, Path: outputs.GetOutputs()[0].GetPath()})
		return cronFor[string]{key: id, value: cronAnswer(read.GetText())}, err
	}, nil, id, chosen.GetLastRun().GetSeconds(), chosen.GetRunning())

	create := func() {
		nav.Ask(func(close func()) m.Node {
			return cronEditor(cronEditorProps{Jobs: all, Close: close, Done: func(job string) { p.Show(cronTabJobs, job) }})
		})
	}
	tick := func() {
		run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := cronv1connect.NewCronServiceClient(conn).Tick(ctx, &cronv1.TickRequest{RequestId: uuid.NewString()})
			if err == nil {
				cronSaid(app, w.T("Scheduled jobs"), answer.GetSaid())
			}
			return err
		})
	}
	change := func(fn func(ctx context.Context, service cronv1connect.CronServiceClient) (*cronv1.JobResponse, error)) {
		run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := fn(ctx, cronv1connect.NewCronServiceClient(conn))
			if err == nil {
				cronSaid(app, w.T("Scheduled jobs"), answer.GetMessage())
			}
			return err
		})
	}
	when := func(title, about, action string, send func(ctx context.Context, service cronv1connect.CronServiceClient, until string) (*cronv1.JobResponse, error), needed bool) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: title, About: about, Hint: w.T("3h, 9am or tomorrow 9am"), Action: action, Close: close,
				Submit: func(_ context.Context, until string) error {
					until = strings.TrimSpace(until)
					if needed && until == "" {
						return errors.New(w.T("Say when, such as 3h, 9am or tomorrow 9am."))
					}
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.JobResponse, error) {
						return send(ctx, cronv1connect.NewCronServiceClient(conn), until)
					})
					if err == nil {
						cronSaid(app, w.T("Scheduled jobs"), answer.GetMessage())
					}
					return err
				}})
		})
	}
	runNow := func(job *cronv1.Job) {
		id, title := job.GetId(), job.GetTitle()
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Run %s now", title), Action: w.As("verb", "Run"), Close: close,
				About: w.T("The run uses the saved job. Context you add here goes to this run only."),
				Fields: []kit.Field{
					{Key: "context", Label: w.T("Context for this run"), Kind: kit.FieldLong, Hint: w.T("Focus on the release notes this time")},
					{Key: "wait", Label: w.T("Wait for the run to end and show how it went"), Kind: kit.FieldToggle, Value: "false"},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					extra := strings.TrimSpace(values["context"])
					if values["wait"] == "true" {
						nav.Ask(func(done func()) m.Node {
							return kit.Task(kit.TaskProps{Title: w.T("Running %s", title), Close: done,
								Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
									tell(w.T("The run started. This window shows how it ends."))
									answer, err := cronv1connect.NewCronServiceClient(conn).Run(ctx, &cronv1.RunRequest{Id: id, Context: extra, Wait: true,
										RequestId: uuid.NewString()})
									if err != nil {
										return "", err
									}
									if answer.GetFailure() != "" {
										return "", errors.New(answer.GetFailure())
									}
									return cmp.Or(answer.GetMessage(), cronOutcome(w, answer.GetOutcome())), nil
								}})
						})
						return nil
					}
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.JobResponse, error) {
						return cronv1connect.NewCronServiceClient(conn).Run(ctx, &cronv1.RunRequest{Id: id, Context: extra, RequestId: uuid.NewString()})
					})
					if err == nil {
						cronSaid(app, w.T("Scheduled jobs"), cmp.Or(answer.GetMessage(), w.T("Started %s.", title)))
					}
					return err
				},
			})
		})
	}

	// The note says which job runs next, since the tab already counts the jobs.
	note := ""
	var due *cronv1.Job
	for _, job := range jobs {
		if job.GetState() == "scheduled" && job.GetNextRun() != nil && (due == nil || kit.At(job.GetNextRun()).Before(kit.At(due.GetNextRun()))) {
			due = job
		}
	}
	switch {
	case due != nil:
		note = w.T("Next: %[1]s, %[2]s", kit.OneLine(cmp.Or(due.GetTitle(), due.GetId())), cronFrom(w, due.GetNextRun()))
	case len(jobs) > 0:
		note = w.T("No job is due to run")
	}
	switch {
	case p.Listed.GetNotice() != "":
		note = p.Listed.GetNotice()
	case p.Listed.GetSchedulerProblem() != "":
		note = p.Listed.GetSchedulerProblem()
	case p.Listed.GetStore() != nil && !p.Listed.GetStore().GetWritable():
		note = cmp.Or(p.Listed.GetStore().GetError(), w.T("The job store refuses writes, so due runs wait."))
	}
	page := p.Frame
	page.Note, page.Busy = note, run.Busy
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("new job"), Run: create},
		{Key: "t", Title: w.T("check now"), Run: tick},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("cron") }},
	}
	return m.Box(m.Props{Key: "cron-jobs-" + strconv.Itoa(p.Seq), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*cronv1.Job]{
		Page: page, ID: "cron-jobs", Items: jobs, Choose: p.Choose,
		Chosen: func(job *cronv1.Job) { p.Chosen(job.GetId()) },
		Empty: kit.EmptyProps{Title: w.T("No scheduled jobs"),
			About: w.T("A scheduled job runs a prompt or a script on a schedule and delivers what it finds. " +
				"Write your own, or start from a blueprint or a suggestion."),
			Action: &kit.Action{Title: w.T("New job"), Run: create}},
		Row: func(job *cronv1.Job) kit.Row {
			tone, badge := cronHealthOf(w, job)
			note := cronPhrase(cmp.Or(job.GetMeaning(), job.GetSchedule()))
			if job.GetState() == "scheduled" && job.GetNextRun() != nil {
				note = cronJoin(note, cronFrom(w, job.GetNextRun()))
			}
			row := kit.Row{Key: job.GetId(), Title: kit.OneLine(cmp.Or(job.GetTitle(), job.GetId())), Note: note, Badge: badge, Tone: tone,
				Busy: job.GetRunning(), Dim: job.GetState() != "scheduled", Find: job.GetSchedule() + " " + job.GetId() + " " + job.GetPrompt()}
			if grouped {
				row.Group = cronGroup(w, job)
			}
			return row
		},
		Detail: func(job *cronv1.Job) m.Node {
			return cronJobDetail(cronJobDetailProps{Job: job, Jobs: all, Failed: failed.Value, Last: last.Value})
		},
		Actions: func(job *cronv1.Job) []kit.Action {
			id, title := job.GetId(), job.GetTitle()
			var acts []kit.Action
			for _, verb := range job.GetActions() {
				switch verb {
				case "run":
					// The main action leads, so its button comes first.
					acts = slices.Insert(acts, 0, kit.Action{Key: "enter", Title: w.T("run now"), Main: true, Run: func() { runNow(job) }})
				case "edit":
					acts = append(acts, kit.Action{Key: "e", Title: w.T("edit"), Run: func() {
						nav.Ask(func(close func()) m.Node { return cronEditor(cronEditorProps{Job: job, Jobs: all, Close: close}) })
					}})
				case "cancel":
					acts = append(acts, kit.Action{Key: "x", Title: w.T("stop the run"), Danger: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Prompt(kit.PromptProps{Title: w.T("Stop %s?", title), Action: w.T("Stop"), Close: close,
								About: w.T("The run stops now. Say why, if you like, and the reason goes into its history."),
								Hint:  w.T("Wrong folder"),
								Submit: func(_ context.Context, reason string) error {
									answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.JobResponse, error) {
										return cronv1connect.NewCronServiceClient(conn).Cancel(ctx, &cronv1.JobRequest{Id: id, Reason: strings.TrimSpace(reason)})
									})
									if err == nil {
										cronSaid(app, w.T("Scheduled jobs"), answer.GetMessage())
									}
									return err
								}})
						})
					}})
				case "pause":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("pause"), Run: func() {
						change(func(ctx context.Context, service cronv1connect.CronServiceClient) (*cronv1.JobResponse, error) {
							return service.Pause(ctx, &cronv1.JobRequest{Id: id})
						})
					}})
				case "pause_until":
					acts = append(acts, kit.Action{Key: "p", Title: w.T("pause until"), Run: func() {
						when(w.T("Pause %s until", title), w.T("The job resumes at that time."), w.T("Pause"),
							func(ctx context.Context, service cronv1connect.CronServiceClient, until string) (*cronv1.JobResponse, error) {
								return service.Pause(ctx, &cronv1.JobRequest{Id: id, Until: until})
							}, true)
					}})
				case "resume":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("resume"), Run: func() {
						change(func(ctx context.Context, service cronv1connect.CronServiceClient) (*cronv1.JobResponse, error) {
							return service.Resume(ctx, &cronv1.ResumeRequest{Id: id, RequestId: uuid.NewString()})
						})
					}})
				case "resume_at":
					acts = append(acts, kit.Action{Key: "p", Title: w.T("resume at"), Run: func() {
						when(w.T("Resume %s at", title), w.T("The job stays paused until then."), w.T("Resume"),
							func(ctx context.Context, service cronv1connect.CronServiceClient, until string) (*cronv1.JobResponse, error) {
								return service.Resume(ctx, &cronv1.ResumeRequest{Id: id, Until: until, RequestId: uuid.NewString()})
							}, true)
					}})
				case "rearm":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("run again"), Run: func() {
						when(w.T("Run %s again", title), w.T("Say when it runs next, or leave the field blank to run it at once."), w.T("Run again"),
							func(ctx context.Context, service cronv1connect.CronServiceClient, until string) (*cronv1.JobResponse, error) {
								return service.Resume(ctx, &cronv1.ResumeRequest{Id: id, Until: until, RequestId: uuid.NewString()})
							}, false)
					}})
				case "session":
					session := job.GetSession()
					acts = append(acts, kit.Action{Key: "v", Title: w.T("open its session"), Run: func() { nav.Session(session) }})
				case "ack":
					incident := job.GetIncident().GetId()
					acts = append(acts, kit.Action{Key: "a", Title: w.T("acknowledge"), Run: func() {
						run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
							answer, err := cronv1connect.NewCronServiceClient(conn).Ack(ctx, &cronv1.AckRequest{Id: incident, RequestId: uuid.NewString()})
							if err == nil {
								cronSaid(app, w.T("Scheduled jobs"), answer.GetSaid())
							}
							return err
						})
					}})
				case "lift":
					provider := job.GetHeldBy()
					acts = append(acts, kit.Action{Key: "l", Title: w.T("lift the delay"), Run: func() {
						run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
							answer, err := cronv1connect.NewCronServiceClient(conn).Lift(ctx, &cronv1.LiftRequest{Provider: provider, RequestId: uuid.NewString()})
							if err == nil {
								cronSaid(app, w.T("Scheduled jobs"), answer.GetSaid())
							}
							return err
						})
					}})
				case "incidents":
					acts = append(acts, kit.Action{Key: "I", Title: w.T("incidents"), Run: func() {
						p.SetFilter(id)
						p.Show(cronTabIncidents, "")
					}})
				case "outputs":
					acts = append(acts, kit.Action{Key: "o", Title: w.T("outputs"), Run: func() { p.Drill(cronDrillOutputs, id) }})
				case "attempts":
					acts = append(acts, kit.Action{Key: "h", Title: w.T("runs"), Run: func() { p.Drill(cronDrillRuns, id) }})
				case "notes":
					acts = append(acts, kit.Action{Key: "N", Title: w.T("notepad"), Run: func() { p.Drill(cronDrillNotes, id) }})
				case "remove":
					acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", title), Danger: true, Action: w.T("Remove"), Close: close,
								About: w.T("Its outputs, notepad and incidents are deleted with it, and a run in progress stops."),
								Run: func(context.Context) error {
									_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.JobResponse, error) {
										return cronv1connect.NewCronServiceClient(conn).Remove(ctx, &cronv1.RemoveRequest{Id: id, RequestId: uuid.NewString()})
									})
									return err
								}})
						})
					}})
				}
			}
			acts = append(acts, kit.Action{Key: "c", Title: w.T("copy the ID"), Quiet: true, Run: func() {
				clip.Copy(id)
				cronSaid(app, w.T("Copied"), w.T("Copied job ID %s.", id))
			}})
			return acts
		},
	}))
})

// cronJobDetailProps give the detail pane for one job its data.
type cronJobDetailProps struct {
	// Job is the job
	Job *cronv1.Job
	// Jobs are every job in the profile, for the titles of the jobs this one takes context from
	Jobs []*cronv1.Job
	// Failed is the job's incident record as last read, and Last its newest output
	Failed cronFor[*cronv1.IncidentsResponse]
	Last   cronFor[string]
}

// cronJobDetail draws what a job is and how it is doing: its schedule in words, its next runs, how its last run went, an open
// incident, everything it is set to do, and its newest output.
var cronJobDetail = m.Component(func(c *m.Ctx, p cronJobDetailProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	job := p.Job
	titles := map[string]string{}
	for _, other := range p.Jobs {
		titles[other.GetId()] = other.GetTitle()
	}
	sources := make([]string, 0, len(job.GetContextFrom()))
	for _, from := range job.GetContextFrom() {
		sources = append(sources, cmp.Or(titles[from], from))
	}
	model := strings.TrimSpace(job.GetProvider() + " " + job.GetModel())
	if model == "" {
		model = w.T("As the job settings choose")
	}
	toolsets := ""
	if job.GetRestricted() {
		toolsets = cmp.Or(strings.Join(job.GetToolsets(), ", "), w.T("None"))
	}
	script := job.GetScript()
	if script != "" && job.GetInterpreter() != "" {
		script = w.T("%[1]s, run with %[2]s", script, job.GetInterpreter())
	}
	if script != "" && job.GetNoAgent() {
		script = w.T("%s, delivered without the agent", script)
	}
	triage := ""
	if t := job.GetTriage(); t.GetCriteria() != "" {
		triage = w.T("%[1]s, keeping scores from %[2]d", kit.OneLine(t.GetCriteria()), cronOr32(t.GetThreshold(), 7))
	}
	last := ""
	if job.GetLastRun() != nil {
		last = cronAt(w, job.GetLastRun())
		if status := cronOutcome(w, job.GetLastStatus()); status != "" {
			last = w.T("%[1]s, %[2]s", status, last)
		}
	}
	retry := ""
	if job.GetRetryAt() != nil {
		retry = w.T("Try %[1]d of %[2]d, %[3]s", job.GetRetryAttempt(), job.GetRetries(), cronAt(w, job.GetRetryAt()))
	}
	held := ""
	if job.GetHeldBy() != "" {
		held = w.T("%[1]s holds it back until %[2]s", job.GetHeldBy(), cronAt(w, job.GetHeldUntil()))
	}
	fired := ""
	if job.GetLastFireError() != "" {
		fired = cronJoin(job.GetLastFireError(), cronFrom(w, job.GetLastFireErrorAt()))
	}
	streak := ""
	if n := job.GetFailureStreak(); n > 0 {
		streak = w.N(n, "%d run in a row", "%d runs in a row", n)
	}
	failedRuns := ""
	if p.Failed.key == job.GetId() && p.Failed.value.GetFailedRuns() > 0 {
		n := p.Failed.value.GetFailedRuns()
		failedRuns = cronJoin(w.N(n, "%d run", "%d runs", n), w.T("the last %s", cronFrom(w, p.Failed.value.GetLastFailedRun())))
	}
	queued := ""
	if job.GetQueued() != nil {
		queued = w.T("A run waits for the current one to end, asked %s", cronFrom(w, job.GetQueued()))
	}
	session := ""
	if job.GetAttach() {
		session = cmp.Or(job.GetSession(), w.T("One session shared by every run"))
	}
	catchUp := ""
	switch job.GetCatchUp() {
	case "run":
		catchUp = w.T("Runs a missed run once")
	case "skip":
		catchUp = w.T("Skips missed runs")
	}
	repeat := job.GetRepeat()
	if n := job.GetRepeatTimes(); n > 0 && repeat == "" {
		repeat = w.N(n, "Up to %d run", "Up to %d runs", n)
	}
	speed := job.GetSpeed()
	paused := ""
	if job.GetState() == "paused" {
		paused = job.GetPausedReason()
	}
	continuity := ""
	if job.GetContinuity() {
		continuity = w.T("Each run reads what the run before it answered")
	}
	grace, limit := "", ""
	if job.GetGrace() > 0 {
		grace = w.Span(time.Duration(job.GetGrace()) * time.Second)
	}
	if job.GetLimit() > 0 {
		limit = w.Span(time.Duration(job.GetLimit()) * time.Second)
	}
	failureTo := job.GetFailureDeliverShown()
	if failureTo == job.GetDeliverShown() {
		failureTo = ""
	}

	// The next run has its own fact, so the list shows the runs after it. A job that is paused or completed does not run, so its next runs
	// stay out.
	coming := job.GetNextRun()
	if job.GetState() != "scheduled" {
		coming = nil
	}
	next := make([]string, 0, len(job.GetNextRuns()))
	for _, at := range job.GetNextRuns() {
		if coming != nil && at.GetSeconds() != coming.GetSeconds() {
			next = append(next, cronAt(w, at))
		}
	}
	// The incident's sheet takes the job's name column, so the values of both start in one column.
	var incidents []kit.Fact
	if inc := job.GetIncident(); inc != nil {
		incidents = []kit.Fact{
			{Name: w.T("Kind"), Value: cronKind(w, inc.GetKind())},
			{Name: w.T("Error"), Value: inc.GetError(), Tone: core.ToneError},
			{Name: w.T("Failures"), Value: w.Number(inc.GetFailures())},
			{Name: w.T("First"), Value: cronAt(w, inc.GetFirst())},
			{Name: w.T("Latest"), Value: cronAt(w, inc.GetLast())},
			{Name: w.T("Alerted"), Value: cronAt(w, inc.GetAlerted())},
			{Name: w.T("Acknowledged"), Value: cronAt(w, inc.GetAcked())},
		}
	}
	var output m.Node
	if p.Last.key == job.GetId() && strings.TrimSpace(p.Last.value) != "" {
		output = kit.Part(th, w.T("Newest answer"), kit.Prose(p.Last.value))
	}
	facts := []kit.Fact{
		{Name: w.T("State"), Value: cronStateText(w, job)},
		{Name: w.T("Why paused"), Value: paused, Tone: core.ToneWarn},
		{Name: w.T("Schedule"), Value: job.GetSchedule(), Code: true},
		{Name: w.As("verb", "Repeats"), Value: w.Capital(repeat)},
		{Name: w.T("Next run"), Value: cronAt(w, coming)},
		{Name: w.T("Last run"), Value: last},
		{Name: w.T("Last said"), Value: w.Capital(kit.OneLine(job.GetLastSaid()))},
		{Name: w.T("Last error"), Value: job.GetLastError(), Tone: core.ToneError},
		{Name: w.T("Not delivered"), Value: job.GetLastDeliveryError(), Tone: core.ToneWarn},
		{Name: w.T("Held back"), Value: fired, Tone: core.ToneWarn},
		{Name: w.T("Failing"), Value: streak, Tone: core.ToneError},
		{Name: w.T("Failed runs"), Value: failedRuns},
		{Name: w.As("noun", "Retry"), Value: retry, Tone: core.ToneWarn},
		{Name: w.T("Delayed"), Value: held, Tone: core.ToneWarn},
		{Name: w.T("Waiting"), Value: queued},
		{Name: w.T("Delivers to"), Value: job.GetDeliverShown()},
		{Name: w.T("Failures go to"), Value: failureTo},
		{Name: w.T("Model"), Value: model},
		{Name: w.T("Reasoning"), Value: job.GetEffort()},
		{Name: w.T("Speed"), Value: speed},
		{Name: w.T("Skills"), Value: strings.Join(job.GetSkills(), ", ")},
		{Name: w.T("Script"), Value: script, Code: true},
		{Name: w.T("Watches"), Value: job.GetMonitor(), Code: true},
		{Name: w.T("Scores output by"), Value: triage},
		{Name: w.T("Context from"), Value: strings.Join(sources, ", ")},
		{Name: w.T("Continuity"), Value: continuity},
		{Name: w.T("Toolsets"), Value: toolsets},
		{Name: w.T("Folder"), Value: kit.Tilde(job.GetWorkdir()), Code: true},
		{Name: w.T("Writable"), Value: strings.Join(job.GetWritable(), ", "), Code: true},
		{Name: w.T("Time zone"), Value: job.GetTimezone()},
		{Name: w.T("Late start"), Value: grace},
		{Name: w.T("Missed runs"), Value: catchUp},
		{Name: w.T("Session"), Value: session, Code: job.GetSession() != ""},
		{Name: w.T("Time limit"), Value: limit},
		{Name: w.T("Heading"), Value: cronSwitch(w, job.GetWrap())},
		{Name: w.T("Chat conversation"), Value: cronSwitch(w, job.GetMirror())},
		{Name: w.T("Created"), Value: cronAt(w, job.GetCreated())},
		{Name: w.T("ID"), Value: job.GetId(), Code: true},
	}
	width := kit.FactsWidth(facts, incidents)
	var incident m.Node
	if len(incidents) > 0 {
		incident = kit.Part(th, w.T("Open incident"), kit.FactsWide(incidents, width))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(job.GetTitle(), job.GetId()), cmp.Or(job.GetMeaning(), job.GetSchedule())),
		kit.FactsWide(facts, width),
		kit.Part(th, w.T("Runs after that"), kit.Items(th, core.ToneInfo, next...)),
		incident,
		kit.Part(th, w.T("Prompt"), kit.Quiet(th, job.GetPrompt())),
		output,
	)
})

// cronEnded keeps why a stream ended for good, so a view says why instead of loading forever when the server refuses its stream.
// It returns that sentence and the FollowOptions.Events that hears it.
func cronEnded(c *m.Ctx) (string, func(icebath.FollowEvent)) {
	said, setSaid := m.UseState(c, "")
	hear := m.UseCallback(c, func(event icebath.FollowEvent) {
		switch event.Kind {
		case icebath.FollowEnded:
			if event.Err != nil && !errors.Is(event.Err, context.Canceled) {
				setSaid(core.Said(event.Err))
			}
		case icebath.FollowOpened, icebath.FollowResumed:
			setSaid("")
		}
	})
	return said, hear
}

// cronSaid tells the user, under title, what a change did in the server's own words. It shows nothing when the server said nothing.
func cronSaid(app *core.App, title, text string) {
	if strings.TrimSpace(text) != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: title, Text: text, Key: title})
	}
}

// cronWarn tells the user each warning a change came back with.
func cronWarn(app *core.App, title string, notices []string) {
	for _, notice := range notices {
		if strings.TrimSpace(notice) != "" {
			app.Notify(core.Note{Tone: core.ToneWarn, Title: title, Text: notice})
		}
	}
}

// cronJoin joins the parts that say something with a comma.
func cronJoin(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, ", ")
}

// cronPhrase returns text on one line without the period that ends it, for a phrase that more words follow.
func cronPhrase(text string) string {
	return strings.TrimSuffix(kit.OneLine(text), ".")
}

// cronAnswerHeading is the heading the server puts over the answer in a run's saved output.
const cronAnswerHeading = "\n## Answer\n"

// cronAnswer returns the answer a run's saved output ends with, and the whole output when it has no answer heading.
func cronAnswer(text string) string {
	if at := strings.LastIndex(text, cronAnswerHeading); at >= 0 {
		return strings.TrimSpace(text[at+len(cronAnswerHeading):])
	}
	return text
}

// cronSplit returns the items in a list written with commas, without blanks.
func cronSplit(text string) []string {
	var items []string
	for _, item := range strings.Split(text, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// cronOr32 returns n, or fallback when n is zero.
func cronOr32(n, fallback int32) int32 {
	if n == 0 {
		return fallback
	}
	return n
}

// cronWhen returns when ts falls, in the window's language: the time of day for today, the day and the time within a week, and the
// date and the time beyond that. It returns nothing when ts is nil.
func cronWhen(w *lang.Language, ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	at := kit.At(ts)
	midnight := func(t time.Time) time.Time {
		year, month, day := t.Date()
		return time.Date(year, month, day, 0, 0, 0, 0, t.Location())
	}
	days := int(midnight(at).Sub(midnight(time.Now())).Round(time.Hour).Hours() / 24)
	clock := w.Clock(at)
	switch {
	case days == 0:
		return clock
	case days == 1:
		return w.T("Tomorrow at %s", clock)
	case days == -1:
		return w.T("Yesterday at %s", clock)
	case days > -7 && days < 7:
		return w.T("%[1]s at %[2]s", w.Day(at), clock)
	}
	return w.When(at)
}

// cronClock returns ts as a time of day, for a row under a heading that says its day, and nothing when ts is nil.
func cronClock(w *lang.Language, ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return w.Clock(kit.At(ts))
}

// cronFrom returns how long ago ts was or how soon it comes, in the window's language, and nothing when ts is nil.
func cronFrom(w *lang.Language, ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	gap := time.Until(kit.At(ts))
	if gap <= 0 {
		return kit.Since(w, kit.At(ts))
	}
	for _, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute} {
		if gap >= unit {
			return w.As("time", "in %s", w.Span(gap.Truncate(unit)))
		}
	}
	return w.T("in a moment")
}

// cronAt returns when ts falls and how far that is from now, such as "Tomorrow at 9:00 AM, in 14 hours", and nothing when ts is nil.
func cronAt(w *lang.Language, ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return cronWhen(w, ts) + ", " + cronFrom(w, ts)
}
