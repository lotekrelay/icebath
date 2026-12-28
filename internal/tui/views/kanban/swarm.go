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

// swarmsProps are the props of swarmsTab.
type swarmsProps struct {
	desk desk
	root string // Root task ID for the swarm to show first
}

// swarmsTab lists the board's swarms next to the selected swarm's blackboard.
var swarmsTab = component.New(func(c *state.Ctx, props swarmsProps) element.Node {
	d := props.desk
	selected, choose := state.UseState(c, props.root)
	happened := usePulse(c, d)
	tasks := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.TasksResponse, error) {
		return d.client().Tasks(ctx, &kanbanv1.TasksRequest{Board: d.board, Archived: true})
	}, d.board, happened)
	var roots []*kanbanv1.Row
	for _, t := range tasks.Value.GetTasks() {
		if t.GetRole() == "swarm_root" {
			roots = append(roots, t)
		}
	}
	current := selected
	if !slices.ContainsFunc(roots, func(t *kanbanv1.Row) bool { return t.GetId() == selected }) {
		current = ""
		if len(roots) > 0 {
			current = roots[0].GetId()
		}
	}
	create := kit.Action{Label: kit.T("New swarm"), Key: "a", Primary: true, Do: func() {
		d.withWho(kit.T("New swarm"), func(who []kit.Choice) {
			d.env.Push(kit.T("New swarm"), swarmPage(swarmProps{desk: d, who: who, done: func(root string) {
				choose(root)
				d.env.Back()
			}}))
		})
	}}
	return kit.Body(kit.BodyProps{
		Plain: true, Actions: []kit.Action{create},
		About: kit.T("Several workers take on a goal at the same time. A verifier checks their work, and a synthesizer combines the results."),
	}, kit.Load(tasks, func(*kanbanv1.TasksResponse) element.Node {
		table := kit.Table(kit.TableProps[*kanbanv1.Row]{
			Label: kit.T("Swarms"), Items: roots, Key: (*kanbanv1.Row).GetId, Selected: state.Bind(current, choose),
			Empty: kit.T("There are no swarms on this board."),
			Columns: []kit.Column[*kanbanv1.Row]{
				{Title: kit.T("Swarm"), Width: style.Fr(1), Text: (*kanbanv1.Row).GetTitle},
				{Title: kit.T("State"), Width: 10, Text: func(t *kanbanv1.Row) string { return laneName(t.GetStatus()) },
					Tone: func(t *kanbanv1.Row) style.Tone { return laneTone(t.GetStatus()) }},
			},
			OnOpen: d.openRow,
			Actions: func(t *kanbanv1.Row) []kit.Action {
				return []kit.Action{{Label: kit.T("Open its root task"), Key: "t", Do: func() { d.openRow(t) }}}
			},
		})
		if current == "" {
			return table
		}
		return kit.Split("kanban-swarms", 0.4, table, blackboard(blackboardProps{desk: d, root: current, happened: happened}))
	}))
})

// blackboardProps are the props of blackboard.
type blackboardProps struct {
	desk     desk
	root     string
	happened pulse
}

