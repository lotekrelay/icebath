package runs

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	teamsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1/teamspipelinev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tab IDs in the meeting summaries view.
const (
	tabStatus        = "status"
	tabMeetings      = "meetings"
	tabSubscriptions = "subscriptions"
)

// meetingStates lists the possible meeting states in processing order.
var meetingStates = []string{"received", "resolving_meeting", "fetching_transcript", "downloading_recording", "transcribing_audio",
	"summarizing", "delivering", "completed", "failed", "retry_scheduled"}

// teamsPlace is a location in the meeting summaries view.
type teamsPlace struct {
	Tab     string
	States  string // Meeting states to show, separated by commas
	Meeting bool   // Shows a meeting's page
	ID      string // Meeting to show on that page. Empty means the latest meeting with a summary.
}

// parseTeams parses the /teams-pipeline argument.
func parseTeams(arg string) teamsPlace {
	verb, rest := cutWord(arg)
	first, _ := cutWord(rest)
	switch strings.ToLower(verb) {
	case "jobs", "list":
		return teamsPlace{Tab: tabMeetings, States: strings.Join(strings.Fields(strings.ToLower(rest)), ",")}
	case "job":
		return teamsPlace{Tab: tabMeetings, Meeting: true, ID: first}
	case "run", "replay":
		if first != "" && !strings.EqualFold(first, "force") {
			return teamsPlace{Tab: tabMeetings, Meeting: true, ID: first}
		}
		return teamsPlace{Tab: tabMeetings}
	case "ask", "fetch", "test":
		return teamsPlace{Tab: tabMeetings}
	case "subscriptions", "subs", "subscribe", "renew", "unsubscribe", "delete", "maintain", "upkeep":
		return teamsPlace{Tab: tabSubscriptions}
	}
	return teamsPlace{Tab: tabStatus}
}

// teamsClient returns a client for the server's meeting summaries.
func teamsClient(env *kit.Env) teamspipelinev1connect.TeamsPipelineServiceClient {
	return teamspipelinev1connect.NewTeamsPipelineServiceClient(env.Conn())
}

// useTeams follows the pipeline and its meetings in the given states, which are separated by commas. Empty means all states.
func useTeams(c *state.Ctx, states string) kit.Query[*teamsv1.WatchResponse] {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*teamsv1.WatchResponse)) *icebath.Follower {
		return env.Client.FollowTeamsPipeline(ctx, &teamsv1.JobsRequest{Statuses: splitStates(states)}, each, icebath.FollowOptions{}).Follower
	}, states)
}

// splitStates splits a comma-separated list of states.
func splitStates(states string) []string {
	return strings.FieldsFunc(states, func(r rune) bool { return r == ',' })
}

// teams is the meeting summaries view.
var teams = component.New(func(c *state.Ctx, arg string) element.Node {
	at, goTo := state.UseState(c, parseTeams(arg))
	states, setStates := state.UseState(c, at.States)
	followed := useTeams(c, states)
	if at.Meeting {
		back := kit.Action{Label: kit.T("All meetings"), Key: "b", Do: func() { goTo(teamsPlace{Tab: tabMeetings}) }}
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, meetingPage(at.ID))
	}
	s := followed.Value.GetStanding()
	meetings := 0
	for _, n := range s.GetJobs() {
		meetings += int(n)
	}
	return kit.Body(kit.BodyProps{}, tabs(at.Tab,
		kit.Tab{ID: tabStatus, Label: kit.T("Status"), Content: teamsStatus(followed)},
		kit.Tab{ID: tabMeetings, Label: kit.T("Meetings"), Badge: count(meetings),
			Content: meetingsTab(meetingsProps{followed: followed, states: states, setStates: setStates})},
		kit.Tab{ID: tabSubscriptions, Label: kit.T("Subscriptions"), Badge: count(len(s.GetSubscriptions())), Content: subscriptionsTab(followed)},
	))
})

