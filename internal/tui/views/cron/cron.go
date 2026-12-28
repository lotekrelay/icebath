// Package cron is the scheduled jobs view. It shows the jobs with their runs, outputs, notes and incidents, the editor for creating and
// changing jobs, the results inbox, the blueprints and suggestions for new jobs, and the scheduler's status.
package cron

import (
	"context"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "cron", Title: kit.T("Scheduled jobs"), Group: kit.T("Automation"),
		About:    kit.T("Prompts and scripts that run on a schedule, and their results"),
		Aliases:  []string{"blueprint", "suggestions"},
		Keywords: []string{"cron", "schedule", "job", "timer", "inbox", "blueprint", "suggestion", "incident", "automation"},
		Render:   func(arg string) element.Node { return root(arg) },
	}}
}

// place is a location in the view: one of its tabs, or another page such as a job's page.
type place struct {
	Page string // pageTabs or one of the other pages
	Tab  string // First tab to show, in the view or on a job's page
	Ref  string // The rest of the argument: a job's ID or name and any text after it, a blueprint, a schedule or a new job's text
	Open int    // Output number to show, starting at 1
	Most int    // Maximum number of inbox items to request
}

// The view's pages.
const (
	pageTabs   = ""
	pageJob    = "job"
	pageEdit   = "edit"
	pageCreate = "create"
	pageTry    = "try"
)

// Tabs in the view and on a job's page.
const (
	tabJobs        = "jobs"
	tabInbox       = "inbox"
	tabIncidents   = "incidents"
	tabBlueprints  = "blueprints"
	tabSuggestions = "suggestions"
	tabStatus      = "status"
	tabOverview    = "overview"
	tabRuns        = "runs"
	tabOutputs     = "outputs"
	tabNotes       = "notes"
)

// parse reads the /cron argument: a verb and the text after it, or a job's ID or name.
func parse(arg string) place {
	arg = strings.TrimSpace(arg)
	verb, rest, _ := strings.Cut(arg, " ")
	rest = strings.TrimSpace(rest)
	job := func(page, tab string) place {
		if rest == "" {
			return place{Tab: tabJobs}
		}
		return place{Page: page, Tab: tab, Ref: rest}
	}
	switch strings.ToLower(verb) {
	case "", "list":
		return place{Tab: tabJobs}
	case "status", "doctor", "tick", "delays", "lift":
		return place{Tab: tabStatus}
	case "inbox":
		most, _ := strconv.Atoi(rest)
		return place{Tab: tabInbox, Most: most}
	case "ack":
		return place{Tab: tabIncidents}
	case "incidents":
		if rest == "" {
			return place{Tab: tabIncidents}
		}
		return job(pageJob, tabIncidents)
	case "blueprint", "blueprints", "bp":
		return place{Tab: tabBlueprints, Ref: rest}
	case "suggestions", "suggest":
		return place{Tab: tabSuggestions}
	case "explain":
		return place{Page: pageTry, Ref: rest}
	case "create", "add":
		return place{Page: pageCreate, Ref: rest}
	case "edit":
		return job(pageEdit, "")
	case "run", "stop", "cancel", "pause", "resume", "remove", "rm", "delete":
		return job(pageJob, tabOverview)
	case "runs", "history":
		return job(pageJob, tabRuns)
	case "outputs", "output":
		p := job(pageJob, tabOutputs)
		if words := strings.Fields(rest); len(words) > 1 {
			p.Open, _ = strconv.Atoi(words[len(words)-1])
		}
		return p
	case "notepad", "notes":
		return job(pageJob, tabNotes)
	}
	return place{Page: pageJob, Tab: tabOverview, Ref: arg}
}

