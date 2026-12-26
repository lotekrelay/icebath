package views

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	teamspipelinev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/teamspipeline/v1/teamspipelinev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// teamsView shows the Microsoft Teams meetings the pipeline summarizes, its Microsoft Graph subscriptions and its setup.
func teamsView() View {
	return View{
		Target: "teams-pipeline", Title: "Teams meetings", About: "Summaries of Microsoft Teams meetings, written and delivered for you",
		Group: GroupChannels, Words: "microsoft teams meeting summary transcript graph subscription pipeline",
		Render: func(open Open) m.Node { return teamsPage(open) },
	}
}

// teamsStatus says how far a meeting job got, in the window's language.
func teamsStatus(w *lang.Language, status string) string {
	switch status {
	case "received":
		return w.T("Received")
	case "resolving_meeting":
		return w.T("Finding the meeting")
	case "fetching_transcript":
		return w.T("Fetching the transcript")
	case "downloading_recording":
		return w.T("Downloading the recording")
	case "transcribing_audio":
		return w.T("Transcribing the audio")
	case "summarizing":
		return w.T("Writing the summary")
	case "delivering":
		return w.T("Delivering the summary")
	case "completed":
		return w.As("state", "Done")
	case "failed":
		return w.T("Failed")
	case "retry_scheduled":
		return w.T("Retry planned")
	}
	return strings.ReplaceAll(status, "_", " ")
}

// teamsTone returns the tone for a job's mark, and whether the pipeline works on the job right now.
func teamsTone(status string) (core.Tone, bool) {
	switch status {
	case "completed":
		return core.ToneGood, false
	case "failed":
		return core.ToneError, false
	case "retry_scheduled":
		return core.ToneWarn, false
	}
	return core.ToneInfo, true
}

// teamsSubscriptionTone returns the tone for a Microsoft Graph subscription's mark.
func teamsSubscriptionTone(status string) core.Tone {
	switch status {
	case "active":
		return core.ToneGood
	case "expired":
		return core.ToneError
	}
	return core.ToneWarn
}

// teamsSubscriptionStatus says how a Microsoft Graph subscription is doing in the window's language.
func teamsSubscriptionStatus(w *lang.Language, status string) string {
	switch status {
	case "active":
		return w.T("Active")
	case "expired":
		return w.T("Expired")
	case "missing_remote":
		return w.T("Gone at Microsoft")
	}
	return strings.ReplaceAll(status, "_", " ")
}

