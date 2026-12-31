package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// jobsData is the schedules of the profile as the server keeps them up to date, which every tab of the page shares.
type jobsData = link.Data[*cronv1.ListResponse]

// schedules is the page of what the agent does at set times.
var schedules = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "schedules")
	aimed, aim := state.UseState(c, "")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch verb, _, _ := strings.Cut(strings.TrimSpace(v.Argument), " "); {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case verb == "inbox":
			show("inbox")
		case strings.HasPrefix(verb, "suggest") || strings.HasPrefix(verb, "blueprint"):
			show("ideas")
		default:
			show("schedules")
		}
	})
	data := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*cronv1.ListResponse), opts icebath.FollowOptions) error {
		return w.FollowCron(ctx, nil, emit, opts).Wait()
	})
	made := func(id string) { aim(id); show("schedules") }
	return ui.Parts("Schedules", state.Bind(at, show),
		ui.Part{ID: "schedules", Label: "Schedules", Content: scheduleList(scheduleProps{visit: v, data: data, aimed: state.Bind(aimed, aim)})},
		ui.Part{ID: "inbox", Label: "Inbox", Content: inbox(data)},
		ui.Part{ID: "ideas", Label: "Ideas", Content: ideas(ideasProps{data: data, made: made})},
		settingsform.Part("schedules", v))
})

type scheduleProps struct {
	visit shell.Visit
	data  jobsData
	aimed state.Binding[string] // The job that was just made, which opens once the list has it.
}

// jobState says how a schedule stands, as a mark and a word.
func jobState(j *cronv1.Job) (ui.State, string) {
	switch {
	case j.GetRunning():
		return ui.Working, "running"
	case j.GetIncident() != nil:
		return ui.Failed, "failing"
	case j.GetState() == "scheduled" && j.GetHeldUntil() != nil:
		return ui.Attention, "held back"
	case j.GetState() == "completed":
		return ui.Off, "completed"
	}
	return marks[j.GetState()], j.GetState()
}

// opened is a dialog of the Schedules page: what it does, and the job it is about.
type opened struct {
	what string
	job  *cronv1.Job
}

