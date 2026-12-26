package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	runnerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	serverv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/server/v1/serverv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// servicesView lists the background services that every icebath process in the settings folder runs, with icebath's health.
func servicesView() View {
	return View{
		Target: "services", Title: "Services", About: "Health and background services in every icebath process",
		Group: GroupAutomate, Words: "health daemon background scheduler gateway listener restart start stop",
		Render: func(open Open) m.Node { return servicesPage(open) },
	}
}

// servicesItem is one line in the services view: a server health problem, or a background service.
type servicesItem struct {
	// problem is the health problem, nil when the item is a service
	problem *serverv1.Problem
	// service is the background service, nil when the item is a problem
	service *runnerv1.Service
}

// servicesKey returns what tells an item from every other item: a problem by its component, a service by its name and process.
func servicesKey(item servicesItem) string {
	if item.problem != nil {
		return "problem:" + item.problem.GetName() + ":" + item.problem.GetTitle()
	}
	return "service:" + item.service.GetName() + ":" + strconv.Itoa(int(item.service.GetPid()))
}

// servicesHealth says in a word how a service is doing, and the tone for its mark.
func servicesHealth(w *lang.Language, health string) (string, core.Tone) {
	switch health {
	case "well":
		return w.T("healthy"), core.ToneGood
	case "unwell":
		return w.T("unhealthy"), core.ToneWarn
	case "failed":
		return w.T("failed"), core.ToneError
	case "stopped":
		return w.T("stopped"), core.ToneInfo
	}
	return health, core.ToneInfo
}

// servicesWhere returns the heading for the icebath process a service runs in.
func servicesWhere(w *lang.Language, service *runnerv1.Service) string {
	switch {
	case !service.GetElsewhere():
		return w.T("This process")
	case service.GetServer():
		return w.T("Standalone icebath server, process %d", service.GetPid())
	}
	return w.T("Program with an embedded icebath server, process %d", service.GetPid())
}

// servicesEnd says in a word how a service's last run ended.
func servicesEnd(w *lang.Language, kind string) string {
	switch kind {
	case "stopped":
		return w.T("Stopped")
	case "returned":
		return w.T("Ended")
	case "failed":
		return w.T("Failed")
	case "panicked":
		return w.T("Crashed")
	case "down":
		return w.T("Taken down")
	}
	return kind
}