// teamsCommand runs a /teams-pipeline command in the background and shows its output. The server offers direct requests to Microsoft only
// through this command.
func teamsCommand(env *kit.Env, title, line string) {
	env.Go(title, func(ctx context.Context) error {
		answer, err := agentv1connect.NewAgentServiceClient(env.Conn()).Command(ctx, &agentv1.CommandRequest{
			SessionId: env.Session().ID, Line: "/teams-pipeline " + line, Surface: kit.Surface, Folder: env.Folder, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		if answer.GetOutcome() != "ran" {
			env.Notify(style.Danger, title, answer.GetOutput())
			return nil
		}
		env.Show(title, component.Selectable(component.SelectableProps{}, component.Text(answer.GetOutput())))
		return nil
	})
}

// teamsStatus shows whether the summaries work and which settings are missing.
var teamsStatus = component.New(func(c *state.Ctx, followed kit.Query[*teamsv1.WatchResponse]) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("When a Teams meeting ends, Microsoft notifies icebath. The transcript or the recording is then summarized, and the summary is delivered."),
		Actions: []kit.Action{
			{Label: kit.T("Settings"), Key: "e", Primary: !followed.Value.GetStanding().GetEnabled(), Do: func() { env.Open("settings", "teams_pipeline") }},
			{Label: kit.T("Check the app sign-in"), Key: "k", Do: func() { teamsCommand(env, kit.T("App sign-in"), "token") }},
			{Label: kit.T("Sign the app in again"), Key: "s", Do: func() { teamsCommand(env, kit.T("App sign-in"), "token refresh") }},
			{Label: kit.T("Show the status as text"), Key: "v", Run: func(ctx context.Context) error {
				answer, err := teamsClient(env).Status(ctx, &teamsv1.ProfileRequest{})
				if err == nil {
					env.Show(kit.T("Teams meeting summaries"), component.Selectable(component.SelectableProps{}, component.Text(answer.GetSaid())))
				}
				return err
			}},
		},
	},
		kit.Load(followed, func(r *teamsv1.WatchResponse) element.Node {
			s := r.GetStanding()
			on := said{kit.T("Off. Turn them on in the settings."), style.Warning}
			if s.GetEnabled() {
				on = said{kit.T("On"), style.Success}
			}
			service := said{kit.T("Not running"), style.Neutral}
			if s.GetRunning() {
				service = said{kit.T("Running"), style.Success}
			}
			secret := kit.T("Not saved yet")
			if s.GetSecret() {
				secret = kit.T("Saved for the subscriptions")
			}
			notes := make([]element.Node, 0, len(s.GetProblems())+len(s.GetWarnings()))
			for _, p := range s.GetProblems() {
				notes = append(notes, kit.Banner(style.Danger, p))
			}
			for _, w := range s.GetWarnings() {
				notes = append(notes, kit.Banner(style.Warning, w))
			}
			var tally []string
			for _, name := range meetingStates {
				if n := s.GetJobs()[name]; n > 0 {
					tally = append(tally, fmt.Sprintf("%s: %s", meetingState(name).word, kit.Number(n)))
				}
			}
			newest := ""
			if j := s.GetNewest(); j != nil {
				newest = kit.T("%s, %s", meetingTitle(j), meetingState(j.GetStatus()).word)
			}
			return scroll(component.Col(component.Props{}, notes...),
				component.Selectable(component.SelectableProps{}, kit.Facts(
					kit.Fact{Label: kit.T("Summaries"), Value: on.word, Tone: on.tone},
					kit.Fact{Label: kit.T("Service"), Value: service.word, Tone: service.tone},
					kit.Fact{Label: kit.T("Missing"), Value: s.GetMissing(), Tone: style.Warning},
					kit.Fact{Label: kit.T("App registration"), Value: s.GetFrom()},
					kit.Fact{Label: kit.T("Tenant"), Value: s.GetTenant()},
					kit.Fact{Label: kit.T("App"), Value: s.GetClient()},
					kit.Fact{Label: kit.T("Webhook address"), Value: kit.Or(s.GetNotify(), kit.T("Not set yet"))},
					kit.Fact{Label: kit.T("Webhook secret"), Value: secret},
					kit.Fact{Label: kit.T("Listens for"), Value: strings.Join(s.GetResources(), "\n")},
					kit.Fact{Label: kit.T("Summaries go to"), Value: kit.Or(s.GetDeliver(), kit.T("A notice"))},
					kit.Fact{Label: kit.T("Meetings"), Value: kit.Or(strings.Join(tally, "\n"), kit.T("None yet"))},
					kit.Fact{Label: kit.T("Latest"), Value: newest},
				)))
		}))
})

