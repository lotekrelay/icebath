package kanban

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// load is one assignee's tasks, counted by status.
type load struct {
	name   string
	gone   bool // No profile has this name
	counts map[string]int32
}

// total returns the number of tasks in a load.
func (l load) total() int {
	n := 0
	for _, c := range l.counts {
		n += int(c)
	}
	return n
}

// numbersTab counts the board's tasks by lane and by assignee.
var numbersTab = component.New(func(c *state.Ctx, d desk) element.Node {
	happened := usePulse(c, d)
	stats := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.StatsResponse, error) {
		return d.client().Stats(ctx, &kanbanv1.StatsRequest{Board: d.board})
	}, d.board, happened)
	people := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.AssigneesResponse, error) {
		return d.client().Assignees(ctx, &kanbanv1.AssigneesRequest{Board: d.board})
	}, d.board, happened)
	reload := func() {
		stats.Reload()
		people.Reload()
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: reload}}},
		kit.Load(stats, func(r *kanbanv1.StatsResponse) element.Node {
			loads := []load{{name: kit.T("All tasks"), counts: r.GetByStatus()}}
			for _, a := range people.Value.GetAssignees() {
				counts := r.GetByAssignee()[a.GetName()].GetCounts()
				if counts == nil {
					counts = a.GetCounts()
				}
				loads = append(loads, load{name: a.GetName(), gone: !a.GetOnDisk(), counts: counts})
			}
			columns := []kit.Column[load]{
				{Title: kit.T("Assignee"), Width: style.Fr(1), Text: func(l load) string {
					if l.gone {
						return kit.T("%s (no profile)", l.name)
					}
					return l.name
				}},
				{Title: kit.T("All"), Width: 5, Align: style.End, Text: func(l load) string { return strconv.Itoa(l.total()) }},
			}
			for _, key := range laneKeys[:len(laneKeys)-1] {
				columns = append(columns, kit.Column[load]{Title: laneName(key), Width: style.Cells(len([]rune(laneName(key)))), Align: style.End,
					Text: func(l load) string { return kit.Or(count(int(l.counts[key])), "-") }})
			}
			return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
				kit.Facts(
					kit.Fact{Label: kit.T("Longest wait"), Value: kit.Or(seconds(r.GetOldestReadySeconds()), kit.T("No ready tasks are waiting."))},
					kit.Fact{Label: kit.T("Counted at"), Value: when(r.GetAt())}),
				kit.Table(kit.TableProps[load]{Label: kit.T("Tasks by assignee"), Items: loads, Key: func(l load) string { return l.name },
					Columns: columns, NoSort: true}))
		}))
})

// trouble is one diagnostic for a task.
type trouble struct {
	task    *kanbanv1.TaskDiagnostics
	warning *kanbanv1.Warning
}

// healthProps are the props of healthTab.
type healthProps struct {
	desk     desk
	severity string // Lowest severity to show at first
}