var scheduleList = component.New(func(c *state.Ctx, p scheduleProps) element.Node {
	words, chat := link.Words(c), useChat(c)
	useClock(c)
	dialogs, open := state.UseState(c, opened{})
	shut := func() { open(opened{}) }
	value, _ := p.data.Value()
	want := useAimed(c, p.visit, value, func(wanted string) (string, string) {
		for _, j := range value.GetJobs() {
			if j.GetId() == wanted || strings.EqualFold(j.GetName(), wanted) || len(wanted) >= 4 && strings.HasPrefix(j.GetId(), wanted) {
				return j.GetId(), first(j.GetTitle())
			}
		}
		return "", ""
	})
	state.UseEffect(c, func() state.Cleanup {
		if id := p.aimed.Get(); id != "" {
			p.aimed.Set("")
			want(id)
		}
		return nil
	}, state.On(p.aimed.Get()))
	run, cancel, resume, remove := useJob(c, "Run it now", runJob), useJob(c, "Stop the run", cancelJob), useJob(c, "Resume the schedule", resumeJob), useRemoveJob(c)
	ack := link.Do(c, link.Act[string]{Name: "Acknowledge the failure", Call: func(ctx context.Context, conn link.Conn, incident string) (link.Outcome, error) {
		done, err := cronv1connect.NewCronServiceClient(conn).Ack(ctx, &cronv1.AckRequest{Id: incident, RequestId: rand.Text()})
		return link.Did(done.GetSaid()), err
	}})
	lift := link.Do(c, link.Act[string]{Name: "Lift the hold", Call: func(ctx context.Context, conn link.Conn, provider string) (link.Outcome, error) {
		done, err := cronv1connect.NewCronServiceClient(conn).Lift(ctx, &cronv1.LiftRequest{Provider: provider, RequestId: rand.Text()})
		return link.Did(done.GetSaid()), err
	}})

	add := ui.Can("New schedule", "n", func() { open(opened{what: "edit"}) })
	page := []ui.Command{add, ui.Can("Scheduler", "s", func() { open(opened{what: "scheduler"}) }), ui.UseInBrowser(c, "Every option", "w", "schedules", "")}
	dialog := element.Node(nil)
	job := dialogs.job
	if i := slices.IndexFunc(value.GetJobs(), func(j *cronv1.Job) bool { return j.GetId() == job.GetId() }); i >= 0 {
		job = value.GetJobs()[i]
	}
	switch dialogs.what {
	case "edit":
		dialog = scheduleForm(scheduleFormProps{job: dialogs.job, shut: shut, made: want})
	case "history":
		dialog = history(historyProps{title: first(job.GetTitle()), origin: jobOrigin(job), shut: shut})
	case "notes":
		dialog = notes(jobProps{job: job, shut: shut})
	case "problems":
		dialog = incidents(jobProps{job: job, shut: shut})
	case "scheduler":
		dialog = scheduler(shut)
	case "context", "pause", "later":
		dialog = jobAsk(jobAskProps{opened: dialogs, shut: shut})
	}
	return ui.Show(p.data, func(l *cronv1.ListResponse) element.Node {
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, troubles(words, l, lift), ui.Browse(ui.Browser[*cronv1.Job]{
			Label: "Schedules", Items: l.GetJobs(), Key: (*cronv1.Job).GetId, Page: page,
			Row: func(j *cronv1.Job) ui.Row {
				mark, status := jobState(j)
				if j.GetState() == "scheduled" && j.GetNextRun() != nil && !j.GetRunning() {
					status = away(words, j.GetNextRun())
					if j.GetIncident() != nil {
						status = "failing, " + status
					}
				}
				return ui.Row{State: mark, Name: first(j.GetTitle()), About: j.GetMeaning(), Status: status}
			},
			Text: func(j *cronv1.Job) string {
				return j.GetPrompt() + " " + j.GetSchedule() + " " + j.GetState() + " " + j.GetId()
			},
			Commands: func(j *cronv1.Job) []ui.Command {
				do := func(label, key, what string) ui.Command { return ui.Can(label, key, func() { open(opened{what, j}) }) }
				commands := []ui.Command{do("Its runs", "v", "history")}
				// The server names what a schedule takes as it stands.
				for _, action := range j.GetActions() {
					switch action {
					case "edit":
						commands = append(commands, do("Edit", "e", "edit"))
					case "run":
						commands = append(commands, ui.Do("Run now", "r", run, j.GetId()), do("Run with a note", "shift+r", "context"))
					case "cancel":
						commands = append(commands, ui.Do("Stop the run", "x", cancel, j.GetId()))
					case "pause":
						commands = append(commands, do("Pause", "p", "pause"))
					case "resume":
						commands = append(commands, ui.Do("Resume", "u", resume, j.GetId()))
					case "resume_at":
						commands = append(commands, do("Resume later", "shift+u", "later"))
					case "rearm":
						commands = append(commands, do("Run once more", "u", "later"))
					case "session":
						commands = append(commands, ui.Can("Open the conversation", "o", func() { chat(j.GetSession()) }))
					case "ack":
						commands = append(commands, ui.Do("Acknowledge", "a", ack, j.GetIncident().GetId()))
					case "lift":
						commands = append(commands, ui.Do("Lift the hold", "l", lift, j.GetHeldBy()))
					case "incidents":
						commands = append(commands, do("Failures", "i", "problems"))
					case "notes":
						commands = append(commands, do("Notes", "t", "notes"))
					case "remove":
						commands = append(commands, ui.Do("Remove", "d", remove, removing{j.GetId(), first(j.GetTitle()), j.GetRunning()}))
					}
				}
				return commands
			},
			Detail: func(j *cronv1.Job) element.Node { return jobDetail(words, j) },
			Empty:  ui.Empty("No schedule yet", "A schedule sends a message to the agent at set times and puts the answer where you say. The Ideas tab has ones to start from.", add),
		}), dialog)
	})
})

