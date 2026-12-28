package runs

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	teamsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// meetingState describes a meeting summary's progress.
func meetingState(status string) said {
	switch status {
	case "received":
		return said{kit.T("Received"), style.Secondary}
	case "resolving_meeting":
		return said{kit.T("Looking it up"), style.Primary}
	case "fetching_transcript":
		return said{kit.T("Getting the transcript"), style.Primary}
	case "downloading_recording":
		return said{kit.T("Getting the recording"), style.Primary}
	case "transcribing_audio":
		return said{kit.T("Transcribing"), style.Primary}
	case "summarizing":
		return said{kit.T("Summarizing"), style.Primary}
	case "delivering":
		return said{kit.T("Delivering"), style.Primary}
	case "completed":
		return said{kit.T("Summarized"), style.Success}
	case "failed":
		return said{kit.T("Failed"), style.Danger}
	case "retry_scheduled":
		return said{kit.T("Retry scheduled"), style.Warning}
	}
	return said{kit.Humanize(status), style.Neutral}
}

// meetingTitle returns a meeting's title, or its ID or link when the title is empty.
func meetingTitle(j *teamsv1.Job) string {
	return kit.Or(j.GetTitle(), j.GetMeetingId(), j.GetJoinUrl(), j.GetId())
}

// meetingsProps are the props of meetingsTab.
type meetingsProps struct {
	followed  kit.Query[*teamsv1.WatchResponse]
	states    string // States to show, separated by commas. Empty means all states.
	setStates func(string)
}

// meetingsTab lists the meetings reported by Microsoft or requested by the user.
var meetingsTab = component.New(func(c *state.Ctx, props meetingsProps) element.Node {
	env := kit.Use(c)
	shows := kit.T("All states")
	if props.states != "" {
		var all []string
		for _, s := range splitStates(props.states) {
			all = append(all, meetingState(s).word)
		}
		shows = strings.Join(all, ", ")
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Summarize a meeting"), Key: "a", Primary: true, Do: func() {
			askMeeting(env, kit.T("Summarize a meeting"), kit.T("Summarize"), "ask ")
		}},
		{Label: kit.T("Look up a meeting"), Key: "l", Do: func() { askMeeting(env, kit.T("Look up a meeting"), kit.T("Look up"), "fetch ") }},
		{Label: kit.T("Retry a failed meeting"), Key: "t", Run: func(ctx context.Context) error { return retryMeeting(ctx, env) }},
		{Label: kit.T("Latest summary"), Key: "v", Do: func() { env.Push(kit.T("Latest summary"), meetingPage("")) }},
		{Label: kit.T("Filter"), Key: "f", Do: func() { filterMeetings(env, props) }},
		{Label: kit.T("All states"), Key: "c", Hidden: props.states == "", Do: func() { props.setStates("") }},
	}},
		kit.Quiet(kit.T("Shown: %s", shows)),
		kit.Load(props.followed, func(r *teamsv1.WatchResponse) element.Node {
			all := r.GetJobs()
			return fit(func(roomy bool) element.Node {
				columns := []kit.Column[*teamsv1.Job]{
					{Title: kit.T("State"), Width: 23, Text: func(j *teamsv1.Job) string { return meetingState(j.GetStatus()).word },
						Tone: func(j *teamsv1.Job) style.Tone { return meetingState(j.GetStatus()).tone }},
					{Title: kit.T("Meeting"), Width: style.Fr(3), Text: meetingTitle},
					{Title: kit.T("Changed"), Width: 17, Text: func(j *teamsv1.Job) string { return short(j.GetUpdated()) }},
					{Title: kit.T("Tries"), Width: 8, Align: style.End, Text: func(j *teamsv1.Job) string { return kit.Number(j.GetTries()) }},
					{Title: kit.T("Why"), Width: style.Fr(2), Quiet: true, Text: (*teamsv1.Job).GetError},
				}
				if !roomy {
					columns = without(columns, kit.T("Tries"), kit.T("Changed"))
				}
				return lead(len(all), kit.Table(kit.TableProps[*teamsv1.Job]{
					Label: kit.T("Meetings"), Items: all, Key: (*teamsv1.Job).GetId, Selected: firstRow(all, (*teamsv1.Job).GetId), Filter: len(all) > 10,
					Empty:   kit.T("There are no matching meetings."),
					Columns: columns,
					OnOpen:  func(j *teamsv1.Job) { env.Push(meetingTitle(j), meetingPage(j.GetId())) },
					Actions: func(j *teamsv1.Job) []kit.Action { return meetingActions(env, j) },
				}))
			})
		}))
})

