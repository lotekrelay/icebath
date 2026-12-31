package meetings

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	teamspipelinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1/teamspipelinev1connect"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const (
	enabled  = "teams_pipeline.enabled" // The setting that turns the summaries on (teamspipeline.v1.TeamsPipelineService).
	pipeline = "teams_pipeline"         // The owner of the subscriptions (WebhooksService.Renew).
	graph    = "msgraph"                // The settings of the app registration at Microsoft.
)

// job is a line of the tab: a meeting, or the pipeline itself for the key "".
type job struct {
	*teamspipelinev1.Job
	group string
}

// rerun is a meeting to work on again.
type rerun struct {
	id, title string
	force     bool // Sends the summary to where it already went too.
}

var teams = component.View(func(c *state.Ctx) element.Node {
	l, nav, words := state.Use(c, link.Current), state.Use(c, shell.Current), link.Words(c)
	followed := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*teamspipelinev1.WatchResponse), opts icebath.FollowOptions) error {
		return w.FollowTeamsPipeline(ctx, nil, emit, opts).Wait()
	})
	turn := link.Do(c, link.Act[bool]{Name: "Turn meeting summaries on or off", Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
		saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: enabled, Value: strconv.FormatBool(on), Consented: link.Consented(ctx)})
		return link.Did(saved.GetNote()), err
	}})
	run := link.Do(c, link.Act[rerun]{Name: "Run the meeting again",
		Ask: func(r rerun) *link.Question {
			if !r.force {
				return nil
			}
			return &link.Question{Title: "Send the summary of " + r.title + " everywhere again?", Text: "Those who have it already get it a second time.", Yes: "Send it again", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, r rerun) (link.Outcome, error) {
			done, err := teamspipelinev1connect.NewTeamsPipelineServiceClient(conn).Run(ctx, &teamspipelinev1.RunRequest{Id: r.id, Force: r.force, RequestId: rand.Text()})
			out := link.Outcome{Said: kit.Plain(done.GetSaid())}
			switch {
			case done.GetJob().GetStatus() == "failed":
				out.Tone = link.Broke
			case done.GetJob().GetError() != "" || done.GetJob().GetStatus() != "completed":
				out.Tone = link.Warned
			}
			return out, err
		}})
	renew := link.Do(c, link.Act[struct{}]{Name: "Renew the subscriptions", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := webhooksv1connect.NewWebhooksServiceClient(conn).Renew(ctx, &webhooksv1.RenewRequest{Owner: pipeline, RequestId: rand.Text()})
		out := link.Outcome{Said: done.GetSaid(), Detail: strings.Join(done.GetProblems(), "\n")}
		if len(done.GetProblems()) > 0 {
			out.Tone = link.Broke
		}
		return out, err
	}})

	return ui.Show(followed, func(now *teamspipelinev1.WatchResponse) element.Node {
		s := now.GetStanding()
		return ui.Browse(ui.Browser[job]{Label: "Teams meetings", Items: jobs(now), Key: func(j job) string { return "job:" + j.GetId() }, Group: func(j job) string { return j.group },
			Text: func(j job) string { return j.GetMeetingId() + " " + strings.Join(j.GetParticipants(), " ") },
			Row: func(j job) ui.Row {
				if j.Job == nil {
					mark, word := standing(s)
					return ui.Row{State: mark, Name: "Teams meeting summaries", Status: word}
				}
				mark, word := working(j.Job)
				return ui.Row{State: mark, Name: title(j.Job), About: words.When(cmp.Or(j.GetStart(), j.GetCreated()).AsTime().Local()), Status: word}
			},
			Commands: func(j job) []ui.Command {
				if j.Job == nil {
					set := ui.Can("Set it up", "y", func() { nav.Setting(graph) })
					on := ui.Do(map[bool]string{true: "Turn off", false: "Turn on"}[s.GetEnabled()], "t", turn, !s.GetEnabled())
					all := []ui.Command{on, set}
					if s.GetMissing() != "" {
						all = []ui.Command{set, on}
					}
					if len(s.GetSubscriptions()) > 0 {
						all = append(all, ui.Do("Renew the subscriptions", "n", renew, struct{}{}))
					}
					return all
				}
				all := []ui.Command{ui.Do("Run it again", "r", run, rerun{id: j.GetId(), title: title(j.Job)})}
				if len(j.GetDelivered()) > 0 {
					all = append(all, ui.Do("Send it everywhere again", "e", run, rerun{j.GetId(), title(j.Job), true}))
				}
				return all
			},
			Detail: func(j job) element.Node {
				if j.Job == nil {
					return stands(standsProps{s, words})
				}
				return meeting(l, words, j.Job)
			}})
	})
})

// jobs lists the pipeline first, then the meetings that failed or wait for another try, then the others, the newest first.
func jobs(now *teamspipelinev1.WatchResponse) []job {
	all := []job{{group: "Pipeline"}}
	var rest []job
	for _, j := range now.GetJobs() {
		if mark, _ := working(j); mark == ui.Failed || mark == ui.Attention {
			all = append(all, job{j, "Did not work"})
		} else {
			rest = append(rest, job{j, "Meetings"})
		}
	}
	return append(all, rest...)
}

func title(j *teamspipelinev1.Job) string {
	return kit.Plain(cmp.Or(j.GetTitle(), j.GetMeetingId(), j.GetId()))
}