// jobOrigin names a schedule as what starts runs. It changes as its runs start and end.
func jobOrigin(j *cronv1.Job) origin {
	return origin{"cron", j.GetId(), fmt.Sprint(j.GetRunning(), j.GetLastRun().AsTime().UnixMilli(), j.GetLastStatus(), j.GetLastFireErrorAt().AsTime().UnixMilli(), j.GetNextRun().AsTime().UnixMilli())}
}

// troubles says what keeps schedules from running, in the server's words, with what the person can do about it.
func troubles(words *lang.Language, l *cronv1.ListResponse, lift link.Doing[string, struct{}]) element.Node {
	var all []element.Node
	for _, said := range []string{l.GetNotice(), l.GetSchedulerProblem(), l.GetSuggestionsProblem()} {
		if said != "" {
			all = append(all, ui.Status(ui.Attention, said))
		}
	}
	if s := l.GetStore(); s != nil && !s.GetWritable() {
		held := ""
		if s.GetSkipped() > 0 {
			held = words.N(int(s.GetSkipped()), "\nOne run is held back so far.", "\n%d runs are held back so far.", int(s.GetSkipped()))
		}
		all = append(all, ui.Status(ui.Failed, strings.TrimSpace("The schedules cannot be saved, so runs that are due wait. "+s.GetError()+"\n"+s.GetFix()+held)))
	} else if s.GetLow() {
		all = append(all, ui.Status(ui.Attention, "Only "+words.Size(float64(s.GetFree()))+" are free where the schedules are kept."))
	}
	for _, h := range l.GetHolds() {
		text := h.GetProvider() + ": " + words.N(int(h.GetHeld()), "one schedule waits", "%d schedules wait", int(h.GetHeld())) + " for its limit to end " + away(words, h.GetUntil()) + ". " + reveal(h.GetError())
		all = append(all, component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, ui.Status(ui.Attention, text), ui.Button(ui.Do("Try now", "", lift, h.GetProvider()), false)))
	}
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// useJob is a hook for an action that names a schedule and nothing more.
func useJob(c *state.Ctx, name string, call func(ctx context.Context, cron cronv1connect.CronServiceClient, id string) (*cronv1.JobResponse, error)) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: name, Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		return told(call(ctx, cronv1connect.NewCronServiceClient(conn), id))
	}})
}

func runJob(ctx context.Context, cron cronv1connect.CronServiceClient, id string) (*cronv1.JobResponse, error) {
	return cron.Run(ctx, &cronv1.RunRequest{Id: id, RequestId: rand.Text()})
}

func cancelJob(ctx context.Context, cron cronv1connect.CronServiceClient, id string) (*cronv1.JobResponse, error) {
	return cron.Cancel(ctx, &cronv1.JobRequest{Id: id})
}

func resumeJob(ctx context.Context, cron cronv1connect.CronServiceClient, id string) (*cronv1.JobResponse, error) {
	return cron.Resume(ctx, &cronv1.ResumeRequest{Id: id, RequestId: rand.Text()})
}

// told is the outcome of an answer about a schedule.
func told(done *cronv1.JobResponse, err error) (link.Outcome, error) {
	return link.Judge(done.GetFailure() == "", cmp.Or(done.GetFailure(), done.GetMessage()), ""), err
}

// removing is a schedule to remove, with what the question says.
type removing struct {
	id, title string
	running   bool
}