// blackboard shows what a swarm's workers have written down for each other.
var blackboard = component.New(func(c *state.Ctx, props blackboardProps) element.Node {
	d := props.desk
	board := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.BlackboardResponse, error) {
		return d.client().Blackboard(ctx, &kanbanv1.BlackboardRequest{Board: d.board, Root: props.root})
	}, d.board, props.root, props.happened)
	write := func(e *kanbanv1.BlackboardEntry) {
		d.env.Ask(kit.T("Write on the blackboard"), kit.FormProps{
			Message: &kanbanv1.PostRequest{Board: d.board, Root: props.root, Key: e.GetKey(), Value: e.GetValue()},
			Only:    []string{"key", "value", "author"}, Lines: []string{"value"}, Yes: kit.T("Write"),
			Labels: map[string]string{"key": kit.T("Name"), "value": kit.T("Value"), "author": kit.T("Written by")},
			Hints: map[string]string{
				"key":    kit.T("Other workers look up the value by this name. If the name already exists, its value is replaced."),
				"value":  kit.T("JSON, such as 3 or {\"files\": 2}. Anything else is kept as text."),
				"author": kit.T("Leave it empty to use this window's profile."),
			},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				answer, err := d.client().Post(ctx, m.(*kanbanv1.PostRequest))
				if err == nil {
					board.Reload()
				}
				return d.told(answer.GetMessage(), err)
			},
		})
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Blackboard"), Actions: []kit.Action{
		{Label: kit.T("Write on the blackboard"), Key: "p", Do: func() { write(nil) }},
	}}, kit.Load(board, func(r *kanbanv1.BlackboardResponse) element.Node {
		return kit.Table(kit.TableProps[*kanbanv1.BlackboardEntry]{
			Label: kit.T("Blackboard"), Items: r.GetEntries(), Key: (*kanbanv1.BlackboardEntry).GetKey,
			Empty: kit.T("This swarm's blackboard is empty."),
			Columns: []kit.Column[*kanbanv1.BlackboardEntry]{
				{Title: kit.T("Name"), Width: style.Fr(1), Text: (*kanbanv1.BlackboardEntry).GetKey},
				{Title: kit.T("Value"), Width: style.Fr(2), Text: func(e *kanbanv1.BlackboardEntry) string { return flat(e.GetValue()) }},
				{Title: kit.T("By"), Width: 10, Quiet: true, Text: (*kanbanv1.BlackboardEntry).GetAuthor},
			},
			OnOpen: func(e *kanbanv1.BlackboardEntry) {
				d.env.Show(e.GetKey(), component.Col(component.Props{Gap: 1}, kit.Quiet(by(e.GetAuthor())), code(e.GetValue())))
			},
			Actions: func(e *kanbanv1.BlackboardEntry) []kit.Action {
				// The board keeps the swarm's layout on the blackboard itself.
				return []kit.Action{{Label: kit.T("Change the value"), Key: "e", Hidden: e.GetKey() == "topology", Do: func() { write(e) }}}
			},
		})
	}))
})

// swarmProps are the props of swarmPage.
type swarmProps struct {
	desk desk
	who  []kit.Choice
	done func(root string) // Called with the new swarm's root task
}