// healthTab lists the problems with the board's tasks and offers the board's maintenance actions.
var healthTab = component.New(func(c *state.Ctx, props healthProps) element.Node {
	d := props.desk
	least, setLeast := state.UseState(c, props.severity)
	happened := usePulse(c, d)
	found := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.DiagnosticsResponse, error) {
		return d.client().Diagnostics(ctx, &kanbanv1.DiagnosticsRequest{Board: d.board, Severity: least})
	}, d.board, happened, least)
	narrow := kit.Action{Label: kit.T("Filter"), Key: "f", Do: func() {
		d.env.Choose(kit.Choosing{Title: kit.T("Show"), Options: []kit.Choice{
			{Value: "all", Label: kit.T("Everything")}, {Value: "error", Label: kit.T("Errors and worse")},
			{Value: "critical", Label: kit.T("Only critical problems")},
		}, Pick: func(_ context.Context, picked string) error {
			if picked == "all" {
				picked = ""
			}
			setLeast(picked)
			return nil
		}})
	}}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		narrow,
		{Label: kit.T("Check and repair"), Key: "p", Confirm: kit.T("Check the board's file, and rebuild its indexes if they are damaged? " +
			"A copy of the file is made first."), Run: func(context.Context) error { d.repair(); return nil }},
		{Label: kit.T("Clean up"), Key: "g", Do: d.clean},
		{Label: kit.T("Reload"), Key: "r", Do: found.Reload},
	}}, kit.Load(found, func(r *kanbanv1.DiagnosticsResponse) element.Node {
		var all []trouble
		for _, t := range r.GetTasks() {
			for _, w := range t.GetWarnings() {
				all = append(all, trouble{t, w})
			}
		}
		allowed := r.GetAllowed()
		if allowed == "any" {
			allowed = kit.T("Every profile")
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
			kit.Facts(kit.Fact{Label: kit.T("May take tasks"), Value: allowed}),
			kit.Table(kit.TableProps[trouble]{
				Label: kit.T("Diagnostics"), Items: all, Empty: kit.T("No problems were found with this board's tasks."),
				Key: func(t trouble) string { return t.task.GetTask() + "/" + t.warning.GetKind() },
				Columns: []kit.Column[trouble]{
					{Title: kit.T("Severity"), Width: 10, Text: func(t trouble) string { return first(severity(t.warning.GetSeverity())) },
						Tone: func(t trouble) style.Tone { return second(severity(t.warning.GetSeverity())) }},
					{Title: kit.T("Task"), Width: style.Fr(1), Text: func(t trouble) string { return t.task.GetTitle() }},
					{Title: kit.T("Problem"), Width: style.Fr(2), Text: func(t trouble) string { return t.warning.GetTitle() }},
					{Title: kit.T("Last seen"), Width: 16, Quiet: true, Text: func(t trouble) string { return ago(t.warning.GetLast()) }},
				},
				OnOpen: func(t trouble) { d.open(t.task.GetTask(), t.task.GetTitle()) },
				Actions: func(t trouble) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Open the task"), Key: "t", Do: func() { d.open(t.task.GetTask(), t.task.GetTitle()) }},
						{Label: kit.T("Read more"), Key: "i", Do: func() {
							d.env.Show(t.warning.GetTitle(), component.Col(component.Props{Gap: 1},
								component.Text(t.warning.GetDetail()), kit.Facts(warningFacts(t.warning)...), warningData(t.warning)))
						}},
					}
				},
			}))
	}))
})

// warningFacts returns a diagnostic's severity, when it was seen and the attempt it is about.
func warningFacts(w *kanbanv1.Warning) []kit.Fact {
	words, tone := severity(w.GetSeverity())
	times := ""
	if w.GetCount() > 1 {
		times = kit.N(w.GetCount(), "%d time", "%d times", w.GetCount())
	}
	return []kit.Fact{
		{Label: kit.T("Severity"), Value: words, Tone: tone},
		{Label: kit.T("First seen"), Value: when(w.GetFirst())},
		{Label: kit.T("Last seen"), Value: when(w.GetLast())},
		{Label: kit.T("Seen"), Value: times},
		{Label: kit.T("Attempt"), Value: count(int(w.GetRun()))},
	}
}

// warningData shows the facts behind a diagnostic, if there are any.
func warningData(w *kanbanv1.Warning) element.Node {
	if w.GetData() == "" || w.GetData() == "{}" {
		return nil
	}
	return kit.Section(kit.T("Facts"), code(w.GetData()))
}

// warningProps are the props of warningView.
type warningProps struct {
	desk    desk
	task    *kanbanv1.Row
	warning *kanbanv1.Warning
}

// warningView shows a diagnostic on its task's page, with the server's suggested remedies as buttons.
var warningView = component.New(func(c *state.Ctx, props warningProps) element.Node {
	d, w := props.desk, props.warning
	_, tone := severity(w.GetSeverity())
	actions := make([]kit.Action, 0, len(w.GetActions())+1)
	for _, a := range w.GetActions() {
		actions = append(actions, d.remedy(props.task, a))
	}
	actions = append(actions, kit.Action{Label: kit.T("Read more"), Do: func() {
		d.env.Show(w.GetTitle(), component.Col(component.Props{Gap: 1},
			component.Text(w.GetDetail()), kit.Facts(warningFacts(w)...), warningData(w)))
	}})
	return component.Col(component.Props{Style: style.Style{Surface: style.Surface{Material: style.Tint, Tone: tone}, Padding: style.XY(1, 0)}},
		kit.Strong(w.GetTitle()), component.Text(w.GetDetail()), kit.Buttons(actions...))
})