// filterMeetings asks which meetings to show.
func filterMeetings(env *kit.Env, props meetingsProps) {
	options := []kit.Choice{
		{Value: anything, Label: kit.T("All states")},
		{Value: "resolving_meeting,fetching_transcript,downloading_recording,transcribing_audio,summarizing,delivering", Label: kit.T("In progress")},
		{Value: "failed,retry_scheduled", Label: kit.T("Not summarized")},
	}
	for _, s := range meetingStates {
		options = append(options, kit.Choice{Value: s, Label: meetingState(s).word})
	}
	env.Choose(kit.Choosing{Title: kit.T("Filter the meetings"), Options: options, Pick: func(_ context.Context, value string) error {
		props.setStates(chosen(value))
		return nil
	}})
}

// askMeeting asks for a meeting and passes it to a /teams-pipeline command.
func askMeeting(env *kit.Env, title, yes, verb string) {
	env.Prompt(kit.Prompt{
		Title: title, Label: kit.T("Meeting"), Placeholder: "https://teams.microsoft.com/l/meetup-join/...", Yes: yes,
		Hint: kit.T("A Teams meeting ID or join link."),
		Submit: func(_ context.Context, meeting string) error {
			meeting = strings.TrimSpace(meeting)
			if meeting == "" || strings.ContainsAny(meeting, " \t") {
				return errors.New(kit.T("Enter one ID or one link, without spaces."))
			}
			teamsCommand(env, title, verb+meeting)
			return nil
		},
	})
}

// retryMeeting asks which meeting without a summary to try again.
func retryMeeting(ctx context.Context, env *kit.Env) error {
	answer, err := teamsClient(env).Jobs(ctx, &teamsv1.JobsRequest{Statuses: []string{"failed", "retry_scheduled"}, Limit: 50})
	if err != nil {
		return err
	}
	options := []kit.Choice{{Value: anything, Label: kit.T("The latest failed meeting")}}
	for _, j := range answer.GetJobs() {
		options = append(options, kit.Choice{Value: j.GetId(), Label: meetingTitle(j), About: j.GetError()})
	}
	env.Choose(kit.Choosing{Title: kit.T("Retry a meeting"), Options: options, Custom: true,
		Pick: func(_ context.Context, id string) error {
			runMeeting(env, chosen(id), "", false)
			return nil
		}})
	return nil
}

// runMeeting summarizes a meeting again and shows each step. An empty ID means the latest failed meeting. With force, the summary is sent
// again to every place that already has it.
func runMeeting(env *kit.Env, id, title string, force bool) {
	env.Task(kit.Task{Title: kit.T("Summarize %s", kit.Or(title, id, kit.T("the latest failed meeting"))),
		Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Working on the meeting"), 0, 0)
			steps, stop := context.WithCancel(ctx)
			defer stop()
			last := map[string]string{}
			first := true
			follower := env.Client.FollowTeamsPipeline(steps, &teamsv1.JobsRequest{}, func(r *teamsv1.WatchResponse) {
				for _, j := range r.GetJobs() {
					if before, known := last[j.GetId()]; !first && (!known || before != j.GetStatus()) && (id == "" || id == j.GetId() || id == j.GetMeetingId()) {
						s := meetingState(j.GetStatus())
						log.Say(s.tone, kit.T("%s: %s", meetingTitle(j), s.word))
					}
					last[j.GetId()] = j.GetStatus()
				}
				first = false
			}, icebath.FollowOptions{})
			answer, err := teamsClient(env).Run(ctx, &teamsv1.RunRequest{Id: id, Force: force, RequestId: uuid.NewString()})
			stop()
			_ = follower.Wait()
			if err != nil {
				return err
			}
			for _, d := range answer.GetJob().GetDelivered() {
				log.Quiet(d)
			}
			if s := meetingState(answer.GetJob().GetStatus()); answer.GetJob().GetStatus() != "completed" {
				log.Say(s.tone, s.word)
				return errors.New(answer.GetSaid())
			}
			log.Say(style.Success, answer.GetSaid())
			return nil
		}})
}