// standing says how the pipeline does. What it lacks comes before everything else, since it cannot work without.
func standing(s *teamspipelinev1.Standing) (ui.State, string) {
	switch {
	case s.GetMissing() != "":
		return ui.Failed, "Not set up"
	case len(s.GetProblems()) > 0 && s.GetEnabled():
		return ui.Failed, "Does not work"
	case !s.GetEnabled():
		return ui.Off, "Off"
	case !s.GetRunning():
		return ui.Attention, "Not running"
	case len(s.GetWarnings()) > 0:
		return ui.Attention, "Works, with a warning"
	}
	return ui.Good, "On"
}

// steps are the words for what the pipeline does with a meeting (teamspipeline.v1.Job.status).
var steps = map[string]string{"received": "Received", "resolving_meeting": "Finding the meeting", "fetching_transcript": "Reading the transcript", "downloading_recording": "Downloading the recording",
	"transcribing_audio": "Writing it down", "summarizing": "Summing it up", "delivering": "Sending the summary", "completed": "Summed up", "failed": "Failed", "retry_scheduled": "Tries again"}

func working(j *teamspipelinev1.Job) (ui.State, string) {
	mark := ui.Working
	switch j.GetStatus() {
	case "completed":
		mark = ui.Good
	case "failed":
		mark = ui.Failed
	case "retry_scheduled":
		mark = ui.Attention
	case "received":
		mark = ui.Plain
	}
	return mark, cmp.Or(steps[j.GetStatus()], j.GetStatus())
}

type standsProps struct {
	*teamspipelinev1.Standing
	words *lang.Language
}

// stands is the state of the pipeline with what it says about itself.
var stands = component.New(func(c *state.Ctx, p standsProps) element.Node {
	said := link.Load(c, func(ctx context.Context, conn link.Conn) (string, error) {
		now, err := teamspipelinev1connect.NewTeamsPipelineServiceClient(conn).Status(ctx, &teamspipelinev1.ProfileRequest{})
		return now.GetSaid(), err
	}, p.GetEnabled(), p.GetMissing(), p.GetRunning(), len(p.GetProblems()), len(p.GetSubscriptions()))
	var parts []element.Node
	for _, why := range p.GetProblems() {
		parts = append(parts, ui.Status(ui.Failed, kit.Plain(why)))
	}
	for _, why := range p.GetWarnings() {
		parts = append(parts, ui.Status(ui.Attention, kit.Plain(why)))
	}
	var facts []ui.Fact
	add := func(label, value string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: kit.Plain(value)})
		}
	}
	add("Turned on", map[bool]string{true: "Yes", false: "No"}[p.GetEnabled()])
	add("Missing", p.GetMissing())
	add("Told of meetings at", p.GetNotify())
	add("Summaries go to", p.GetDeliver())
	add("Watches", strings.Join(p.GetResources(), ", "))
	for _, s := range p.GetSubscriptions() {
		f := ui.Fact{Label: "Subscription", Value: kit.Plain(s.GetResource()), State: ui.Good}
		if s.GetStatus() != "active" {
			f.State = ui.Failed
		}
		f.Notes = []string{s.GetStatus()}
		if s.GetExpires() != nil {
			f.Notes = append(f.Notes, "Runs out "+p.words.When(s.GetExpires().AsTime().Local()))
		}
		facts = append(facts, f)
	}
	return kit.Stack(kit.Stack(parts...), ui.Sheet(facts...), ui.Show(said, func(text string) element.Node { return ui.Quiet(kit.Plain(text), ui.Prose) }))
})

func meeting(l *link.Link, words *lang.Language, j *teamspipelinev1.Job) element.Node {
	var facts []ui.Fact
	if j.GetError() != "" {
		facts = append(facts, ui.Fact{Label: "What went wrong", Value: kit.Plain(j.GetError()), State: ui.Failed})
	}
	if j.GetNext() != nil {
		facts = append(facts, ui.Fact{Label: "Next try", Value: words.When(j.GetNext().AsTime().Local())})
	}
	if j.GetTries() > 0 {
		facts = append(facts, ui.Fact{Label: "Tries", Value: strconv.Itoa(int(j.GetTries()))})
	}
	if j.GetStart() != nil {
		when := words.When(j.GetStart().AsTime().Local())
		if j.GetEnd() != nil {
			when += ", for " + words.Span(j.GetEnd().AsTime().Sub(j.GetStart().AsTime()).Round(time.Minute))
		}
		facts = append(facts, ui.Fact{Label: "Held", Value: when})
	}
	if len(j.GetParticipants()) > 0 {
		facts = append(facts, ui.Fact{Label: "Who was there", Value: strings.Join(kit.Plains(j.GetParticipants()), ", ")})
	}
	for i, to := range j.GetDelivered() {
		facts = append(facts, ui.Fact{Label: map[bool]string{true: "Sent to"}[i == 0], Value: kit.Plain(to)})
	}
	var summary element.Node
	if j.GetSummary() != "" {
		summary = component.Markdown(component.MarkdownProps{Content: kit.Plain(j.GetSummary()), OnLinkClick: l.Follow})
	} else if !slices.Contains([]string{"failed", "retry_scheduled"}, j.GetStatus()) {
		summary = ui.Quiet("There is no summary yet.")
	}
	return kit.Stack(ui.Sheet(facts...), summary)
}
