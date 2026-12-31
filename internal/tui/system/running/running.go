// Package running is the Services page of System: what runs, what is wrong with it, and how to stop it. Its tabs are the processes the
// agent started, the server's own background services, and the background jobs.
package running

import (
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/jobs"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The parts of the page.
const (
	partProcesses = "processes"
	partServices  = "services"
	partJobs      = "jobs"
)

// View draws the page. The target it was opened by picks the part: "processes" or "ps", "services", or "jobs". The argument of processes
// is the ID of the one to show, and that of services the name of a service.
func View(v shell.Visit) element.Node { return page(v) }

var page = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here := state.Use(c, ui.Here)
	at, show := state.UseState(c, partProcesses)
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch v.Target {
		case "processes", "ps":
			show(partProcesses)
			if v.Argument != "" {
				here.Open(v.Argument, v.Argument)
			}
		case "jobs":
			show(partJobs)
		default:
			show(partServices)
		}
	})
	return ui.Parts("Services", state.Bind(at, show),
		ui.Part{ID: partProcesses, Label: "Processes", Content: processes(processesProps{services: func() { show(partServices) }})},
		ui.Part{ID: partServices, Label: "Services", Content: services()},
		ui.Part{ID: partJobs, Label: "Jobs", Content: work(workProps{services: func() { show(partServices) }})})
})

// Count is the number of services that need the person, for the rail.
func Count(c *state.Ctx) shell.Count {
	all, _ := follow(c).Value()
	n := 0
	for _, e := range entriesOf(all) {
		if e.group() == needsYou {
			n++
		}
	}
	return shell.Count{N: n, Urgent: n > 0}
}

type workProps struct{ services func() }

// work is the part with the background jobs.
var work = component.New(func(c *state.Ctx, p workProps) element.Node {
	nav, here := state.Use(c, shell.Current), state.Use(c, ui.Here)
	fill := ui.Can("Show the services", "v", func() { here.Come(); p.services() })
	for _, target := range []string{"batches", "local-models"} {
		if page, ok := nav.Registry().Target(target); ok {
			fill = ui.Can("Open "+page.Title, "v", func() { nav.Open(target, "") })
			break
		}
	}
	return jobs.Panel("", ui.Empty("No background jobs", "Downloads, installations, compressions and batches show here while they run and after they ended.", fill))
})

// span writes how long something took, cut to its largest whole unit.
func span(words *lang.Language, d time.Duration) string {
	for _, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute} {
		if d >= unit {
			return words.Span(d.Truncate(unit))
		}
	}
	return words.Span(max(d, 0).Truncate(time.Second))
}

// useClock is a hook that draws the component again as time passes, every second while the youngest thing in it is under a minute old,
// and every half minute after that. A youngest of less than zero stops it.
func useClock(c *state.Ctx, youngest time.Duration) {
	_, tick := state.UseState(c, time.Time{})
	every := 30 * time.Second
	switch {
	case youngest < 0:
		every = 0
	case youngest < time.Minute:
		every = time.Second
	}
	state.UseInterval(c, every, func() { tick(time.Now()) })
}
