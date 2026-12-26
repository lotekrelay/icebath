package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	cronv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// cronSuggestions draws the suggestions tab: the jobs the agent or the catalog proposed, which run only once the user schedules them.
var cronSuggestions = m.Component(func(c *m.Ctx, p cronTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	suggestions := p.Listed.GetSuggestions()

	catalog := func() {
		run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := cronv1connect.NewCronServiceClient(conn).Catalog(ctx, &cronv1.CatalogRequest{RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if n := len(answer.GetAdded()); n > 0 {
				cronSaid(app, w.T("Scheduled jobs"), w.N(n, "Added %d starter to the suggestions.", "Added %d starters to the suggestions.", n))
			} else {
				cronSaid(app, w.T("Scheduled jobs"), w.T("No starter was added. Each one was offered before, or the list is full."))
			}
			return nil
		})
	}
	sweep := func() {
		run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := cronv1connect.NewCronServiceClient(conn).ClearSuggestions(ctx, &cronv1.ClearSuggestionsRequest{RequestId: uuid.NewString()})
			if err == nil {
				n := answer.GetCleared()
				cronSaid(app, w.T("Scheduled jobs"), w.N(n, "Cleared %d accepted suggestion.", "Cleared %d accepted suggestions.", n))
			}
			return err
		})
	}
	page := p.Frame
	page.Busy = run.Busy
	page.Note = p.Listed.GetSuggestionsProblem()
	page.Actions = []kit.Action{
		{Key: "n", Title: w.T("add the starters"), Run: catalog},
		{Key: "D", Title: w.T("clear accepted"), Run: sweep},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("cron") }},
	}
	return kit.Browse(kit.BrowseProps[*cronv1.Suggestion]{
		Page: page, ID: "cron-suggestions", Items: suggestions, Choose: p.Choose,
		Chosen: func(suggestion *cronv1.Suggestion) { p.Chosen(suggestion.GetId()) },
		Empty: kit.EmptyProps{Title: w.T("No suggestions"), Problem: p.Listed.GetSuggestionsProblem(),
			About:  w.T("Suggestions are jobs the agent or the starter catalog proposes. A suggestion runs only after you schedule it."),
			Action: &kit.Action{Title: w.T("Add the starters"), Run: catalog}},
		Row: func(suggestion *cronv1.Suggestion) kit.Row {
			return kit.Row{Key: suggestion.GetId(), Title: kit.OneLine(cmp.Or(suggestion.GetTitle(), suggestion.GetId())),
				Note: cronPhrase(cmp.Or(suggestion.GetMeaning(), suggestion.GetSchedule())), Badge: cronSource(w, suggestion.GetSource()), Plain: true,
				Find: suggestion.GetSchedule() + " " + suggestion.GetDescription() + " " + suggestion.GetPrompt()}
		},
		Detail: func(suggestion *cronv1.Suggestion) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(suggestion.GetTitle(), suggestion.GetId()), suggestion.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("When"), Value: suggestion.GetMeaning()},
					{Name: w.T("Schedule"), Value: suggestion.GetSchedule(), Code: true},
					{Name: w.T("Proposed by"), Value: cronProposer(w, suggestion.GetSource())},
					{Name: w.T("ID"), Value: suggestion.GetId(), Code: true},
				}),
				kit.Part(th, w.T("Prompt"), kit.Quiet(th, suggestion.GetPrompt())),
			)
		},
		Actions: func(suggestion *cronv1.Suggestion) []kit.Action {
			id, title := suggestion.GetId(), cmp.Or(suggestion.GetTitle(), suggestion.GetId())
			return []kit.Action{
				{Key: "enter", Title: w.T("schedule"), Main: true, Run: func() {
					run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
						answer, err := cronv1connect.NewCronServiceClient(conn).Accept(ctx, &cronv1.SuggestionRequest{Id: id, RequestId: uuid.NewString()})
						if err == nil {
							cronSaid(app, w.T("Scheduled jobs"), w.T("Scheduled %s.", cmp.Or(answer.GetJob().GetTitle(), title)))
							cronWarn(app, w.T("Scheduled jobs"), answer.GetNotices())
							p.Show(cronTabJobs, answer.GetJob().GetId())
						}
						return err
					})
				}},
				{Key: "d", Title: w.T("dismiss"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Dismiss %s?", title), Danger: true, Action: w.T("Dismiss"), Close: close,
							About: w.T("A dismissed suggestion is never offered again."),
							Run: func(context.Context) error {
								_, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*cronv1.DismissResponse, error) {
									return cronv1connect.NewCronServiceClient(conn).Dismiss(ctx, &cronv1.SuggestionRequest{Id: id, RequestId: uuid.NewString()})
								})
								return err
							}})
					})
				}},
			}
		},
	})
})

