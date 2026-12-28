// Package runs has the views for unattended work: unattended runs with their deliveries and history, the services' background jobs,
// batches that run the agent over a dataset, and summaries of Teams meetings.
package runs

import (
	"context"
	"fmt"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	group := kit.T("Automation")
	return []kit.View{
		{
			ID: "runs", Title: kit.T("Runs"), Group: group,
			About:    kit.T("Unattended runs, their deliveries, and background jobs"),
			Keywords: []string{"unattended", "background", "jobs", "deliveries", "delivery", "targets", "attempts", "downloads", "resend"},
			Render:   func(arg string) element.Node { return root(arg) },
		},
		{
			ID: "batch", Title: kit.T("Batches"), Group: group,
			About:    kit.T("Run the agent over a dataset of prompts and save the trajectories"),
			Aliases:  []string{"batches"},
			Keywords: []string{"dataset", "jsonl", "trajectories", "distribution", "training"},
			Render:   func(arg string) element.Node { return batches(arg) },
		},
		{
			ID: "teams-pipeline", Title: kit.T("Teams meeting summaries"), Group: group,
			About:    kit.T("Summaries of Microsoft Teams meetings and the subscriptions that report them"),
			Keywords: []string{"microsoft", "teams", "meeting", "summary", "transcript", "graph"},
			Render:   func(arg string) element.Node { return teams(arg) },
		},
	}
}

// Tab IDs in the runs view.
const (
	tabRuns       = "runs"
	tabJobs       = "jobs"
	tabDeliveries = "deliveries"
	tabHistory    = "history"
	tabChats      = "chats"
	tabTargets    = "targets"
	tabGone       = "gone"
)

// Page IDs in the runs view, in addition to its tabs.
const (
	pageRun = "run"
	pageJob = "job"
)

// place is a location in the runs view.
type place struct {
	Profile string // Profile to show. Empty means the window's profile.
	Page    string // Empty for the tabs, or one of the pages
	Tab     string // Tab to start on
	Ref     string // Item to show: a run, a job, a service, a delivery, a destination or addresses
	Rest    string // Remaining text, such as the reason to stop a run
}

// parseRuns parses the /runs argument.
func parseRuns(arg string) place {
	profile, rest := splitProfile(arg)
	verb, rest := cutWord(rest)
	at := place{Profile: profile, Tab: tabRuns}
	at.Ref, at.Rest = cutWord(rest)
	switch strings.ToLower(verb) {
	case "", "list", "ls", "show", "status":
		at.Ref, at.Rest = "", ""
	case "stop", "cancel", "run":
		if at.Ref != "" {
			at.Page = pageRun
		}
	case "jobs":
		at.Tab = tabJobs
	case "pause", "resume", "remove", "job":
		at.Tab = tabJobs
		if at.Ref != "" {
			at.Page = pageJob
		}
	case "deliveries", "resend", "drop":
		at.Tab = tabDeliveries
		if !strings.EqualFold(verb, "deliveries") {
			at.Ref, at.Rest = "", at.Ref
		}
	case "attempts", "history":
		at.Tab = tabHistory
	case "chats":
		at.Tab = tabChats
	case "targets", "check":
		at.Tab, at.Ref, at.Rest = tabTargets, rest, ""
	case "gone", "dead", "revive":
		at.Tab = tabGone
	default:
		at.Page, at.Ref, at.Rest = pageRun, verb, rest
	}
	return at
}

// runner returns a client for the server's runs, jobs and deliveries.
func runner(env *kit.Env) runnerv1connect.RunnerServiceClient {
	return runnerv1connect.NewRunnerServiceClient(env.Conn())
}

// useRuns follows a profile's runs. The server sends the whole list again whenever anything in it changes.
func useRuns(c *state.Ctx, profile string) kit.Query[*runnerv1.ListResponse] {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*runnerv1.ListResponse)) *icebath.Follower {
		return env.Client.FollowUnattendedRuns(ctx, &runnerv1.ListRequest{Profile: profile}, each, icebath.FollowOptions{}).Follower
	}, profile)
}

