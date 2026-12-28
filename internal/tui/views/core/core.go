// Package core has the views for the client itself: this window, the tasks it started, and a page for making any server call by
// name.
package core

import (
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{
		{
			ID: "window", Title: kit.T("This window"), Group: kit.T("icebath"),
			About:    kit.T("This window's server, how its sessions start, and what this computer offers to other servers"),
			Keywords: []string{"device", "computer", "yolo", "approvals", "server", "shell", "environment", "client"},
			Render:   func(string) element.Node { return window() },
		},
		{
			ID: "tasks", Title: kit.T("Tasks"), Group: kit.T("icebath"),
			About:  kit.T("Work that this window started, with logs"),
			Render: func(string) element.Node { return tasks() },
		},
		{
			ID: "api", Title: kit.T("All server calls"), Group: kit.T("icebath"),
			About:    kit.T("Make any server call by name, with a form for its request"),
			Keywords: []string{"rpc", "service", "explorer", "request"},
			Render:   func(arg string) element.Node { return explorer(arg) },
		},
	}
}

// tasks lists the work that this window started, both running and finished.
var tasks = component.View(func(c *state.Ctx) element.Node {
	env := kit.Use(c)
	all := kit.UseTasks(c)
	for _, run := range all {
		state.Use(c, run.State()) // The list updates with each task.
	}
	return kit.Body(kit.BodyProps{About: kit.T("Work that this window started. A task keeps running while its log is closed.")},
		kit.Table(kit.TableProps[*kit.Running]{
			Label: kit.T("Tasks"), Items: all, Empty: kit.T("This window has not started any tasks yet."),
			Key: func(r *kit.Running) string { return time.Duration(r.ID).String() },
			Columns: []kit.Column[*kit.Running]{
				{Title: kit.T("Task"), Width: style.Fr(3), Text: func(r *kit.Running) string { return r.Title }},
				{Title: kit.T("Started"), Width: 22, Text: func(r *kit.Running) string { return kit.Ago(r.Started) }},
				{Title: kit.T("State"), Width: 28, Text: standing, Tone: func(r *kit.Running) style.Tone {
					switch now := r.Peek(); {
					case !now.Ended:
						return style.Primary
					case now.Failed != "":
						return style.Danger
					}
					return style.Success
				}},
			},
			OnOpen: func(r *kit.Running) { env.ShowTask(r) },
			Actions: func(r *kit.Running) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Show the log"), Key: "l", Do: func() { env.ShowTask(r) }},
					{Label: kit.T("Stop"), Key: "s", Tone: style.Danger, Disabled: r.Peek().Ended, Do: r.Stop},
				}
			},
		}),
	)
})

// standing returns a task's status.
func standing(r *kit.Running) string {
	switch now := r.Peek(); {
	case !now.Ended:
		return kit.T("Running")
	case now.Failed != "":
		return kit.T("Failed after %s", kit.Span(now.Took.Round(time.Second)))
	default:
		return kit.T("Done in %s", kit.Span(now.Took.Round(time.Second)))
	}
}