// subscriptionsTab lists the subscriptions Microsoft uses to report meetings.
var subscriptionsTab = component.New(func(c *state.Ctx, followed kit.Query[*teamsv1.WatchResponse]) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("Microsoft reports meetings through these subscriptions. They expire after a few days, and icebath renews them in time."),
		Actions: []kit.Action{
			{Label: kit.T("Renew in webhooks"), Key: "w", Do: func() { env.Open("webhooks", "") }},
			{Label: kit.T("Subscribe"), Key: "a", Do: func() {
				env.Prompt(kit.Prompt{
					Title: kit.T("Subscribe"), Label: kit.T("Resource"), Optional: true, Yes: kit.T("Subscribe"),
					Hint: kit.T("The Microsoft Graph resource to report. Leave it empty for all meeting transcripts. Your choice is saved in the settings."),
					Submit: func(_ context.Context, resource string) error {
						teamsCommand(env, kit.T("Subscribe"), "subscribe "+strings.TrimSpace(resource))
						return nil
					},
				})
			}},
			{Label: kit.T("Check with Microsoft"), Key: "k", Do: func() { teamsCommand(env, kit.T("Subscriptions at Microsoft"), "subscriptions") }},
			{Label: kit.T("Preview the renewal"), Key: "v", Do: func() { teamsCommand(env, kit.T("Renewal preview"), "maintain dry") }},
		},
	},
		kit.Load(followed, func(r *teamsv1.WatchResponse) element.Node {
			all := r.GetStanding().GetSubscriptions()
			return fit(func(roomy bool) element.Node {
				columns := []kit.Column[*teamsv1.Subscription]{
					{Title: kit.T("State"), Width: 12, Text: func(s *teamsv1.Subscription) string { return subscriptionState(s.GetStatus()).word },
						Tone: func(s *teamsv1.Subscription) style.Tone { return subscriptionState(s.GetStatus()).tone }},
					{Title: kit.T("Resource"), Width: style.Fr(3), Text: (*teamsv1.Subscription).GetResource},
					{Title: kit.T("Reports"), Width: style.Fr(1), Text: (*teamsv1.Subscription).GetChange},
					{Title: kit.T("Ends"), Width: 17, Text: func(s *teamsv1.Subscription) string { return short(s.GetExpires()) }},
					{Title: kit.T("Last report"), Width: 17, Text: func(s *teamsv1.Subscription) string { return kit.Or(short(s.GetLastNotice()), "-") }},
				}
				if !roomy {
					columns = without(columns, kit.T("Last report"))
				}
				return lead(len(all), kit.Table(kit.TableProps[*teamsv1.Subscription]{
					Label: kit.T("Subscriptions"), Items: all, Key: (*teamsv1.Subscription).GetId, Selected: firstRow(all, (*teamsv1.Subscription).GetId),
					Empty:   kit.T("There are no subscriptions. icebath creates them once summaries are on and the app is set up."),
					Columns: columns,
					OnOpen: func(s *teamsv1.Subscription) {
						state := subscriptionState(s.GetStatus())
						env.Show(s.GetResource(), kit.Facts(
							kit.Fact{Label: kit.T("State"), Value: state.word, Tone: state.tone},
							kit.Fact{Label: kit.T("Reports"), Value: s.GetChange()},
							kit.Fact{Label: kit.T("Ends"), Value: when(s.GetExpires())},
							kit.Fact{Label: kit.T("Renewed"), Value: when(s.GetRenewed())},
							kit.Fact{Label: kit.T("Last report"), Value: when(s.GetLastNotice())},
							kit.Fact{Label: kit.T("ID"), Value: s.GetId()},
						))
					},
					Actions: func(s *teamsv1.Subscription) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Renew this subscription"), Key: "n", Do: func() {
								env.Prompt(kit.Prompt{
									Title: kit.T("Renew this subscription"), Label: kit.T("Hours"), Optional: true, Yes: kit.T("Renew"), Placeholder: "48",
									Hint: kit.T("How many hours to keep it from now. Leave it empty for the usual duration."),
									Submit: func(_ context.Context, hours string) error {
										hours = strings.TrimSpace(hours)
										if n, err := strconv.Atoi(hours); hours != "" && (err != nil || n < 1) {
											return fmt.Errorf("%s", kit.T("Enter a whole number of hours, such as 48."))
										}
										teamsCommand(env, kit.T("Renew this subscription"), "renew "+s.GetId()+" "+hours)
										return nil
									},
								})
							}},
							{Label: kit.T("End"), Key: "d", Tone: style.Danger,
								Confirm: kit.T("End the subscription to %s? Microsoft will no longer report these meetings.", s.GetResource()),
								Run: func(context.Context) error {
									teamsCommand(env, kit.T("End the subscription"), "unsubscribe "+s.GetId())
									return nil
								}},
						}
					},
				}))
			})
		}))
})

// subscriptionState describes a subscription's status.
func subscriptionState(status string) said {
	switch status {
	case "active":
		return said{kit.T("Active"), style.Success}
	case "expired":
		return said{kit.T("Ended"), style.Warning}
	case "missing":
		return said{kit.T("Missing"), style.Danger}
	case "removed":
		return said{kit.T("Removed"), style.Danger}
	}
	return said{kit.Humanize(status), style.Neutral}
}