// cronSource says in a word who proposed a suggestion, for the end of its row, from the source word the server reports.
func cronSource(w *lang.Language, source string) string {
	switch source {
	case "catalog":
		return w.T("starter")
	case "agent":
		return w.T("agent")
	}
	return source
}

// cronProposer says who proposed a suggestion, for its detail.
func cronProposer(w *lang.Language, source string) string {
	switch source {
	case "catalog":
		return w.T("The starter catalog")
	case "agent":
		return w.T("The agent")
	}
	return source
}

// cronBlueprints draws the blueprints tab: the job templates built in and offered by extensions, which become a job once the user
// fills in their values.
var cronBlueprints = m.Component(func(c *m.Ctx, p cronTabProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*cronv1.BlueprintsResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Blueprints(ctx, &cronv1.BlueprintsRequest{})
	}, []string{"cron", "extensions"})
	blueprints := listed.Value.GetBlueprints()
	page := p.Frame
	page.Busy = listed.Loading && listed.Ready
	page.Note = w.N(len(blueprints), "%d blueprint", "%d blueprints", len(blueprints))
	return kit.Browse(kit.BrowseProps[*cronv1.Blueprint]{
		Page: page, ID: "cron-blueprints", Items: blueprints, Choose: p.Choose,
		Chosen: func(blueprint *cronv1.Blueprint) { p.Chosen(blueprint.GetKey()) },
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No blueprints"),
			About: w.T("A blueprint is a ready job that asks only for a few values, such as a time or a topic. Extensions can add more.")},
		Row: func(blueprint *cronv1.Blueprint) kit.Row {
			return kit.Row{Key: blueprint.GetKey(), Title: kit.OneLine(cmp.Or(blueprint.GetTitle(), blueprint.GetKey())),
				Note: kit.OneLine(blueprint.GetDescription()), Badge: kit.OneLine(blueprint.GetPlugin()), Plain: true,
				Group: kit.OneLine(cmp.Or(blueprint.GetCategoryTitle(), blueprint.GetCategory())), Find: blueprint.GetKey() + " " + blueprint.GetCategory()}
		},
		Detail: func(blueprint *cronv1.Blueprint) m.Node {
			// Each value the blueprint asks for reads as a fact: what it is for, then what it is when left blank.
			asks := make([]kit.Fact, 0, len(blueprint.GetSlots()))
			for _, slot := range blueprint.GetSlots() {
				about := []string{slot.GetHelp()}
				switch {
				case slot.GetDefault() != "":
					about = append(about, w.T("Left blank, it is %s.", slot.GetDefault()))
				case slot.GetOptional():
					about = append(about, w.T("It may be left blank."))
				}
				asks = append(asks, kit.Fact{Name: cmp.Or(slot.GetLabel(), slot.GetName()),
					Value: cmp.Or(strings.TrimSpace(strings.Join(about, " ")), w.T("You give it when you set up the job."))})
			}
			var asked m.Node
			if len(asks) > 0 {
				asked = kit.Facts(asks)
			}
			deliver, code := blueprint.GetDeliver(), true
			if deliver == "" || deliver == "origin" {
				deliver, code = w.T("The chat where it is made, or icebath notices"), false
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(blueprint.GetTitle(), blueprint.GetKey()), blueprint.GetDescription()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Offered by"), Value: blueprint.GetPlugin()},
					{Name: w.T("Delivers to"), Value: deliver, Code: code},
					{Name: w.T("Skills"), Value: strings.Join(blueprint.GetSkills(), ", ")},
				}),
				kit.Part(th, w.T("Asks for"), asked),
			)
		},
		Actions: func(blueprint *cronv1.Blueprint) []kit.Action {
			key := blueprint.GetKey()
			return []kit.Action{
				{Key: "enter", Title: w.T("set up"), Main: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return cronFiller(cronFillerProps{Blueprint: blueprint, Close: close, Done: func(job string) { p.Show(cronTabJobs, job) }})
					})
				}},
				{Key: "a", Title: w.T("set up with the agent"), Run: func() { nav.Command("/blueprint " + key) }},
			}
		},
	})
})