// pulse returns a text that changes whenever a run starts, progresses, delivers or ends, so that data from the ledger loads again.
func pulse(r *runnerv1.ListResponse) string {
	var b strings.Builder
	for _, run := range everyRun(r) {
		fmt.Fprintf(&b, "%s %s %s %d;", run.GetId(), run.GetState(), run.GetSession(), run.GetAttempt())
		for _, s := range run.GetSent() {
			fmt.Fprintf(&b, "%s %d %t %t %t,", s.GetId(), s.GetTries(), s.GetDelivered(), s.GetUnknown(), s.GetDroppable())
		}
	}
	return b.String()
}

// root is the runs view. It shows its tabs, or the run or job from its argument.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at, goTo := state.UseState(c, parseRuns(arg))
	runs := useRuns(c, at.Profile)
	marks := pulse(runs.Value)
	jobs := useJobs(c, at.Profile, "")
	gone := kit.UseQuery(c, func(ctx context.Context) (*runnerv1.DeadTargetsResponse, error) {
		return runner(env).DeadTargets(ctx, &runnerv1.DeadTargetsRequest{Profile: at.Profile})
	}, at.Profile, marks)

	home := func() { goTo(place{Profile: at.Profile, Tab: at.Tab}) }
	if at.Page != "" {
		back := kit.Action{Label: kit.T("All runs"), Key: "b", Do: home}
		var page element.Node
		if at.Page == pageJob {
			back.Label = kit.T("All background jobs")
			page = jobPage(jobPageProps{profile: at.Profile, id: at.Ref, left: home})
		} else {
			page = runPage(runPageProps{profile: at.Profile, id: at.Ref, reason: at.Rest})
		}
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, aboutProfile(at.Profile), page)
	}
	of := func(tab, value string) string {
		if at.Tab == tab {
			return value
		}
		return ""
	}
	waiting := 0
	for _, j := range jobs.Value.GetJobs() {
		if j.GetState() == "running" {
			waiting++
		}
	}
	return kit.Body(kit.BodyProps{}, aboutProfile(at.Profile), component.Col(component.Props{Key: "tabs", Style: kit.Fill}, kit.Tabs(at.Tab,
		kit.Tab{ID: tabRuns, Label: kit.T("Runs"), Badge: count(len(runs.Value.GetLive())),
			Content: runsTab(runsProps{profile: at.Profile, runs: runs})},
		kit.Tab{ID: tabJobs, Label: kit.T("Jobs"), Badge: count(waiting),
			Content: jobsTab(jobsProps{profile: at.Profile, owner: of(tabJobs, at.Ref)})},
		kit.Tab{ID: tabDeliveries, Label: kit.T("Deliveries"), Content: deliveriesTab(deliveriesProps{
			profile: at.Profile, marks: marks, run: of(tabDeliveries, at.Ref), selected: of(tabDeliveries, at.Rest)})},
		kit.Tab{ID: tabHistory, Label: kit.T("History"), Content: attemptsTab(attemptsProps{
			profile: at.Profile, marks: marks, run: of(tabHistory, at.Ref)})},
		kit.Tab{ID: tabChats, Label: kit.T("Chats"), Content: chatsTab(chatsProps{
			profile: at.Profile, marks: marks, source: of(tabChats, at.Ref), origin: of(tabChats, at.Rest)})},
		kit.Tab{ID: tabTargets, Label: kit.T("Places"), Content: targetsTab(targetsProps{
			profile: at.Profile, addresses: of(tabTargets, at.Ref)})},
		kit.Tab{ID: tabGone, Label: kit.T("Gone"), Badge: count(len(gone.Value.GetTargets())), Content: goneTab(goneProps{
			profile: at.Profile, gone: gone, selected: of(tabGone, at.Ref)})},
	)))
})