// servicesPage draws the services view: icebath's health problems first, then each background service under the process it runs
// in, with the controls that start, stop, restart and run it once.
var servicesPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	ended, hear := cronEnded(c)
	listed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*runnerv1.ServicesResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowBackgroundServices(ctx, &runnerv1.ServicesRequest{}, each, icebath.FollowOptions{Events: hear}).Stop
	})
	health := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*serverv1.HealthResponse, error) {
		return serverv1connect.NewServerServiceClient(conn).Health(ctx, &serverv1.HealthRequest{})
	}, nil)
	seenListed := m.UseRef(c, (*runnerv1.ServicesResponse)(nil))
	m.UseEffect(c, func() m.Cleanup {
		prev := seenListed.Current
		seenListed.Current = listed
		if prev != nil && listed != nil && prev != listed {
			health.Reload()
		}
		return nil
	}, listed)

	items := make([]servicesItem, 0, len(health.Value.GetProblems())+len(listed.GetServices()))
	for _, problem := range health.Value.GetProblems() {
		items = append(items, servicesItem{problem: problem})
	}
	// The argument is a service name, alone or after one of the verbs that /services takes.
	words := strings.Fields(open.Argument)
	named := ""
	switch {
	case len(words) == 1:
		named = words[0]
	case len(words) > 1:
		named = words[1]
	}
	choose := ""
	for _, service := range listed.GetServices() {
		item := servicesItem{service: service}
		items = append(items, item)
		if choose == "" && named != "" && strings.EqualFold(service.GetName(), named) {
			choose = servicesKey(item)
		}
	}
	said := health.Value
	note := ""
	switch {
	case !health.Ready:
		note = health.Problem
	case said.GetWell() && said.GetInside():
		note = w.T("Healthy, serving the program it runs in")
	case said.GetWell():
		note = w.T("Healthy, serving at %s", said.GetAddress())
	case said.GetAddress() == "" && !said.GetInside():
		note = w.T("Not listening on any address, so its health goes unchecked")
	default:
		note = w.N(len(said.GetProblems()), "%d problem", "%d problems", len(said.GetProblems()))
	}
	control := func(service *runnerv1.Service, verb string) {
		name, title := service.GetName(), cmp.Or(service.GetTitle(), service.GetName())
		pid := int32(0)
		if service.GetElsewhere() {
			pid = service.GetPid()
		}
		until, heading := "ready", w.T("Restart %s", title)
		switch verb {
		case "up":
			heading = w.T("Start %s", title)
		case "down":
			until, heading = "down", w.T("Stop %s", title)
		case "once":
			until, heading = "up", w.T("Run %s once", title)
		}
		state := w.T("ready")
		switch until {
		case "up":
			state = w.As("service state", "up")
		case "down":
			state = w.T("down")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: heading, Close: close,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					client := runnerv1connect.NewRunnerServiceClient(conn)
					done, err := client.Control(ctx, &runnerv1.ControlRequest{Name: name, Verb: verb, Pid: pid, RequestId: uuid.NewString()})
					if err != nil {
						return "", err
					}
					tell(done.GetDone())
					tell(w.T("Waiting for it to be %s.", state))
					waited, err := client.Wait(ctx, &runnerv1.WaitRequest{Names: []string{name}, Until: until, Limit: durationpb.New(time.Minute), Pid: pid})
					if err != nil {
						return "", err
					}
					if !waited.GetMet() {
						why := w.T("%[1]s did not become %[2]s within a minute.", title, state)
						for _, each := range waited.GetServices() {
							if each.GetName() == name && cmp.Or(each.GetUnwell(), each.GetSaid()) != "" {
								why += " " + cmp.Or(each.GetUnwell(), each.GetSaid())
							}
						}
						return "", errors.New(why)
					}
					return w.T("%[1]s is %[2]s.", title, state), nil
				}})
		})
	}
	ask := func(title, about, action string, danger bool, then func()) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, About: about, Action: action, Danger: danger, Close: close,
				Run: func(context.Context) error {
					then()
					return nil
				}})
		})
	}

	page := kit.PageProps{Title: w.T("Services"), Note: note, Close: open.Close, Busy: health.Loading && health.Ready,
		Actions: []kit.Action{
			{Key: "R", Title: w.T("refresh"), Run: health.Reload},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("runner") }},
		}}
	if !ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: ended == "", Problem: ended}))
	}
	return kit.Browse(kit.BrowseProps[servicesItem]{
		Page: page, ID: "services", Items: items, Choose: choose,
		Empty: kit.EmptyProps{Title: w.T("No services"), About: w.T("This icebath process has no background services.")},
		Row: func(item servicesItem) kit.Row {
			if problem := item.problem; problem != nil {
				return kit.Row{Key: servicesKey(item), Title: kit.OneLine(cmp.Or(problem.GetTitle(), problem.GetName())), Note: kit.OneLine(problem.GetWhy()),
					Tone: core.ToneError, Group: w.T("Needs attention")}
			}
			service := item.service
			word, tone := servicesHealth(w, service.GetHealth())
			// The green mark already says a service is healthy, so only a service that is not says how it is and ends its row with a word.
			note := kit.OneLine(cmp.Or(service.GetUnwell(), service.GetSaid()))
			if service.GetHealth() == "well" && !service.GetStopping() {
				word, note = "", ""
			}
			return kit.Row{Key: servicesKey(item), Title: kit.OneLine(cmp.Or(service.GetTitle(), service.GetName())),
				Note: note, Badge: word, Tone: tone, Busy: service.GetStopping(),
				Dim: service.GetHealth() == "stopped", Group: servicesWhere(w, service), Find: service.GetName() + " " + service.GetAbout()}
		},
		Detail: func(item servicesItem) m.Node {
			if problem := item.problem; problem != nil {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(problem.GetTitle(), problem.GetName()), problem.GetWhy()),
					kit.Facts([]kit.Fact{{Name: w.As("component", "Part"), Value: problem.GetName(), Code: true}}),
				)
			}
			service := item.service
			word, tone := servicesHealth(w, service.GetHealth())
			since := w.T("Down since")
			if service.GetUp() {
				since = w.T("Up since")
			}
			readiness := w.T("Not ready")
			readyTone := core.ToneWarn
			if service.GetReady() {
				readiness, readyTone = cronJoin(w.T("Ready"), cronFrom(w, service.GetReadySince())), core.ToneInfo
			}
			if !service.GetUp() {
				readiness = ""
			}
			last := ""
			if end := service.GetLast(); end != nil {
				last = cronJoin(servicesEnd(w, end.GetKind()), w.T("after %s", kit.Took(end.GetRan().AsDuration())), cronFrom(w, end.GetAt()))
			}
			deaths, failing := "", ""
			if n := service.GetDeaths(); n > 0 {
				deaths = w.Number(n)
			}
			if n := service.GetFailing(); n > 0 {
				failing = w.N(n, "%d quick failure in a row", "%d quick failures in a row", n)
			}
			once, held, limit := "", "", ""
			if service.GetOnce() {
				once = w.T("Runs once, without restarts")
			}
			if service.GetHeld() {
				held = w.T("Stays stopped in every icebath process until you start it")
			}
			if service.GetLimit() != nil {
				limit = kit.Took(service.GetLimit().AsDuration())
			}
			process := w.T("%d, this icebath process", service.GetPid())
			if service.GetElsewhere() {
				process = w.T("%d, another icebath process", service.GetPid())
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(service.GetTitle(), service.GetName()), service.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Health"), Value: w.Capital(word), Tone: tone},
					{Name: w.T("State"), Value: service.GetSaid()},
					{Name: w.T("Problem"), Value: service.GetUnwell(), Tone: core.ToneWarn},
					{Name: w.T("Stopped for good"), Value: service.GetGone(), Tone: core.ToneError},
					{Name: since, Value: cronAt(w, service.GetSince())},
					{Name: w.T("Readiness"), Value: cmp.Or(service.GetUnready(), readiness), Tone: readyTone},
					{Name: w.As("noun", "Stopping"), Value: servicesStopping(w, service.GetStopping(), service.GetLate())},
					{Name: w.As("noun", "Starts"), Value: w.Number(service.GetStarts())},
					{Name: w.T("Crashes"), Value: deaths, Tone: core.ToneWarn},
					{Name: w.T("Failing"), Value: failing, Tone: core.ToneError},
					{Name: w.T("Last run"), Value: last},
					{Name: w.T("Why it ended"), Value: service.GetLast().GetCause()},
					{Name: w.T("Next start"), Value: cronAt(w, service.GetNext())},
					{Name: w.As("verb", "Runs"), Value: once},
					{Name: w.T("Held"), Value: held, Tone: core.ToneWarn},
					{Name: w.T("Stop limit"), Value: limit},
					{Name: w.T("Profiles"), Value: strings.Join(service.GetProfiles(), ", ")},
					{Name: w.T("Process"), Value: process},
					{Name: w.T("Name"), Value: service.GetName(), Code: true},
				}),
			)
		},
		Actions: func(item servicesItem) []kit.Action {
			service := item.service
			if service == nil {
				return nil
			}
			title := cmp.Or(service.GetTitle(), service.GetName())
			var acts []kit.Action
			for _, verb := range service.GetVerbs() {
				switch verb {
				case "restart":
					acts = append(acts, kit.Action{Key: "enter", Title: w.T("restart"), Main: true, Run: func() {
						ask(w.T("Restart %s?", title), w.T("It stops and starts again, and what it serves pauses for a moment."), w.T("Restart"), false,
							func() { control(service, "restart") })
					}})
				case "down":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("stop"), Danger: true, Run: func() {
						ask(w.T("Stop %s?", title), w.T("It stops in every icebath process on this host and stays stopped until you start it again."),
							w.T("Stop"), true, func() { control(service, "down") })
					}})
				case "up":
					acts = append(acts, kit.Action{Key: "space", Title: w.T("start"), Main: true, Run: func() { control(service, "up") }})
				case "once":
					acts = append(acts, kit.Action{Title: w.T("run once without restarts"), Run: func() { control(service, "once") }})
				}
			}
			return acts
		},
	})
})

// servicesStopping says that something is in progress, and that it takes longer than it should when late is set.
func servicesStopping(w *lang.Language, on, late bool) string {
	switch {
	case on && late:
		return w.T("Taking longer than its stop limit")
	case on:
		return w.T("In progress")
	}
	return ""
}