// cronInbox draws the inbox tab: the finished runs that jobs filed into the profile inbox, to open and to mark read.
var cronInbox = m.Component(func(c *m.Ctx, p cronTabProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	items := p.Inbox.Value.GetItems()
	mark := func(session string, read bool, then ...func()) {
		run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
			_, err := cronv1connect.NewCronServiceClient(conn).MarkInbox(ctx, &cronv1.MarkInboxRequest{Session: session, Read: read})
			return err
		}, append([]func(){p.Inbox.Reload}, then...)...)
	}
	page := p.Frame
	page.Busy = run.Busy || (p.Inbox.Loading && p.Inbox.Ready)
	// The tab counts what is unread, so the note counts every result.
	if len(items) > 0 {
		page.Note = w.N(len(items), "%d result", "%d results", len(items))
	}
	page.Actions = []kit.Action{{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("cron") }}}
	return kit.Browse(kit.BrowseProps[*cronv1.InboxItem]{
		Page: page, ID: "cron-inbox", Items: items, Choose: p.Choose,
		Chosen: func(item *cronv1.InboxItem) { p.Chosen(item.GetSession()) },
		Empty: kit.EmptyProps{Loading: !p.Inbox.Ready && p.Inbox.Problem == "", Problem: p.Inbox.Problem, Title: w.T("Nothing in the inbox"),
			About: w.T("A job that delivers to the inbox files each result here, so you read it when you like.")},
		Row: func(item *cronv1.InboxItem) kit.Row {
			row := kit.Row{Key: item.GetSession(), Title: kit.OneLine(cmp.Or(item.GetJobName(), item.GetJob())), Note: kit.OneLine(item.GetPreview()),
				Badge: cronClock(w, item.GetDelivered()), Tone: core.ToneGood, Busy: item.GetRunning(), Dim: !item.GetUnread(),
				Group: kit.Day(w, kit.At(item.GetDelivered()))}
			if item.GetFailure() {
				row.Tone = core.ToneError
			}
			if item.GetUnread() {
				row.Badge = cronJoin(w.As("state", "new"), row.Badge)
			}
			return row
		},
		Detail: func(item *cronv1.InboxItem) m.Node {
			state := w.As("state", "Read")
			if item.GetUnread() {
				state = w.T("Not read yet")
			}
			if item.GetRunning() {
				state = cronJoin(state, w.T("still replying"))
			}
			failure := ""
			if item.GetFailure() {
				failure = w.T("This is a failure notice.")
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(item.GetJobName(), item.GetJob())), ""),
				kit.Facts([]kit.Fact{
					{Name: w.T("Filed"), Value: cronAt(w, item.GetDelivered())},
					{Name: w.T("State"), Value: state},
					{Name: w.T("Failure"), Value: failure, Tone: core.ToneError},
					{Name: w.T("Job"), Value: item.GetJob(), Code: true},
					{Name: w.T("Session"), Value: item.GetSession(), Code: true},
				}),
				kit.Part(th, w.As("noun", "Preview"), kit.Quiet(th, item.GetPreview())),
			)
		},
		Actions: func(item *cronv1.InboxItem) []kit.Action {
			session, job := item.GetSession(), item.GetJob()
			acts := []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Run: func() {
				if item.GetUnread() {
					mark(session, true)
				}
				nav.Session(session)
			}}}
			if item.GetUnread() {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("mark read"), Run: func() { mark(session, true) }})
			} else {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("mark unread"), Run: func() { mark(session, false) }})
			}
			acts = append(acts, kit.Action{Title: w.T("show the job"), Run: func() { p.Show(cronTabJobs, job) }})
			return acts
		},
	})
})