// swarmPage puts a new swarm together: its goal, who checks and combines the work, and the workers with their tasks.
var swarmPage = component.New(func(c *state.Ctx, props swarmProps) element.Node {
	d := props.desk
	plan, setPlan := state.UseState(c, &kanbanv1.SwarmRequest{Board: d.board})
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	change := func(fn func(*kanbanv1.SwarmRequest)) {
		next := proto.Clone(plan).(*kanbanv1.SwarmRequest)
		fn(next)
		setPlan(next)
	}
	aim := func() {
		d.env.Ask(kit.T("Swarm goal"), kit.FormProps{
			Message: plan, Hide: []string{"board", "workers"}, Lines: []string{"goal"}, Yes: kit.T("Save"),
			Labels: map[string]string{"created_by": kit.T("Created by")},
			Hints: map[string]string{
				"verifier":    kit.T("The profile that checks the workers' results."),
				"synthesizer": kit.T("The profile that combines the results."),
				"workspace":   kit.T("Where all workers run: scratch, worktree, worktree:PATH, dir or dir:PATH. Leave it empty to use the board's default."),
			},
			Choices: map[string][]kit.Choice{"verifier": props.who, "synthesizer": props.who, "effort": efforts()},
			OnSubmit: func(_ context.Context, m proto.Message) error {
				workers := plan.GetWorkers()
				next := m.(*kanbanv1.SwarmRequest)
				next.Workers, next.RequestId = workers, ""
				setPlan(next)
				return nil
			},
		})
	}
	// member asks for a worker in the swarm. If place is -1, it adds a new worker.
	member := func(place int) {
		worker, title := &kanbanv1.SwarmWorker{}, kit.T("Add a worker")
		if place >= 0 {
			worker, title = plan.GetWorkers()[place], kit.T("Edit the worker")
		}
		d.env.Ask(title, kit.FormProps{
			Message: worker, Yes: kit.T("Save"), Lines: []string{"body"},
			// This profile does the work, so the user has to choose it.
			Profile: true, Labels: map[string]string{
				"profile": kit.T("Worker"), "title": kit.T("Task"), "body": kit.T("Details"), "max_runtime_seconds": kit.T("Time limit, in seconds"),
			},
			Hints: map[string]string{
				"title": kit.T("This worker's task."), "body": kit.T("Leave it empty to use the same text as the task."),
				"max_runtime_seconds": kit.T("Leave it empty for no limit."),
			},
			Choices: map[string][]kit.Choice{"profile": props.who},
			OnSubmit: func(_ context.Context, m proto.Message) error {
				change(func(r *kanbanv1.SwarmRequest) {
					if place >= 0 {
						r.Workers[place] = m.(*kanbanv1.SwarmWorker)
					} else {
						r.Workers = append(r.Workers, m.(*kanbanv1.SwarmWorker))
					}
				})
				return nil
			},
		})
	}
	start := kit.Action{Label: kit.T("Start the swarm"), Key: "s", Primary: plan.GetGoal() != "" && len(plan.GetWorkers()) > 0, Disabled: busy, Do: func() {
		setBusy(true)
		setFailed("")
		request := proto.Clone(plan).(*kanbanv1.SwarmRequest)
		request.RequestId = uuid.NewString()
		go func() {
			answer, err := d.client().Swarm(d.env.Life(), request)
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			_ = d.told(answer.GetMessage(), nil)
			props.done(answer.GetRoot())
		}()
	}}
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Creating the swarm's tasks")}})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	}
	type row struct {
		place  int
		worker *kanbanv1.SwarmWorker
	}
	rows := make([]row, len(plan.GetWorkers()))
	for i, w := range plan.GetWorkers() {
		rows[i] = row{i, w}
	}
	missing := kit.T("Not set")
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Goal and roles"), Key: "g", Primary: plan.GetGoal() == "", Do: aim},
		{Label: kit.T("Add a worker"), Key: "a", Primary: plan.GetGoal() != "" && len(plan.GetWorkers()) == 0, Do: func() { member(-1) }},
		start,
	}}, status, kit.Facts(
		kit.Fact{Label: kit.T("Goal"), Value: kit.Or(plan.GetGoal(), missing)},
		kit.Fact{Label: kit.T("Title"), Value: plan.GetTitle()},
		kit.Fact{Label: kit.T("Verifier"), Value: kit.Or(plan.GetVerifier(), missing)},
		kit.Fact{Label: kit.T("Synthesizer"), Value: kit.Or(plan.GetSynthesizer(), missing)},
		kit.Fact{Label: kit.T("Workspace"), Value: strings.TrimSpace(plan.GetWorkspace() + " " + plan.GetBranch())},
		kit.Fact{Label: kit.T("Project"), Value: plan.GetProject()},
		kit.Fact{Label: kit.T("Tenant"), Value: plan.GetTenant()},
		kit.Fact{Label: kit.T("Priority"), Value: count(int(plan.GetPriority()))},
		kit.Fact{Label: kit.T("Effort"), Value: plan.GetEffort()},
	), kit.Table(kit.TableProps[row]{
		Label: kit.T("Swarm workers"), Items: rows, Key: func(r row) string { return strconv.Itoa(r.place) },
		Empty: kit.T("A swarm needs at least one worker."), NoSort: true,
		Columns: []kit.Column[row]{
			{Title: kit.T("Worker"), Width: 16, Text: func(r row) string { return r.worker.GetProfile() }},
			{Title: kit.T("Task"), Width: style.Fr(1), Text: func(r row) string { return r.worker.GetTitle() }},
			{Title: kit.T("Skills"), Width: style.Fr(1), Quiet: true, Text: func(r row) string { return strings.Join(r.worker.GetSkills(), ", ") }},
			{Title: kit.T("Priority"), Width: 9, Align: style.End, Text: func(r row) string { return count(int(r.worker.GetPriority())) }},
		},
		OnOpen: func(r row) { member(r.place) },
		Actions: func(r row) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Edit the worker"), Key: "e", Do: func() { member(r.place) }},
				{Label: kit.T("Remove the worker"), Key: "d", Tone: style.Danger, Do: func() {
					change(func(q *kanbanv1.SwarmRequest) { q.Workers = slices.Delete(q.Workers, r.place, r.place+1) })
				}},
			}
		},
	}))
})