// named returns the job with its ID or name at the start of text, or nil. A name can contain spaces and can be in quotes.
func named(jobs []*cronv1.Job, text string) *cronv1.Job {
	text = strings.TrimSpace(text)
	if text != "" && (text[0] == '"' || text[0] == '\'') {
		if end := strings.IndexByte(text[1:], text[0]); end >= 0 {
			text = text[1 : end+1]
		}
	}
	words := strings.Fields(text)
	for n := len(words); n > 0; n-- {
		ref := strings.Join(words[:n], " ")
		var found []*cronv1.Job
		for _, j := range jobs {
			if j.GetId() == ref {
				return j
			}
			if strings.EqualFold(j.GetName(), ref) || strings.EqualFold(j.GetTitle(), ref) ||
				len(ref) >= 4 && strings.HasPrefix(j.GetId(), ref) {
				found = append(found, j)
			}
		}
		if len(found) == 1 {
			return found[0]
		}
	}
	return nil
}

// service returns the client for the server's scheduled jobs.
func service(env *kit.Env) cronv1connect.CronServiceClient {
	return cronv1connect.NewCronServiceClient(env.Conn())
}

// useJobs follows the profile's jobs. The server sends the whole list again whenever anything in it changes.
func useJobs(c *state.Ctx) kit.Query[*cronv1.ListResponse] {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*cronv1.ListResponse)) *icebath.Follower {
		return env.Client.FollowCron(ctx, &cronv1.ListRequest{}, each, icebath.FollowOptions{}).Follower
	})
}

// root is the whole view. It shows the tabs or the page that matches the argument.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at, goTo := state.UseState(c, parse(arg))
	most, setMost := state.UseState(c, at.Most)
	listed := useJobs(c)
	marks := progress(listed.Value.GetJobs()...)
	inbox := kit.UseQuery(c, func(ctx context.Context) (*cronv1.InboxResponse, error) {
		return service(env).Inbox(ctx, &cronv1.InboxRequest{Limit: int32(most)})
	}, marks, most)

	home := func() { goTo(place{Tab: tabJobs}) }
	show := func(id string) { goTo(place{Page: pageJob, Tab: tabOverview, Ref: id}) }
	back := kit.Action{Label: kit.T("All jobs"), Key: "b", Do: home}
	switch at.Page {
	case pageTry:
		return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, trySchedule(at.Ref))
	case pageCreate:
		return editor(editorProps{start: startOf(at.Ref), done: func(j *cronv1.Job) { show(j.GetId()) }, cancel: home})
	case pageJob, pageEdit:
		return kit.Load(listed, func(r *cronv1.ListResponse) element.Node {
			job := named(r.GetJobs(), at.Ref)
			switch {
			case job == nil:
				return kit.Empty(kit.T("No job has the ID or name \"%s\".", at.Ref), back)
			case at.Page == pageEdit:
				return editor(editorProps{job: job, done: func(j *cronv1.Job) { show(j.GetId()) }, cancel: func() { show(job.GetId()) }})
			}
			return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true},
				jobView(jobProps{job: job, tab: at.Tab, open: at.Open, leave: home}))
		})
	}

	return kit.Body(kit.BodyProps{}, kit.Load(listed, func(r *cronv1.ListResponse) element.Node {
		return kit.Tabs(at.Tab,
			kit.Tab{ID: tabJobs, Label: kit.T("Jobs"), Badge: count(len(r.GetJobs())),
				Content: jobsTab(jobsProps{listed: r, reload: listed.Reload})},
			kit.Tab{ID: tabInbox, Label: kit.T("Inbox"), Badge: count(int(inbox.Value.GetUnread())),
				Content: inboxTab(inboxProps{inbox: inbox, most: most, setMost: setMost})},
			kit.Tab{ID: tabIncidents, Label: kit.T("Incidents"), Badge: count(openIncidents(r.GetJobs())),
				Content: incidentsTab(incidentsProps{marks: marks, open: func(i *cronv1.Incident) {
					env.Push(i.GetJobName(), jobPage(i.GetJob()))
				}})},
			kit.Tab{ID: tabBlueprints, Label: kit.T("Blueprints"), Content: blueprintsTab(at.Ref)},
			kit.Tab{ID: tabSuggestions, Label: kit.T("Suggestions"), Badge: count(len(r.GetSuggestions())),
				Content: suggestionsTab(r)},
			kit.Tab{ID: tabStatus, Label: kit.T("Status"), Content: statusTab(r)},
		)
	}))
})
