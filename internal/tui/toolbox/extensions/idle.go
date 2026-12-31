package extensions

import (
	"cmp"
	"context"
	"slices"
	"time"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// tasksEvery is how often the tasks are read again. No stream tells that one ran.
const tasksEvery = 10 * time.Second

// holding pauses a task or lets it go on.
type holding struct {
	extension, task string
	paused          bool
}

// tasks lists the work extensions do while nobody writes, those that failed first.
var tasks = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*extensionsv1.IdleTasksResponse, error) {
		return extensionsv1connect.NewExtensionServiceClient(conn).IdleTasks(ctx, &extensionsv1.IdleTasksRequest{})
	}).On(c, "extensions", link.TopicSessions)
	state.UseInterval(c, tasksEvery, now.Reload)
	hold := link.Do(c, link.Act[holding]{Name: "Pause idle work", Done: func(holding, link.Outcome) { now.Reload() },
		Call: func(ctx context.Context, conn link.Conn, h holding) (link.Outcome, error) {
			done, err := extensionsv1connect.NewExtensionServiceClient(conn).PauseIdleTask(ctx, &extensionsv1.PauseIdleTaskRequest{Extension: h.extension, Task: h.task, Paused: h.paused})
			said := " goes on."
			if done.GetPaused() {
				said = " is paused."
			}
			return link.Did(kit.Plain(h.task) + said), err
		}})
	return ui.Show(now, func(r *extensionsv1.IdleTasksResponse) element.Node {
		all := slices.SortedStableFunc(slices.Values(r.GetTasks()), func(a, b *extensionsv1.IdleTaskState) int {
			rank := func(t *extensionsv1.IdleTaskState) int {
				if t.GetStatus() == "error" {
					return 0
				}
				return 1
			}
			return rank(a) - rank(b)
		})
		if len(all) == 0 {
			return ui.Quiet("No extension does work while nobody writes. One that does shows here with its last run, and you can pause it.", ui.Prose)
		}
		return ui.Browse(ui.Browser[*extensionsv1.IdleTaskState]{Label: "Idle work", Items: all, Key: func(t *extensionsv1.IdleTaskState) string { return t.GetExtension() + "/" + t.GetTask() },
			Row: taskRow, Detail: func(t *extensionsv1.IdleTaskState) element.Node { return taskDetail(words, t) },
			Commands: func(t *extensionsv1.IdleTaskState) []ui.Command {
				label := "Pause"
				if t.GetPaused() {
					label = "Resume"
				}
				return []ui.Command{ui.Do(label, "z", hold, holding{t.GetExtension(), t.GetTask(), !t.GetPaused()})}
			}})
	})
})

func taskRow(t *extensionsv1.IdleTaskState) ui.Row {
	r := ui.Row{State: ui.Good, Name: kit.Plain(t.GetTask()), About: kit.Plain(cmp.Or(t.GetAbout(), t.GetExtension())), Status: "Ready"}
	switch {
	case t.GetPaused():
		r.State, r.Status = ui.Off, "Paused"
	case t.GetStatus() == "error":
		r.State, r.Status, r.About = ui.Failed, "Failed", kit.Plain(cmp.Or(t.GetError(), t.GetAbout()))
	case !t.GetRegistered():
		r.State, r.Status = ui.Off, "Not running"
	}
	return r
}

func taskDetail(words *lang.Language, t *extensionsv1.IdleTaskState) element.Node {
	var f kit.Facts
	f.Mark(ui.Failed, "Why it failed", t.GetError())
	f.Add("What it does", t.GetAbout())
	f.Add("Extension", t.GetExtension())
	if !t.GetRegistered() {
		f.Mark(ui.Off, "Extension runs", "No", "The task waits until it does.")
	}
	last := kit.At(words, t.GetLast())
	if t.GetTook() > 0 {
		f.Add("Last run", last, "It took "+words.Span(time.Duration(t.GetTook()*float64(time.Second)).Round(time.Millisecond)))
	} else {
		f.Add("Last run", cmp.Or(last, "Never"))
	}
	f.Add("What it said", t.GetSummary())
	if t.GetRuns() > 0 {
		f.Add("Runs so far", words.Number(t.GetRuns()))
	}
	f.Add("Next run", kit.At(words, t.GetNext()))
	return ui.Sheet(f...)
}