// cronIncidents draws the incidents tab: the runs that failed the same way in a row, grouped per job with the newest activity first,
// and the acknowledgement that quiets repeat alerts.
var cronIncidents = m.Component(func(c *m.Ctx, p cronTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	run := kit.UseRun(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*cronv1.IncidentsResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Incidents(ctx, &cronv1.IncidentsRequest{Job: p.Filter})
	}, []string{"cron"}, p.Filter)
	incidents := listed.Value.GetIncidents()
	job := cronFind(p.Listed.GetJobs(), p.Filter)

	page := p.Frame
	page.Busy = run.Busy || (listed.Loading && listed.Ready)
	open := 0
	for _, incident := range incidents {
		if cronOpenIncident(incident) {
			open++
		}
	}
	// The tab counts the jobs with an open incident, so the note appears only while the tab shows one job.
	if p.Filter != "" {
		runs := ""
		if n := listed.Value.GetFailedRuns(); n > 0 {
			runs = w.N(n, "%d failed run", "%d failed runs", n)
		}
		page.Note = cronJoin(w.T("For %s", cmp.Or(job.GetTitle(), p.Filter)), w.T("%d open", open), runs)
		page.Actions = []kit.Action{{Key: "F", Title: w.T("every job"), Run: func() { p.SetFilter("") }}}
	}
	return kit.Browse(kit.BrowseProps[*cronv1.Incident]{
		Page: page, ID: "cron-incidents", Items: incidents, Choose: p.Choose,
		Chosen: func(incident *cronv1.Incident) { p.Chosen(incident.GetId()) },
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No incidents"),
			About: w.T("When a job fails the same way more than once, its failures are grouped into an incident here, and you are alerted once.")},
		Row: func(incident *cronv1.Incident) kit.Row {
			row := kit.Row{Key: incident.GetId(), Title: kit.OneLine(cmp.Or(incident.GetJobName(), incident.GetJob())),
				Note: cronJoin(cronKind(w, incident.GetKind()), kit.OneLine(incident.GetError())), Badge: cronIncidentState(w, incident),
				Tone: core.ToneGood, Dim: !cronOpenIncident(incident), Find: incident.GetId(), Group: w.T("Closed")}
			if cronOpenIncident(incident) {
				row.Tone, row.Group = core.ToneError, w.As("state", "Open")
				if incident.GetAcked() != nil {
					row.Tone = core.ToneWarn
				}
			}
			return row
		},
		Detail: func(incident *cronv1.Incident) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(incident.GetJobName(), incident.GetJob())), cronKind(w, incident.GetKind())),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: w.Capital(cronIncidentState(w, incident))},
					{Name: w.T("Error"), Value: incident.GetError(), Tone: core.ToneError},
					{Name: w.T("Failures"), Value: w.Number(incident.GetFailures())},
					{Name: w.T("First"), Value: cronAt(w, incident.GetFirst())},
					{Name: w.T("Latest"), Value: cronAt(w, incident.GetLast())},
					{Name: w.T("Alerted"), Value: cronAt(w, incident.GetAlerted())},
					{Name: w.T("Acknowledged"), Value: cronAt(w, incident.GetAcked())},
					{Name: w.T("Closed"), Value: cronAt(w, incident.GetClosed())},
					{Name: w.T("ID"), Value: incident.GetId(), Code: true},
				}),
			)
		},
		Actions: func(incident *cronv1.Incident) []kit.Action {
			id, job := incident.GetId(), incident.GetJob()
			acts := []kit.Action{{Key: "enter", Title: w.T("show the job"), Main: true, Run: func() { p.Show(cronTabJobs, job) },
				Off: off(cronFind(p.Listed.GetJobs(), job) == nil, w.T("The job was removed."))}}
			acts = append(acts, kit.Action{Key: "a", Title: w.T("acknowledge"),
				Off: off(!cronOpenIncident(incident) || incident.GetAcked() != nil, w.T("Only an open incident that nobody acknowledged yet can be acknowledged.")),
				Run: func() {
					run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
						answer, err := cronv1connect.NewCronServiceClient(conn).Ack(ctx, &cronv1.AckRequest{Id: id, RequestId: uuid.NewString()})
						if err == nil {
							cronSaid(app, w.T("Scheduled jobs"), answer.GetSaid())
						}
						return err
					}, listed.Reload)
				}})
			return acts
		},
	})
})

// cronOpenIncident reports whether an incident still groups failures, rather than being resolved or closed.
func cronOpenIncident(incident *cronv1.Incident) bool {
	return incident.GetState() == "detected" || incident.GetState() == "alerted"
}

// cronIncidentState says in a word or two where an incident is in its life.
func cronIncidentState(w *lang.Language, incident *cronv1.Incident) string {
	switch incident.GetState() {
	case "detected":
		if incident.GetAcked() != nil {
			return w.T("acknowledged")
		}
		return w.As("state", "open")
	case "alerted":
		if incident.GetAcked() != nil {
			return w.T("acknowledged")
		}
		return w.T("alerted")
	case "resolved":
		return w.T("resolved")
	case "closed":
		return w.T("closed")
	}
	return incident.GetState()
}