// teamsPage draws the meetings the pipeline summarizes with their summaries and deliveries, its Microsoft Graph subscriptions and
// its setup, and runs meetings again, summarizes new ones, renews subscriptions and turns the pipeline on and off.
var teamsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	words := strings.Fields(open.Argument)
	verb := "status"
	if len(words) > 0 {
		verb, words = strings.ToLower(words[0]), words[1:]
	}
	first, filter := "status", []string(nil)
	switch verb {
	case "jobs", "list":
		first = "meetings"
		for _, word := range words {
			filter = append(filter, strings.ToLower(word))
		}
	case "job", "run", "replay", "ask", "fetch", "test":
		first = "meetings"
	case "subscriptions", "subs", "subscribe", "renew", "unsubscribe", "delete", "maintain", "upkeep":
		first = "subscriptions"
	}
	tab, setTab := m.UseState(c, first)
	statuses, setStatuses := m.UseState(c, filter)
	chosen, setChosen := m.UseState(c, "")
	acted := m.UseRef(c, false)
	held, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(chatappsHeld[teamspipelinev1.WatchResponse])) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return chatappsFollow(ctx, each, func(got func(*teamspipelinev1.WatchResponse), opts icebath.FollowOptions) func() {
			return client.FollowTeamsPipeline(ctx, &teamspipelinev1.JobsRequest{Statuses: statuses}, got, opts).Stop
		})
	}, strings.Join(statuses, " "))

	standing := held.value.GetStanding()
	jobs := held.value.GetJobs()
	loading := held.value == nil && held.problem == ""
	tell := func(text string) {
		if text != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Teams meetings"), Text: text, Key: "teams"})
		}
	}
	// command runs /teams-pipeline with the words in line on the server and shows the answer, in a dialog when show is set.
	command := func(title, line string, show bool) {
		run.Do(w.T("Teams meetings"), func(ctx context.Context, conn core.Conn) error {
			answer, err := teamspipelinev1connect.NewTeamsPipelineServiceClient(conn).Command(ctx, &teamspipelinev1.CommandRequest{Line: line,
				RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if !show {
				tell(answer.GetSaid())
				return nil
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: title, Text: answer.GetSaid(), Close: close})
			})
			return nil
		})
	}
	// ask asks for a meeting by its ID or join link and runs verb on it with /teams-pipeline.
	ask := func(heading, about, action, verb, value string, show bool) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: heading, About: about, Value: value, Hint: w.T("Meeting ID or join link"), Action: action,
				Close: close, Submit: func(_ context.Context, typed string) error {
					typed = strings.TrimSpace(typed)
					if typed == "" {
						return nil
					}
					command(heading, verb+" "+typed, show)
					return nil
				}})
		})
	}
	summarize := func(value string) {
		ask(w.T("Summarize a meeting"), w.T("The pipeline fetches the meeting's transcript or recording, writes a summary and delivers it."),
			w.T("Summarize"), "ask", value, false)
	}
	lookUp := func(value string) {
		ask(w.T("Look up a meeting"), w.T("Shows what Microsoft has for the meeting, without saving anything."), w.T("Look up"), "fetch", value, true)
	}
	switchOn := func(on bool) {
		heading, action, about := w.T("Turn meeting summaries on?"), w.T("Turn on"),
			w.T("Every Teams meeting transcript goes to the summary model, and the summaries go where the settings say.")
		if !on {
			heading, action, about = w.T("Turn meeting summaries off?"), w.T("Turn off"),
				w.T("No new meeting is summarized. Subscriptions expire automatically within three days.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: heading, Action: action, About: about, Close: close,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*teamspipelinev1.StatusResponse, error) {
						return teamspipelinev1connect.NewTeamsPipelineServiceClient(conn).Switch(ctx, &teamspipelinev1.SwitchRequest{On: on})
					})
					if err == nil {
						tell(answer.GetSaid())
					}
					return err
				}})
		})
	}
	rerun := func(id string, force bool) {
		heading, about, action := w.T("Run this meeting again?"), w.T("The pipeline fetches, summarizes and delivers the meeting again."), w.T("Run again")
		if force {
			heading, about, action = w.T("Send the summary again?"),
				w.T("The pipeline runs the meeting again and sends the summary to every destination, even where it was sent before."), w.T("Send again")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: heading, About: about, Action: action, Close: close,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*teamspipelinev1.JobResponse, error) {
						return teamspipelinev1connect.NewTeamsPipelineServiceClient(conn).Run(ctx, &teamspipelinev1.RunRequest{Id: id, Force: force,
							RequestId: uuid.NewString()})
					})
					if err == nil {
						tell(answer.GetSaid())
						if found := answer.GetJob().GetId(); found != "" {
							setChosen(found)
						}
					}
					return err
				}})
		})
	}
	// summary reads a meeting job with its summary and deliveries, the latest summarized meeting when id is empty, and shows it.
	summary := func(id string) {
		run.Do(w.T("Teams meetings"), func(ctx context.Context, conn core.Conn) error {
			answer, err := teamspipelinev1connect.NewTeamsPipelineServiceClient(conn).Job(ctx, &teamspipelinev1.JobRequest{Id: id})
			if err != nil {
				return err
			}
			job := answer.GetJob()
			text := job.GetSummary()
			if places := job.GetDelivered(); len(places) > 0 {
				text = strings.TrimSpace(text + "\n\n**" + w.T("Delivered") + "**\n\n- " + strings.Join(places, "\n- "))
			}
			if text == "" {
				text = w.T("This meeting has no summary yet.")
			}
			setChosen(job.GetId())
			nav.Ask(func(close func()) m.Node {
				return kit.Show(kit.ShowProps{Title: cmp.Or(job.GetTitle(), job.GetMeetingId(), w.T("Meeting summary")), Prose: text, Close: close})
			})
			return nil
		})
	}
	maintain := func() {
		run.Do(w.T("Teams meetings"), func(ctx context.Context, conn core.Conn) error {
			answer, err := teamspipelinev1connect.NewTeamsPipelineServiceClient(conn).Maintain(ctx, &teamspipelinev1.MaintainRequest{
				RequestId: uuid.NewString()})
			if err == nil {
				tell(answer.GetSaid())
			}
			return err
		})
	}
	subscribe := func(resource string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Subscribe to meetings"), Value: resource, Hint: w.T("The resources in the settings"),
				About:  w.T("Microsoft tells the pipeline about new meetings on the resource you name. Leave it out for the resources in the settings."),
				Action: w.T("Subscribe"), Close: close,
				Submit: func(_ context.Context, typed string) error {
					command("", strings.TrimSpace("subscribe "+strings.TrimSpace(typed)), false)
					return nil
				}})
		})
	}
	renew := func(id, hours string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Renew the subscription"), Value: hours, Hint: w.T("As long as Microsoft allows"),
				About:  w.T("How many hours from now the subscription lasts. Leave it out to renew it for as long as Microsoft allows."),
				Action: w.T("Renew"), Close: close,
				Submit: func(_ context.Context, typed string) error {
					command("", strings.TrimSpace("renew "+id+" "+strings.TrimSpace(typed)), false)
					return nil
				}})
		})
	}
	unsubscribe := func(id string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the subscription?"), Detail: id, Danger: true, Action: w.T("Remove"), Close: close,
				About: w.T("Microsoft stops telling the pipeline about the meetings it covered."),
				Run: func(context.Context) error {
					command("", "unsubscribe "+id, false)
					return nil
				}})
		})
	}

	// Once the pipeline was read, a /teams-pipeline verb that does something runs, or asks for what it needs.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || held.value == nil {
			return nil
		}
		acted.Current = true
		word := func(n int) string {
			if n < len(words) {
				return words[n]
			}
			return ""
		}
		switch verb {
		case "token":
			if strings.EqualFold(word(0), "refresh") {
				command("", "token refresh", false)
			} else {
				command("", "token", false)
			}
		case "on":
			switchOn(true)
		case "off":
			switchOn(false)
		case "job":
			summary(word(0))
		case "run", "replay":
			force := len(words) > 0 && strings.EqualFold(words[len(words)-1], "force")
			id := word(0)
			if strings.EqualFold(id, "force") {
				id = ""
			}
			rerun(id, force)
		case "ask":
			summarize(word(0))
		case "fetch", "test":
			if len(words) > 0 {
				command(w.T("Meeting %s", word(0)), "fetch "+strings.Join(words, " "), true)
			} else {
				lookUp("")
			}
		case "subscriptions", "subs":
			command(w.T("Subscriptions at Microsoft"), "subscriptions", true)
		case "subscribe":
			subscribe(word(0))
		case "renew":
			if id := word(0); id != "" {
				renew(id, word(1))
			}
		case "unsubscribe", "delete":
			if id := word(0); id != "" {
				unsubscribe(id)
			}
		case "maintain", "upkeep":
			if strings.EqualFold(word(0), "dry") {
				command(w.T("Renewals due"), "maintain dry", true)
			} else {
				maintain()
			}
		}
		return nil
	}, held.value != nil)

	note := w.T("Off")
	switch {
	case standing.GetEnabled() && standing.GetRunning():
		note = w.T("On")
	case standing.GetEnabled():
		note = w.T("On, but the meetings service is stopped")
	}
	if held.value == nil {
		note = ""
	}
	page := kit.PageProps{Title: w.T("Teams meetings"), Note: note, Tab: tab, OnTab: setTab, Close: open.Close, Busy: run.Busy,
		Tabs: []kit.Tab{
			{ID: "status", Title: w.T("Status")},
			{ID: "meetings", Title: w.T("Meetings"), Count: len(jobs)},
			{ID: "subscriptions", Title: w.T("Subscriptions"), Count: len(standing.GetSubscriptions())},
		}}
	power := kit.Action{Key: "space", Title: w.T("turn on"), Main: true, Run: func() { switchOn(true) }}
	if standing.GetEnabled() {
		power = kit.Action{Key: "space", Title: w.T("turn off"), Run: func() { switchOn(false) }}
	}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("teams_pipeline") }}
	// Actions that reach Microsoft wait until the app registration is set up, and the settings lead there.
	graph := off(standing.GetMissing() != "", w.T("Set up Microsoft Graph first. The settings say what is missing."))
	if graph != "" {
		power.Main, settings.Main = false, true
	}
	// starter is what an empty list offers: its own first step, or the settings while Microsoft Graph is not set up.
	starter := func(step *kit.Action) *kit.Action {
		if graph != "" {
			return &kit.Action{Title: w.T("Open the settings"), Run: settings.Run}
		}
		return step
	}
	summarizeAct := kit.Action{Key: "n", Title: w.T("summarize meeting"), Off: graph, Run: func() { summarize("") }}
	lookUpAct := kit.Action{Key: "l", Title: w.T("look up meeting"), Off: graph, Run: func() { lookUp("") }}
	maintainAct := kit.Action{Key: "m", Title: w.T("renew subscriptions"), Off: graph, Run: maintain}

	switch tab {
	case "meetings":
		page.Actions = []kit.Action{summarizeAct, lookUpAct, {Key: "L", Title: w.T("latest summary"), Off: off(len(jobs) == 0, w.T("No meeting has a summary yet.")),
			Run: func() { summary("") }}, power, settings}
		if len(statuses) > 0 {
			shown := make([]string, 0, len(statuses))
			for _, status := range statuses {
				shown = append(shown, teamsStatus(w, status))
			}
			page.Note = w.T("%[1]s, showing %[2]s", note, w.List(shown...))
			page.Actions = append(page.Actions, kit.Action{Key: "a", Title: w.T("every meeting"), Run: func() { setStatuses(nil) }})
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*teamspipelinev1.Job]{
			Page: page, ID: "teams-meetings", Items: jobs, Choose: chosen,
			Chosen: func(job *teamspipelinev1.Job) { setChosen(job.GetId()) },
			Empty: kit.EmptyProps{Loading: loading, Problem: held.problem, Title: w.T("No meetings yet"),
				About:  w.T("Once the pipeline is on, each Teams meeting with a transcript or a recording shows up here with its summary."),
				Action: starter(&kit.Action{Title: w.T("Summarize a meeting"), Run: summarizeAct.Run})},
			Row: func(job *teamspipelinev1.Job) kit.Row {
				tone, busy := teamsTone(job.GetStatus())
				row := kit.Row{Key: job.GetId(), Title: kit.OneLine(cmp.Or(job.GetTitle(), job.GetMeetingId(), job.GetId())), Tone: tone, Busy: busy,
					Note: teamsStatus(w, job.GetStatus()), Find: job.GetMeetingId() + " " + job.GetId() + " " + job.GetStatus()}
				if updated := chatappsTime(job.GetUpdated()); !updated.IsZero() {
					row.Group = kit.Day(w, updated)
					row.Note = w.T("%[1]s, %[2]s", row.Note, kit.Since(w, updated))
				}
				return row
			},
			Detail: func(job *teamspipelinev1.Job) m.Node {
				tone, _ := teamsTone(job.GetStatus())
				source := ""
				switch job.GetStrategy() {
				case "transcript_first":
					source = w.T("The meeting transcript")
				case "recording_stt_fallback":
					source = w.T("Transcribed recording")
				}
				when := ""
				if start := chatappsTime(job.GetStart()); !start.IsZero() {
					when = roomsClock(w, start)
					if end := chatappsTime(job.GetEnd()); !end.IsZero() {
						when = w.T("%[1]s to %[2]s", when, w.Clock(end))
					}
				}
				next := ""
				if job.GetStatus() == "retry_scheduled" {
					next = chatappsIn(w, chatappsTime(job.GetNext()))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(cmp.Or(job.GetTitle(), job.GetMeetingId(), job.GetId())), ""),
					kit.Facts([]kit.Fact{
						{Name: w.T("State"), Value: teamsStatus(w, job.GetStatus()), Tone: tone},
						{Name: w.T("Problem"), Value: job.GetError(), Tone: core.ToneError},
						{Name: w.T("Meeting"), Value: when},
						{Name: w.T("Participants"), Value: w.List(job.GetParticipants()...)},
						{Name: w.T("Summary from"), Value: source},
						{Name: w.T("Tries"), Value: w.Number(job.GetTries())},
						{Name: w.T("Next try"), Value: next},
						{Name: w.T("Received"), Value: kit.Since(w, chatappsTime(job.GetCreated()))},
						{Name: w.T("Changed"), Value: kit.Since(w, chatappsTime(job.GetUpdated()))},
						{Name: w.T("Meeting ID"), Value: job.GetMeetingId(), Code: true},
						{Name: w.T("Join link"), Value: job.GetJoinUrl(), Code: true},
						{Name: w.T("Job"), Value: job.GetId(), Code: true},
					}),
					kit.Part(th, w.T("Delivered"), kit.Items(th, core.ToneGood, job.GetDelivered()...)),
					kit.Part(th, w.T("Summary"), kit.Prose(job.GetSummary())),
				)
			},
			Actions: func(job *teamspipelinev1.Job) []kit.Action {
				id, meeting, link := job.GetId(), job.GetMeetingId(), job.GetJoinUrl()
				done := job.GetStatus() == "completed"
				return []kit.Action{
					{Key: "enter", Title: w.T("read summary"), Main: true, Run: func() { summary(id) }},
					{Key: "t", Title: w.T("run again"), Run: func() { rerun(id, false) }},
					{Key: "f", Title: w.T("send again"), Off: off(!done, w.T("The meeting has no summary to send yet.")), Run: func() { rerun(id, true) }},
					{Key: "o", Title: w.T("open meeting"), Off: off(link == "", w.T("The meeting has no join link.")), Run: func() { nav.Link(link) }},
					{Key: "c", Title: w.T("copy meeting ID"), Off: off(meeting == "", w.T("The meeting has no ID yet.")), Run: func() {
						clip.Copy(meeting)
						tell(w.T("Copied %s.", meeting))
					}},
				}
			},
		})).Key("meetings")
	case "subscriptions":
		page.Actions = []kit.Action{
			{Key: "n", Title: w.T("subscribe"), Off: graph, Run: func() { subscribe("") }},
			maintainAct,
			{Key: "M", Title: w.T("renewals due"), Off: graph, Run: func() { command(w.T("Renewals due"), "maintain dry", true) }},
			{Key: "o", Title: w.T("list at Microsoft"), Off: graph, Run: func() { command(w.T("Subscriptions at Microsoft"), "subscriptions", true) }},
			settings,
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*teamspipelinev1.Subscription]{
			Page: page, ID: "teams-subscriptions", Items: standing.GetSubscriptions(),
			Empty: kit.EmptyProps{Loading: loading, Problem: held.problem, Title: w.T("No subscriptions yet"),
				About:  w.T("Microsoft Graph subscriptions tell the pipeline about new meetings. Turning the pipeline on makes them."),
				Action: starter(&kit.Action{Title: w.T("Subscribe now"), Run: func() { subscribe("") }})},
			Row: func(sub *teamspipelinev1.Subscription) kit.Row {
				return kit.Row{Key: sub.GetId(), Title: kit.OneLine(cmp.Or(sub.GetResource(), sub.GetId())), Tone: teamsSubscriptionTone(sub.GetStatus()),
					Note: w.T("%[1]s, expires %[2]s", teamsSubscriptionStatus(w, sub.GetStatus()), chatappsIn(w, chatappsTime(sub.GetExpires()))),
					Find: sub.GetId()}
			},
			Detail: func(sub *teamspipelinev1.Subscription) m.Node {
				expires := ""
				if at := chatappsTime(sub.GetExpires()); !at.IsZero() {
					expires = w.T("%[1]s, %[2]s", roomsClock(w, at), chatappsIn(w, at))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(cmp.Or(sub.GetResource(), sub.GetId())), ""),
					kit.Facts([]kit.Fact{
						{Name: w.T("State"), Value: teamsSubscriptionStatus(w, sub.GetStatus()), Tone: teamsSubscriptionTone(sub.GetStatus())},
						{Name: w.T("Changes"), Value: sub.GetChange()},
						{Name: w.T("Expires"), Value: expires},
						{Name: w.T("Renewed"), Value: kit.Since(w, chatappsTime(sub.GetRenewed()))},
						{Name: w.T("Last notice"), Value: kit.Since(w, chatappsTime(sub.GetLastNotice()))},
						{Name: w.T("Resource"), Value: sub.GetResource(), Code: true},
						{Name: w.T("Subscription"), Value: sub.GetId(), Code: true},
					}))
			},
			Actions: func(sub *teamspipelinev1.Subscription) []kit.Action {
				id := sub.GetId()
				return []kit.Action{
					{Key: "u", Title: w.T("renew"), Run: func() { renew(id, "") }},
					{Key: "d", Title: w.T("remove"), Danger: true, Run: func() { unsubscribe(id) }},
				}
			},
		})).Key("subscriptions")
	}

	page.Actions = []kit.Action{power,
		{Key: "t", Title: w.T("check sign-in"), Off: graph, Run: func() { command("", "token", false) }},
		{Key: "T", Title: w.T("new token"), Off: graph, Run: func() { command("", "token refresh", false) }},
		maintainAct, summarizeAct, settings}
	if held.value == nil {
		return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Loading: loading, Problem: held.problem,
			Action: &kit.Action{Title: w.T("Open the settings"), Run: settings.Run}}))).Key("status")
	}
	heading, about := w.T("Meeting summaries are off"), w.T("Turn them on to summarize Teams meetings and deliver the summaries.")
	if standing.GetEnabled() {
		heading, about = w.T("Meeting summaries are on"), w.T("Each Teams meeting is summarized and delivered once its transcript or recording is ready.")
	}
	secret := w.T("Missing")
	if standing.GetSecret() {
		secret = w.As("state", "Set")
	}
	running := w.T("Stopped")
	if standing.GetRunning() {
		running = w.T("Running")
	}
	counts := make([]string, 0, len(standing.GetJobs()))
	for _, status := range slices.Sorted(maps.Keys(standing.GetJobs())) {
		counts = append(counts, w.T("%[1]s: %[2]d", teamsStatus(w, status), standing.GetJobs()[status]))
	}
	return m.Fragment(kit.Page(page, kit.Scroll("teams-status",
		kit.Heading(th, heading, about),
		kit.Facts([]kit.Fact{
			{Name: w.T("Meetings service"), Value: running},
			{Name: w.T("Meetings"), Value: strings.Join(counts, ", ")},
			{Name: w.T("Missing setup"), Value: standing.GetMissing(), Tone: core.ToneWarn},
			{Name: w.T("App registration"), Value: standing.GetFrom()},
			{Name: w.T("Tenant"), Value: standing.GetTenant(), Code: true},
			{Name: w.T("Client ID"), Value: standing.GetClient(), Code: true},
			{Name: w.T("Client secret"), Value: secret},
			{Name: w.T("Webhook address"), Value: standing.GetNotify(), Code: true},
			{Name: w.T("Watches"), Value: strings.Join(standing.GetResources(), ", "), Code: true},
			{Name: w.T("Summaries go to"), Value: standing.GetDeliver()},
		}),
		kit.Part(th, w.T("Problems"), kit.Items(th, core.ToneError, standing.GetProblems()...)),
		kit.Part(th, w.T("Warnings"), kit.Items(th, core.ToneWarn, standing.GetWarnings()...)),
		kit.Buttons("teams-act", page.Actions...),
	))).Key("status")
})