// remedy returns the action for a diagnostic's suggested remedy.
func (d desk) remedy(t *kanbanv1.Row, a *kanbanv1.Action) kit.Action {
	action := kit.Action{Label: a.GetLabel(), Primary: a.GetSuggested()}
	switch a.GetKind() {
	case "reclaim":
		action.Do = func() { d.reclaim(t.GetId()) }
	case "reassign":
		action.Do = func() { d.assign(t) }
	case "comment":
		action.Do = func() { d.comment(t.GetId()) }
	case "workspace":
		action.Do = func() { d.setWorkspace(t, a.GetWorkspace()) }
	default:
		line := a.GetSlash()
		if line == "" {
			line = "/kanban --board " + d.board + " " + a.GetCommand()
		}
		action.Do = func() { d.env.RunCommand(line) }
	}
	return action
}

// repair checks the board's file and rebuilds its indexes if they are damaged.
func (d desk) repair() {
	d.env.Task(kit.Task{Title: kit.T("Check and repair"), Run: func(ctx context.Context, log *kit.Log) error {
		log.Progress(kit.T("Checking the board's file"), 0, 0)
		r, err := d.client().Repair(ctx, &kanbanv1.RepairRequest{Board: d.board, RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		log.Quiet(kit.T("File: %s", r.GetFile()))
		switch r.GetStatus() {
		case "ok":
			log.Say(style.Success, kit.T("The file is fine, and there was nothing to repair."))
			return nil
		case "repaired":
			log.Say(style.Success, kit.T("The file's indexes were damaged and have been repaired."))
		default:
			// The server explains how to rescue a file that it cannot repair.
			log.Say(style.Danger, r.GetMessage())
		}
		for _, said := range r.GetMessages() {
			log.Say(style.Warning, said)
		}
		if len(r.GetReindexed()) > 0 {
			log.Line(kit.T("Indexes rebuilt: %s", strings.Join(r.GetReindexed(), ", ")))
		}
		if len(r.GetAfter()) > 0 && !slices.Equal(r.GetAfter(), []string{"ok"}) {
			log.Line(kit.T("After the repair:"))
			for _, said := range r.GetAfter() {
				log.Say(style.Warning, said)
			}
		}
		if r.GetBackup() != "" {
			log.Line(kit.T("The original file is kept at %s.", r.GetBackup()))
		}
		return nil
	}})
}

// clean deletes what archived and finished tasks have left behind.
func (d desk) clean() {
	d.env.Ask(kit.T("Clean up"), kit.FormProps{
		Message: &kanbanv1.GcRequest{Board: d.board, EventDays: proto.Int32(30), LogDays: proto.Int32(30)}, Hide: []string{"board"},
		Yes: kit.T("Clean up"), Tone: style.Danger,
		Labels: map[string]string{"event_days": kit.T("Days to keep events"), "log_days": kit.T("Days to keep logs")},
		Hints: map[string]string{
			"event_days": kit.T("Deletes older events for finished tasks, and the workspaces for archived tasks. 0 keeps all events."),
			"log_days":   kit.T("Deletes older worker logs. 0 keeps all logs."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			d.env.Task(kit.Task{Title: kit.T("Clean up"), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Cleaning up the board"), 0, 0)
				r, err := d.client().Gc(ctx, m.(*kanbanv1.GcRequest))
				if err != nil {
					return err
				}
				log.Line(kit.N(r.GetWorkspaces(), "%d workspace deleted", "%d workspaces deleted", r.GetWorkspaces()))
				log.Line(kit.N(r.GetEvents(), "%d event deleted", "%d events deleted", r.GetEvents()))
				log.Line(kit.N(r.GetLogs(), "%d log deleted", "%d logs deleted", r.GetLogs()))
				return nil
			}})
			return nil
		},
	})
}