// cronHealth draws the health tab: whether a scheduler serves the profile's jobs, its heartbeat, the job store, the provider delays
// that hold jobs back, and what the job doctor finds.
var cronHealth = m.Component(func(c *m.Ctx, p cronTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*cronv1.StatusResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Status(ctx, &cronv1.StatusRequest{})
	}, []string{"cron"})
	doctor := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*cronv1.DoctorResponse, error) {
		return cronv1connect.NewCronServiceClient(conn).Doctor(ctx, &cronv1.DoctorRequest{})
	}, []string{"cron"})
	reread := func() {
		status.Reload()
		doctor.Reload()
	}
	tick := func() {
		run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := cronv1connect.NewCronServiceClient(conn).Tick(ctx, &cronv1.TickRequest{RequestId: uuid.NewString()})
			if err == nil {
				cronSaid(app, w.T("Scheduled jobs"), answer.GetSaid())
			}
			return err
		}, reread)
	}
	lift := func(provider string) {
		run.Do(w.T("Scheduled jobs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := cronv1connect.NewCronServiceClient(conn).Lift(ctx, &cronv1.LiftRequest{Provider: provider, RequestId: uuid.NewString()})
			if err == nil {
				cronSaid(app, w.T("Scheduled jobs"), answer.GetSaid())
			}
			return err
		}, reread)
	}

	page := p.Frame
	page.Busy = run.Busy || status.Loading || doctor.Loading
	page.Actions = []kit.Action{
		{Key: "t", Title: w.T("check now"), Run: tick},
		{Key: "w", Title: w.T("explain a schedule"), Run: func() {
			nav.Ask(func(close func()) m.Node { return cronExplainer(cronExplainerProps{Close: close}) })
		}},
		{Key: "R", Title: w.T("refresh"), Run: reread},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("cron") }},
	}
	if !status.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: status.Problem == "", Problem: status.Problem}))
	}
	said := status.Value
	heading, tone := w.T("The jobs run on schedule"), core.ToneGood
	if !said.GetServed() {
		heading, tone = w.T("No scheduler checks these jobs"), core.ToneError
	}
	// The heading says how the scheduler does, so the note says only what the server notices beyond it.
	page.Note = p.Listed.GetNotice()

	ticker := said.GetTicker()
	beat := ""
	if ticker != nil {
		beat = cronFrom(w, ticker.GetBeat())
		switch {
		case !ticker.GetAlive():
			beat = cronJoin(beat, w.T("its process is gone"))
		case !ticker.GetFresh():
			beat = cronJoin(beat, w.T("late"))
		}
	}
	host := ""
	if ticker.GetHost() != "" || ticker.GetPid() > 0 {
		host = w.T("%[1]s, process %[2]d", ticker.GetHost(), ticker.GetPid())
	}
	store := cronStoreFacts(w, said.GetStore())
	next := ""
	if job := said.GetNext(); job != nil {
		next = w.T("%[1]s, %[2]s", cmp.Or(job.GetTitle(), job.GetId()), cronAt(w, job.GetNextRun()))
	}
	facts := append([]kit.Fact{
		{Name: w.T("Scheduler"), Value: cmp.Or(said.GetScheduler(), w.T("Built in"))},
		{Name: w.T("Problem"), Value: said.GetSchedulerProblem(), Tone: core.ToneError},
		{Name: w.T("Last check"), Value: beat},
		{Name: w.T("Last clean check"), Value: cronFrom(w, ticker.GetGood())},
		{Name: w.T("Checked by"), Value: host},
		{Name: w.T("Check error"), Value: ticker.GetError(), Tone: core.ToneError},
		{Name: w.T("Fix"), Value: ticker.GetFix()},
		{Name: w.T("Active jobs"), Value: w.Number(said.GetActive())},
		{Name: w.T("Running"), Value: w.Number(said.GetRunning())},
		{Name: w.T("Overdue"), Value: cronCount(w, said.GetOverdue()), Tone: core.ToneWarn},
		{Name: w.T("Next run"), Value: next},
	}, store...)

	// The facts give the scheduler's report in this computer's time, so the report's own lines, which say the same, stay out. The
	// heading's color says how the scheduler does.
	holds := make([][]kit.Fact, 0, len(p.Listed.GetHolds()))
	for _, hold := range p.Listed.GetHolds() {
		kind := w.T("Rate limit")
		if hold.GetKind() == "quota" {
			kind = w.T("Quota")
		}
		main := ""
		if hold.GetMain() {
			main = w.T("Jobs that follow the main model wait too")
		}
		holds = append(holds, []kit.Fact{
			{Name: w.T("Kind"), Value: kind},
			{Name: w.T("Until"), Value: cronAt(w, hold.GetUntil()), Tone: core.ToneWarn},
			{Name: w.T("Since"), Value: cronAt(w, hold.GetSince())},
			{Name: w.T("Jobs held"), Value: w.Number(hold.GetHeld())},
			{Name: w.T("Started by"), Value: cmp.Or(cronFind(p.Listed.GetJobs(), hold.GetJob()).GetTitle(), hold.GetJob())},
			{Name: w.T("Error"), Value: hold.GetError(), Tone: core.ToneError},
			{Name: w.T("Main model"), Value: main},
		})
	}
	width := kit.FactsWidth(append([][]kit.Fact{facts}, holds...)...)
	body := []m.Node{
		m.Text(heading, m.NewStyle().Bold().FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord)),
		kit.FactsWide(facts, width),
	}
	for n, hold := range p.Listed.GetHolds() {
		provider := hold.GetProvider()
		body = append(body, kit.Part(th, w.T("Delay on %s", provider), kit.FactsWide(holds[n], width),
			kit.Buttons("cron-lift-"+provider, kit.Action{Title: w.T("lift the delay"), Main: true, Run: func() { lift(provider) }}),
		))
	}
	var issues []m.Node
	for n, issue := range doctor.Value.GetIssues() {
		job, tone := issue.GetJob(), core.ToneWarn
		if issue.GetSevere() {
			tone = core.ToneError
		}
		issues = append(issues, m.Col(m.Props{Key: job + issue.GetProblem(), Style: m.NewStyle().WPct(100)},
			kit.Items(th, tone, w.T("%[1]s: %[2]s", cmp.Or(issue.GetJobName(), job), issue.GetProblem())),
			kit.Quiet(th, issue.GetFix()),
			kit.Buttons("cron-issue-"+strconv.Itoa(n), kit.Action{Title: w.T("show the job"), Run: func() { p.Show(cronTabJobs, job) },
				Off: off(cronFind(p.Listed.GetJobs(), job) == nil, w.T("The job was removed."))}),
		))
	}
	checked := doctor.Value.GetChecked()
	switch {
	case doctor.Problem != "":
		body = append(body, kit.Part(th, w.T("Job doctor"), m.Text(doctor.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))))
	case len(issues) == 0 && doctor.Ready:
		body = append(body, kit.Part(th, w.T("Job doctor"), kit.Quiet(th, w.N(checked, "Checked %d job and found nothing wrong.",
			"Checked %d jobs and found nothing wrong.", checked))))
	case len(issues) > 0:
		body = append(body, kit.Part(th, w.T("Job doctor"), append([]m.Node{kit.Quiet(th, w.N(checked, "Checked %d job.", "Checked %d jobs.", checked))},
			issues...)...))
	}
	return kit.Page(page, kit.Scroll("cron-health", m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, body...)))
})

