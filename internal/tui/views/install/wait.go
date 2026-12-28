package install

import (
	"context"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// waitUsual is the default time to wait for services.
const waitUsual = time.Minute

// waitLimits lists the available time limits. The server waits for ten minutes at most.
var waitLimits = []time.Duration{10 * time.Second, 30 * time.Second, waitUsual, 5 * time.Minute, 10 * time.Minute}

// waiting describes a wait for services.
type waiting struct {
	names []string      // Service names. Empty means all services.
	until string        // State to reach: up, ready or down.
	any   bool          // One of the services is enough.
	limit time.Duration // Maximum time to wait.
	pid   int32         // Process that runs the services. Zero means the connected server.
}

// parseWait parses the arguments for /services wait: a state, service names, "any", and "for" with a time.
func parseWait(words []string) *waiting {
	w := &waiting{until: "ready", limit: waitUsual}
	for i := 0; i < len(words); i++ {
		word := strings.ToLower(words[i])
		switch {
		case i == 0 && slices.Contains([]string{"up", "ready", "down"}, word):
			w.until = word
		case word == "any":
			w.any = true
		case word == "for" && i+1 < len(words):
			i++
			if d, err := time.ParseDuration(words[i]); err == nil && d > 0 {
				w.limit = min(d, waitLimits[len(waitLimits)-1])
			}
		default:
			w.names = append(w.names, word)
		}
	}
	return w
}

// askWait asks what to wait for, with start as the initial values, and then waits as a task.
func askWait(env *kit.Env, services []*runnerv1.Service, start waiting) {
	env.Dialog(kit.Dialog{Title: kit.T("Wait for services"), Width: 72, Body: func(shut func()) element.Node {
		return waitForm(waitProps{services: services, start: start, shut: shut})
	}})
}

type waitProps struct {
	services []*runnerv1.Service
	start    waiting
	shut     func()
}

// waitForm is the form inside the askWait dialog.
var waitForm = component.New(func(c *state.Ctx, props waitProps) element.Node {
	env := kit.Use(c)
	ask, set := state.UseState(c, props.start)
	var names, processes []component.Choice[string]
	others := map[int32]bool{}
	processes = append(processes, component.Choice[string]{Item: component.Item{ID: "here", Label: kit.T("This server")}})
	for _, s := range props.services {
		if s.GetElsewhere() == (ask.pid != 0) && (ask.pid == 0 || s.GetPid() == ask.pid) {
			names = append(names, component.Choice[string]{
				Item: component.Item{ID: s.GetName(), Label: kit.Or(s.GetTitle(), s.GetName())}, Value: s.GetName(),
			})
		}
		if s.GetElsewhere() && !others[s.GetPid()] {
			others[s.GetPid()] = true
			n := plain(int64(s.GetPid()))
			processes = append(processes, component.Choice[string]{Item: component.Item{Label: kit.T("Process %s", n)}, Value: n})
		}
	}
	limits := make([]component.Choice[time.Duration], 0, len(waitLimits)+1)
	for _, d := range waitLimits {
		limits = append(limits, component.Choice[time.Duration]{Item: component.Item{Label: kit.Span(d)}, Value: d})
	}
	if !slices.Contains(waitLimits, props.start.limit) {
		limits = append(limits, component.Choice[time.Duration]{
			Item: component.Item{Label: kit.Span(props.start.limit)}, Value: props.start.limit,
		})
	}
	var process element.Node
	if len(others) > 0 {
		process = component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("In")},
				Value: state.Bind(pid(ask.pid), func(next string) {
					// Another process runs different services, so clear the current selection.
					ask.pid, ask.names = 0, nil
					for n := range others {
						if plain(int64(n)) == next {
							ask.pid = n
						}
					}
					set(ask)
				}),
			},
			Choices: component.Choices[string]{Options: processes},
		})
	}
	return component.Col(component.Props{Gap: 1},
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Until they are"), AutoFocus: true},
				Value: state.Bind(ask.until, func(next string) { ask.until = next; set(ask) }),
			},
			Choices: component.Choices[string]{Options: []component.Choice[string]{
				{Item: component.Item{Label: kit.T("Ready")}, Value: "ready"},
				{Item: component.Item{Label: kit.T("Running")}, Value: "up"},
				{Item: component.Item{Label: kit.T("Stopped")}, Value: "down"},
			}},
		}),
		component.Select(component.SelectProps[time.Duration]{
			Field: component.Field[time.Duration]{
				Props: component.Props{Label: kit.T("For at most")},
				Value: state.Bind(ask.limit, func(next time.Duration) { ask.limit = next; set(ask) }),
			},
			Choices: component.Choices[time.Duration]{Options: limits},
		}),
		process,
		component.MultiSelect(component.MultiSelectProps[string]{
			Field: component.Field[[]string]{
				Props: component.Props{Label: kit.T("Services"), Style: style.Style{MaxHeight: 9}},
				Hint:  kit.T("Leave this empty to wait for all services."),
				Value: state.Bind(ask.names, func(next []string) { ask.names = next; set(ask) }),
			},
			Choices: component.Choices[string]{Options: names},
		}),
		component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: kit.T("One service is enough")},
			Value: state.Bind(ask.any, func(next bool) { ask.any = next; set(ask) }),
		}}),
		kit.Buttons(
			kit.Action{Label: kit.T("Wait"), Primary: true, Do: func() {
				props.shut()
				waitFor(env, ask)
			}},
			kit.Action{Label: kit.T("Cancel"), Do: props.shut},
		),
	)
})

// waitFor waits for services as a task and logs their final state.
func waitFor(env *kit.Env, w waiting) {
	env.Task(kit.Task{Title: kit.T("Wait for services"), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("Waiting for at most %s", kit.Span(w.limit)), 0, 0)
		answer, err := runner(env).Wait(ctx, &runnerv1.WaitRequest{
			Names: w.names, Until: w.until, Any: w.any, Limit: durationpb.New(w.limit), Pid: w.pid,
		})
		if err != nil {
			return err
		}
		for _, s := range answer.GetServices() {
			at := row{service: s}
			_, tone := at.health()
			log.Say(tone, at.title()+": "+at.said())
		}
		if !answer.GetMet() {
			return serverSaid(kit.T("The services did not reach this state within %s.", kit.Span(w.limit)))
		}
		log.Say(style.Success, kit.T("The services have reached this state."))
		return nil
	}})
}