func useRemoveJob(c *state.Ctx) link.Doing[removing, struct{}] {
	return link.Do(c, link.Act[removing]{Name: "Remove the schedule",
		Ask: func(r removing) *link.Question {
			text := "Its saved results, its notes and the record of its failures go with it."
			if r.running {
				text = "It runs now, and that run is stopped. " + text
			}
			return &link.Question{Title: "Remove " + r.title + "?", Text: text, Yes: "Remove", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, r removing) (link.Outcome, error) {
			return told(cronv1connect.NewCronServiceClient(conn).Remove(ctx, &cronv1.RemoveRequest{Id: r.id, RequestId: rand.Text()}))
		}})
}

type jobAskProps struct {
	opened
	shut func()
}

// pausing is what the person says about a pause.
type pausing struct{ until, why string }

// jobAsk asks what an action on a schedule needs: a note for one run, how long a pause lasts, or when it goes on.
var jobAsk = component.New(func(c *state.Ctx, p jobAskProps) element.Node {
	l, id, title := state.Use(c, link.Current), p.job.GetId(), first(p.job.GetTitle())
	did := func(name string) func(out link.Outcome) {
		return func(out link.Outcome) {
			l.Tell(link.Notice{Tone: out.Tone, Title: name, Body: out.Text()})
			p.shut()
		}
	}
	run := link.Do(c, link.Act[string]{Name: "Run it now", Done: func(_ string, out link.Outcome) { did("Run it now")(out) },
		Call: func(ctx context.Context, conn link.Conn, note string) (link.Outcome, error) {
			return told(cronv1connect.NewCronServiceClient(conn).Run(ctx, &cronv1.RunRequest{Id: id, Context: note, RequestId: rand.Text()}))
		}})
	later := link.Do(c, link.Act[string]{Name: "Resume the schedule", Done: func(_ string, out link.Outcome) { did("Resume the schedule")(out) },
		Call: func(ctx context.Context, conn link.Conn, until string) (link.Outcome, error) {
			return told(cronv1connect.NewCronServiceClient(conn).Resume(ctx, &cronv1.ResumeRequest{Id: id, Until: until, RequestId: rand.Text()}))
		}})
	pause := link.Do(c, link.Act[pausing]{Name: "Pause the schedule", Done: func(_ pausing, out link.Outcome) { did("Pause the schedule")(out) },
		Call: func(ctx context.Context, conn link.Conn, v pausing) (link.Outcome, error) {
			return told(cronv1connect.NewCronServiceClient(conn).Pause(ctx, &cronv1.JobRequest{Id: id, Until: strings.TrimSpace(v.until), Reason: strings.TrimSpace(v.why)}))
		}})
	const times = "Such as 3h, 9am or 2026-12-02T09:00."
	switch p.what {
	case "context":
		return asks(askProps{title: "Run " + title + " now", label: "What this run should know", hint: "It goes to this run alone. Ctrl+Enter runs it.", long: true, yes: "Run now", send: run.Submit, shut: p.shut})
	case "later":
		label, yes := "Resume "+title, "Resume"
		if p.job.GetState() == "completed" {
			label, yes = "Run "+title+" once more", "Set it"
		}
		return asks(askProps{title: label, label: "When", holder: "now", hint: times + " Leave it empty for now.", blank: true, yes: yes, send: later.Submit, shut: p.shut})
	}
	return dialog("Pause "+title, p.shut, func() element.Node {
		return component.Form(component.FormProps[pausing]{Action: pause.Submit, Render: func(v state.Binding[pausing]) element.Node {
			return component.Col(component.Props{Gap: 1},
				component.Input(component.InputProps{TextField: component.TextField{Placeholder: "until you resume it", Field: component.Field[string]{Props: component.Props{Label: "Until", AutoFocus: true}, Hint: times,
					Value: v.Field(func(v *pausing) *string { return &v.until })}}}),
				input("Why", "", "The schedule shows it. You can leave it empty.", v.Field(func(v *pausing) *string { return &v.why }), nil), submit("Pause"))
		}})
	})
})

// jobDetail shows what a schedule does, when, what became of its runs and everything that is set about it.
func jobDetail(words *lang.Language, j *cronv1.Job) element.Node {
	var parts []element.Node
	if i := j.GetIncident(); i != nil {
		parts = append(parts, component.Col(component.Props{}, ui.Status(ui.Failed, words.N(int(i.GetFailures()), "It failed once: ", "It failed %d times in a row: ", int(i.GetFailures()))+reveal(i.GetError())),
			ui.Quiet("Open its runs for what happened (v), run it again once it is fixed (r), or acknowledge it to hear no more about this error (a).", ui.Prose)))
	} else if j.GetLastError() != "" {
		parts = append(parts, ui.Status(ui.Attention, "The last run failed: "+reveal(j.GetLastError())))
	}
	if j.GetLastDeliveryError() != "" {
		parts = append(parts, ui.Status(ui.Failed, "The last result was not delivered: "+reveal(j.GetLastDeliveryError())))
	}
	if j.GetLastFireError() != "" {
		parts = append(parts, ui.Status(ui.Attention, "A run that was due did not start "+away(words, j.GetLastFireErrorAt())+": "+reveal(j.GetLastFireError())))
	}
	var when sheet
	mark, status := jobState(j)
	when.mark(mark, "State", status, j.GetPausedReason())
	when.add("When", j.GetMeaning(), j.GetSchedule()+zoned(j.GetTimezone()))
	switch next := j.GetNextRun(); {
	case j.GetState() == "paused":
		when.add("Next run", "None while it is paused", labelled("Goes on ", at(words, j.GetResumeAt())))
	case next != nil:
		var after []string
		for _, t := range j.GetNextRuns()[min(1, len(j.GetNextRuns())):] {
			after = append(after, "Then "+at(words, t))
		}
		when.add("Next run", at(words, next), after...)
	default:
		when.add("Next run", "None")
	}
	when.add("Waits to run now", at(words, j.GetQueued()))
	if j.GetRetryAt() != nil {
		when.mark(ui.Attention, "Tries again", at(words, j.GetRetryAt()), fmt.Sprintf("Try %d of %d, since %s.", j.GetRetryAttempt(), j.GetRetries(), cmp.Or(map[string]string{"model_unreachable": "the model could not be reached", "storage_busy": "the storage was busy"}[j.GetRetryCause()], word(j.GetRetryCause()))))
	}
	when.mark(ui.Attention, "Held until", at(words, j.GetHeldUntil()), labelled("By the limit of ", j.GetHeldBy()))
	when.add("Repeats", j.GetRepeat())
	last := ""
	if j.GetLastRun() != nil {
		last = word(j.GetLastStatus()) + ", " + at(words, j.GetLastRun())
	}
	when.mark(marks[j.GetLastStatus()], "Last run", last, reveal(j.GetLastSaid()))
	when.add("Results go to", reveal(j.GetDeliverShown()))
	if j.GetFailureDeliverShown() != j.GetDeliverShown() {
		when.add("Failures go to", reveal(j.GetFailureDeliverShown()))
	}
	parts = append(parts, ui.Sheet(when...))
	if j.GetPrompt() != "" {
		parts = append(parts, part("What it asks for", prose(j.GetPrompt())))
	}
	parts = append(parts, part("Last runs", past(pastProps{words, jobOrigin(j)})))
	if more := jobOptions(words, j); len(more) > 0 {
		parts = append(parts, part("Set for this schedule", ui.Sheet(more...)))
	}
	return stack(parts...)
}

// labelled puts words before a value, empty for no value.
func labelled(before, value string) string {
	if value == "" {
		return ""
	}
	return before + value
}

func zoned(zone string) string { return labelled(", read in the time zone ", zone) }

// jobOptions are the settings of a schedule that differ from what a new one has.
func jobOptions(words *lang.Language, j *cronv1.Job) sheet {
	var s sheet
	list := func(label string, all []string) { s.add(label, reveal(strings.Join(all, ", "))) }
	s.add("Model", strings.TrimSpace(j.GetModel()+" "+labelled("of ", j.GetProvider())))
	s.add("Reasoning effort", j.GetEffort())
	s.add("Speed", j.GetSpeed())
	list("Skills", j.GetSkills())
	s.add("Script", j.GetScript(), labelled("Run with ", j.GetInterpreter()))
	if j.GetNoAgent() {
		s.add("Agent", "Not used. The script's output is the result.")
	}
	s.add("Watches", reveal(j.GetMonitor()), "It runs only when that changed.")
	if t := j.GetTriage(); t.GetCriteria() != "" {
		s.add("Keeps from the script", reveal(t.GetCriteria()), "Scored from 0 to 10, kept from "+strconv.Itoa(int(cmp.Or(t.GetThreshold(), 7)))+".")
	}
	list("Reads the results of", j.GetContextFrom())
	if j.GetContinuity() {
		s.add("Reads its own last result", "Yes")
	}
	if j.GetAttach() {
		s.add("Conversation", "All runs share one")
	}
	if j.GetRestricted() {
		s.add("Toolsets", cmp.Or(strings.Join(j.GetToolsets(), ", "), "None"))
	}
	s.add("Folder", j.GetWorkdir())
	list("May write to", j.GetWritable())
	if j.GetRepeatTimes() > 0 {
		s.add("Runs at most", words.N(int(j.GetRepeatTimes()), "Once", "%d times", int(j.GetRepeatTimes())))
	}
	if j.GetLimit() > 0 {
		s.add("Longest run", words.Span(time.Duration(j.GetLimit())*time.Second))
	}
	if j.GetGrace() > 0 {
		s.add("May start late by", words.Span(time.Duration(j.GetGrace())*time.Second))
	}
	s.add("Missed runs", map[string]string{"run": "Run once when icebath is back", "skip": "Are skipped"}[j.GetCatchUp()])
	s.add("Heading over results", j.GetWrap())
	s.add("Results in the chat's conversation", j.GetMirror())
	return s
}

type jobProps struct {
	job  *cronv1.Job
	shut func()
}

// note is a line of a job's notepad. An empty value deletes it, and from renames it.
type note struct{ key, value, from string }

// notes shows what the runs of a schedule keep for each other, and changes it.
var notes = component.New(func(c *state.Ctx, p jobProps) element.Node {
	editing, edit := state.UseState[*note](c, nil)
	if editing != nil {
		return noteForm(noteFormProps{job: p.job.GetId(), start: *editing, shut: func() { edit(nil) }})
	}
	return reading("Notes of "+first(p.job.GetTitle()), p.shut, func() element.Node { return noteList(noteListProps{p, func(n note) { edit(&n) }}) })
})

// writeNote sets, renames or deletes a note.
func writeNote(ctx context.Context, conn link.Conn, job string, n note) (link.Outcome, error) {
	_, err := cronv1connect.NewCronServiceClient(conn).Note(ctx, &cronv1.NoteRequest{Id: job, Key: strings.TrimSpace(n.key), Value: n.value, From: n.from, RequestId: rand.Text()})
	return link.Outcome{}, err
}

type noteFormProps struct {
	job   string
	start note
	shut  func()
}

// noteForm writes a note. It stands in place of the list, which reads the notes anew once it is back.
var noteForm = component.New(func(c *state.Ctx, p noteFormProps) element.Node {
	save := link.Do(c, link.Act[note]{Name: "Save the note", Done: func(note, link.Outcome) { p.shut() },
		Call: func(ctx context.Context, conn link.Conn, n note) (link.Outcome, error) {
			return writeNote(ctx, conn, p.job, n)
		}})
	title := "Write a note"
	if p.start.from != "" {
		title = "Change the note " + first(p.start.from)
	}
	return dialog(title, p.shut, func() element.Node {
		return component.Form(component.FormProps[note]{Field: component.Field[note]{Value: state.Default(p.start)}, Action: func(ctx context.Context, n note) error {
			if n.from == strings.TrimSpace(n.key) {
				n.from = "" // Only the text changed.
			}
			return save.Submit(ctx, n)
		}, Render: func(n state.Binding[note]) element.Node {
			return component.Col(component.Props{Gap: 1},
				component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Name", AutoFocus: true}, Required: true, Value: n.Field(func(n *note) *string { return &n.key })}}}),
				component.TextArea(component.TextAreaProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Text"}, Required: true, Value: n.Field(func(n *note) *string { return &n.value })}}, Rows: 5, MaxRows: 10, ExternalEditor: true}),
				submit("Save"))
		}})
	})
})

type noteListProps struct {
	jobProps
	edit func(note)
}

var noteList = component.New(func(c *state.Ctx, p noteListProps) element.Node {
	words, id := link.Words(c), p.job.GetId()
	kept := link.Load(c, func(ctx context.Context, conn link.Conn) (*cronv1.NotesResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Notes(ctx, &cronv1.JobRequest{Id: id})
	}, id, p.job.GetLastRun().AsTime().UnixMilli())
	remove := link.Do(c, link.Act[string]{Name: "Delete the note", Done: func(string, link.Outcome) { kept.Reload() },
		Ask: func(key string) *link.Question {
			return &link.Question{Title: "Delete the note " + first(key) + "?", Text: "The next run of the schedule no longer reads it.", Yes: "Delete", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, key string) (link.Outcome, error) {
			return writeNote(ctx, conn, id, note{key: key})
		}})
	add := ui.Can("Write a note", "n", func() { p.edit(note{}) })
	return ui.Show(kept, func(r *cronv1.NotesResponse) element.Node {
		return ui.Page([]element.Node{ui.Buttons(false, add)}, ui.Browse(ui.Browser[string]{Label: "Notes", Items: slices.Sorted(maps.Keys(r.GetNotes())), Key: func(k string) string { return k }, Page: []ui.Command{add},
			Row: func(k string) ui.Row {
				return ui.Row{Name: first(k), About: first(r.GetNotes()[k]), Status: away(words, r.GetUpdated()[k])}
			},
			Text: func(k string) string { return r.GetNotes()[k] },
			Commands: func(k string) []ui.Command {
				return []ui.Command{ui.Can("Change", "e", func() { p.edit(note{k, r.GetNotes()[k], k}) }), ui.Do("Delete", "d", remove, k)}
			},
			Detail: func(k string) element.Node { return prose(r.GetNotes()[k]) },
			Empty:  ui.Empty("No notes", "The runs of a schedule can keep notes for the runs after them, such as what they reported already.", add)}))
	})
})

// incidents shows the failures of a schedule: each error with how often it came, and whether it is over.
var incidents = component.New(func(c *state.Ctx, p jobProps) element.Node {
	return reading("Failures of "+first(p.job.GetTitle()), p.shut, func() element.Node { return incidentList(p) })
})

var incidentList = component.New(func(c *state.Ctx, p jobProps) element.Node {
	words, id := link.Words(c), p.job.GetId()
	all := link.Load(c, func(ctx context.Context, conn link.Conn) (*cronv1.IncidentsResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Incidents(ctx, &cronv1.IncidentsRequest{Job: id})
	}, id, p.job.GetLastRun().AsTime().UnixMilli(), p.job.GetIncident().GetId())
	ack := link.Do(c, link.Act[string]{Name: "Acknowledge the failure", Done: func(string, link.Outcome) { all.Reload() }, Call: func(ctx context.Context, conn link.Conn, incident string) (link.Outcome, error) {
		done, err := cronv1connect.NewCronServiceClient(conn).Ack(ctx, &cronv1.AckRequest{Id: incident, RequestId: rand.Text()})
		return link.Did(done.GetSaid()), err
	}})
	return ui.Show(all, func(r *cronv1.IncidentsResponse) element.Node {
		counted := "No run failed"
		if n := int(r.GetFailedRuns()); n > 0 {
			counted = words.N(n, "One run failed", "%d runs failed", n) + ", the last " + away(words, r.GetLastFailedRun())
		}
		return ui.Page([]element.Node{ui.Quiet(counted)}, ui.Browse(ui.Browser[*cronv1.Incident]{Label: "Failures", Items: r.GetIncidents(), Key: (*cronv1.Incident).GetId,
			Row: func(i *cronv1.Incident) ui.Row {
				return ui.Row{State: marks[i.GetState()], Name: words.Capital(word(i.GetKind())), About: first(i.GetError()), Status: i.GetState() + ", " + away(words, i.GetLast())}
			},
			Commands: func(i *cronv1.Incident) []ui.Command {
				if i.GetState() != "detected" && i.GetState() != "alerted" {
					return nil
				}
				return []ui.Command{ui.Do("Acknowledge", "a", ack, i.GetId())}
			},
			Detail: func(i *cronv1.Incident) element.Node {
				var facts sheet
				facts.add("Kind", word(i.GetKind()))
				facts.add("Failures", strconv.Itoa(int(i.GetFailures())))
				facts.add("First", at(words, i.GetFirst()))
				facts.add("Last", at(words, i.GetLast()))
				facts.add("You were told", at(words, i.GetAlerted()))
				facts.add("Acknowledged", at(words, i.GetAcked()))
				facts.add("Over", at(words, i.GetClosed()))
				return stack(prose(i.GetError()), ui.Sheet(facts...))
			},
			Empty: ui.Empty("No failure", "When runs fail in a row, the error is here with how often it came.", ui.Can("Close", "", p.shut))}))
	})
})

type schedulerProps = func()

// scheduler says whether the schedules are being checked, in the server's lines, and checks them now.
var scheduler = component.New(func(c *state.Ctx, shut schedulerProps) element.Node {
	return dialog("The scheduler", shut, func() element.Node { return schedulerState(struct{}{}) })
})

var schedulerState = component.New(func(c *state.Ctx, _ struct{}) element.Node {
	words := link.Words(c)
	status := link.Load(c, func(ctx context.Context, conn link.Conn) (*cronv1.StatusResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Status(ctx, &cronv1.StatusRequest{})
	})
	state.UseInterval(c, readEvery, status.Reload)
	tick := link.Do(c, link.Act[struct{}]{Name: "Run what is due", Inline: true, Done: func(struct{}, link.Outcome) { status.Reload() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := cronv1connect.NewCronServiceClient(conn).Tick(ctx, &cronv1.TickRequest{RequestId: rand.Text()})
			return link.Did(done.GetSaid()), err
		}})
	return ui.Show(status, func(s *cronv1.StatusResponse) element.Node {
		head := ui.Status(ui.Good, "It checks the schedules")
		if !s.GetServed() {
			head = ui.Status(ui.Failed, "Nothing checks the schedules")
		}
		var facts sheet
		facts.add("Scheduler", s.GetScheduler(), s.GetSchedulerProblem())
		facts.add("Schedules that are on", strconv.Itoa(int(s.GetActive())))
		facts.add("Running now", strconv.Itoa(int(s.GetRunning())))
		facts.add("Late", strconv.Itoa(int(s.GetOverdue())))
		if s.GetNext() != nil {
			facts.add("Next", first(s.GetNext().GetTitle()), at(words, s.GetNext().GetNextRun()))
		}
		facts.add("Last check", at(words, s.GetTicker().GetBeat()), labelled("On ", s.GetTicker().GetHost()))
		facts.mark(ui.Failed, "Went wrong", s.GetTicker().GetError(), s.GetTicker().GetFix())
		lines := make([]element.Node, len(s.GetLines()))
		for i, line := range s.GetLines() {
			lines[i] = ui.Quiet(line, ui.Prose)
		}
		return stack(head, component.Col(component.Props{}, lines...), ui.Sheet(facts...), ui.Outcome(tick), actions(ui.Do("Run what is due now", "", tick, struct{}{})))
	})
})