// cronStoreFacts says how the job store is doing: whether it takes writes, since when it fails, what to do, and how much space is left.
func cronStoreFacts(w *lang.Language, store *cronv1.StoreHealth) []kit.Fact {
	if store == nil {
		return nil
	}
	state, tone := w.T("Takes writes"), core.ToneGood
	if !store.GetWritable() {
		state, tone = w.T("Refuses writes, so due runs wait"), core.ToneError
	}
	free := ""
	if store.GetFree() > 0 {
		free = w.Size(float64(store.GetFree()))
		if store.GetLow() {
			free = w.T("%s, running low", free)
		}
	}
	skipped := ""
	if n := store.GetSkipped(); n > 0 {
		skipped = w.N(n, "%d run held back", "%d runs held back", n)
	}
	since := ""
	if !store.GetWritable() {
		since = cronAt(w, store.GetSince())
	}
	return []kit.Fact{
		{Name: w.T("Job store"), Value: state, Tone: tone},
		{Name: w.T("Store error"), Value: store.GetError(), Tone: core.ToneError},
		{Name: w.T("Failing since"), Value: since},
		{Name: w.T("Runs held back"), Value: skipped, Tone: core.ToneWarn},
		{Name: w.T("Store fix"), Value: store.GetFix()},
		{Name: w.T("Free space"), Value: free, Tone: cronLowTone(store.GetLow())},
	}
}

// cronLowTone colors free space that runs low as a warning.
func cronLowTone(low bool) core.Tone {
	if low {
		return core.ToneWarn
	}
	return core.ToneInfo
}

// cronCount writes a count that matters only when it is above zero, and nothing for zero.
func cronCount(w *lang.Language, n int32) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}