// meetingActions returns the actions available for a meeting.
func meetingActions(env *kit.Env, j *teamsv1.Job) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Summarize again"), Key: "g", Do: func() { runMeeting(env, j.GetId(), meetingTitle(j), false) }},
		{Label: kit.T("Send again everywhere"), Key: "s", Hidden: len(j.GetDelivered()) == 0,
			Confirm: kit.T("Summarize %s and send the summary again to every place that already has it?", meetingTitle(j)),
			Run: func(context.Context) error {
				runMeeting(env, j.GetId(), meetingTitle(j), true)
				return nil
			}},
		{Label: kit.T("Open the meeting"), Key: "o", Hidden: j.GetJoinUrl() == "", Do: func() { env.OpenLink(j.GetJoinUrl()) }},
	}
}

// meetingPage shows a meeting with its summary. An empty ID means the latest meeting with a summary.
var meetingPage = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	followed := useTeams(c, "")
	marks := ""
	for _, j := range followed.Value.GetJobs() {
		if id == "" || j.GetId() == id || j.GetMeetingId() == id {
			marks += fmt.Sprintf("%s %s %d %d;", j.GetId(), j.GetStatus(), j.GetTries(), j.GetUpdated().AsTime().UnixNano())
		}
	}
	read := kit.UseQuery(c, func(ctx context.Context) (*teamsv1.JobResponse, error) {
		return teamsClient(env).Job(ctx, &teamsv1.JobRequest{Id: id})
	}, id, marks)
	j := read.Value.GetJob()
	var actions []kit.Action
	if j != nil {
		actions = append(meetingActions(env, j), kit.Action{Label: kit.T("Copy the summary"), Key: "y", Hidden: j.GetSummary() == "",
			Do: func() { env.Copy(j.GetSummary()) }})
	}
	return kit.Body(kit.BodyProps{Group: kit.T("This meeting"), Actions: actions},
		kit.Load(read, func(r *teamsv1.JobResponse) element.Node {
			j := r.GetJob()
			var summary element.Node
			if j.GetSummary() != "" {
				summary = component.Selectable(component.SelectableProps{},
					component.Markdown(component.MarkdownProps{Content: j.GetSummary()}))
			}
			return column(
				heading(meetingTitle(j), meetingState(j.GetStatus()), short(j.GetStart())),
				scroll(kit.Facts(meetingFacts(j)...), summary))
		}))
})

// meetingFacts returns a meeting's details and its summary's status.
func meetingFacts(j *teamsv1.Job) []kit.Fact {
	from := words(j.GetStrategy())
	switch j.GetStrategy() {
	case "transcript_first":
		from = kit.T("The meeting transcript")
	case "recording_stt_fallback":
		from = kit.T("The transcribed recording")
	}
	return []kit.Fact{
		{Label: kit.T("Error"), Value: j.GetError(), Tone: style.Danger},
		{Label: kit.T("Next try"), Value: when(j.GetNext())},
		{Label: kit.T("Tries"), Value: kit.Number(j.GetTries())},
		{Label: kit.T("Started"), Value: when(j.GetStart())},
		{Label: kit.T("Ended"), Value: when(j.GetEnd())},
		{Label: kit.T("Participants"), Value: strings.Join(j.GetParticipants(), ", ")},
		{Label: kit.T("Based on"), Value: from},
		{Label: kit.T("Sent to"), Value: strings.Join(j.GetDelivered(), "\n")},
		{Label: kit.T("Link"), Value: j.GetJoinUrl()},
		{Label: kit.T("Reported"), Value: when(j.GetCreated())},
		{Label: kit.T("Changed"), Value: when(j.GetUpdated())},
		{Label: kit.T("Meeting"), Value: j.GetMeetingId()},
		{Label: kit.T("ID"), Value: j.GetId()},
	}
}
