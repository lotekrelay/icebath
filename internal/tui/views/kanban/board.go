package kanban

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// laneWide is a lane's minimum width in cells. A board shows as many lanes as fit at this width.
const laneWide = 23

// boardProps are the props of boardTab.
type boardProps struct {
	desk   desk
	filter *kanbanv1.TasksRequest // Tasks to show at first. Nil means all tasks.
}

// spot is the user's position on the board.
type spot struct {
	Lane string            // Current lane. When a task is selected, the board follows it to its lane.
	Task string            // Selected task
	Kept map[string]string // Task that was last selected in each lane
}

// at returns the spot for a task in a lane.
func (s spot) at(lane, task string) spot {
	kept := maps.Clone(s.Kept)
	if kept == nil {
		kept = map[string]string{}
	}
	kept[lane] = task
	return spot{Lane: lane, Task: task, Kept: kept}
}

// boardTab is the board: its lanes side by side, each with its tasks.
var boardTab = component.New(func(c *state.Ctx, props boardProps) element.Node {
	d := props.desk
	start := props.filter
	if start == nil {
		start = &kanbanv1.TasksRequest{}
	}
	filter, setFilter := state.UseState(c, start)
	here := state.UseBinding(c, state.Default(spot{}))
	marked := state.UseBinding(c, state.Default(map[string]bool{}))
	grab, setGrab := state.UseState(c, 0)
	happened := usePulse(c, d)
	tasks := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.TasksResponse, error) {
		request := proto.Clone(filter).(*kanbanv1.TasksRequest)
		request.Board = d.board
		return d.client().Tasks(ctx, request)
	}, d.board, happened, kit.JSON(filter))

	r := tasks.Value
	lanes := make([]string, len(r.GetColumns()))
	rows := map[string][]*kanbanv1.Row{}
	for i, col := range r.GetColumns() {
		lanes[i] = col.GetKey()
	}
	for _, t := range r.GetTasks() {
		rows[t.GetStatus()] = append(rows[t.GetStatus()], t)
	}
	lane, current := locate(here.Get(), lanes, rows)

	// enter moves to a lane and selects the task that was last selected there.
	enter := func(to string) {
		task := here.Get().Kept[to]
		if !slices.ContainsFunc(rows[to], func(t *kanbanv1.Row) bool { return t.GetId() == task }) {
			task = ""
			if len(rows[to]) > 0 {
				task = rows[to][0].GetId()
			}
		}
		here.Update(func(s spot) spot { return s.at(to, task) })
		setGrab(grab + 1)
	}
	side := func(by int) func() {
		return func() {
			if i := slices.Index(lanes, lane) + by; i >= 0 && i < len(lanes) {
				enter(lanes[i])
			} else {
				setGrab(grab + 1)
			}
		}
	}
	// along moves to the task above or below when the lane's list does not have the focus, for example after a dialog.
	along := func(by int) func() {
		return func() {
			if current != nil {
				i := slices.Index(rows[lane], current) + by
				if i >= 0 && i < len(rows[lane]) {
					here.Update(func(s spot) spot { return s.at(lane, rows[lane][i].GetId()) })
				}
			}
			setGrab(grab + 1)
		}
	}
	chosen := make([]string, 0, len(marked.Get()))
	for _, t := range r.GetTasks() {
		if marked.Get()[t.GetId()] {
			chosen = append(chosen, t.GetId())
		}
	}
	mark := func() {
		if current == nil {
			return
		}
		marked.Update(func(now map[string]bool) map[string]bool {
			next := maps.Clone(now)
			if next[current.GetId()] = !next[current.GetId()]; !next[current.GetId()] {
				delete(next, current.GetId())
			}
			return next
		})
	}

	create := kit.Action{Label: kit.T("New task"), Key: "a", Primary: true, Do: func() { d.create(draft{}) }}
	narrow := kit.Action{Label: kit.T("Filter"), Key: "f", Do: func() { d.filter(filter, r.GetProjects(), setFilter) }}
	every := kit.Action{Label: kit.T("Show all tasks"), Key: "l", Hidden: !narrowed(filter), Do: func() {
		setFilter(&kanbanv1.TasksRequest{Archived: filter.GetArchived(), Sort: filter.GetSort()})
	}}
	archive := kit.Action{Label: kit.T("Show the archive"), Key: "v", Do: func() {
		next := proto.Clone(filter).(*kanbanv1.TasksRequest)
		next.Archived = !next.GetArchived()
		setFilter(next)
	}}
	if filter.GetArchived() {
		archive.Label = kit.T("Hide the archive")
	}
	bulk := kit.Action{Label: kit.N(len(chosen), "Change %d marked task", "Change %d marked tasks", len(chosen)), Key: "w",
		Hidden: len(chosen) == 0, Do: func() {
			d.bulk(chosen, lanes, func() { marked.Set(map[string]bool{}) })
		}}
	reload := kit.Action{Label: kit.T("Reload"), Key: "r", Do: tasks.Reload}
	kit.UseActions(c, kit.T("This board"), create, narrow, every, archive, bulk, reload,
		kit.Action{Label: kit.T("Go to the lane on the left"), Key: "left", Do: side(-1)},
		kit.Action{Label: kit.T("Go to the lane on the right"), Key: "right", Do: side(1)},
		kit.Action{Label: kit.T("Go to the task above"), Key: "up", Do: along(-1)},
		kit.Action{Label: kit.T("Go to the task below"), Key: "down", Do: along(1)})

	var onTask []kit.Action
	if current != nil {
		open := kit.Action{Label: kit.T("Open"), Key: "enter", Do: func() { d.openRow(current) }}
		label := kit.T("Mark")
		if marked.Get()[current.GetId()] {
			label = kit.T("Unmark")
		}
		onTask = append([]kit.Action{open}, d.taskActions(current, false, nil)...)
		kit.UseActions(c, kit.T("This task"), append(slices.Clone(onTask),
			kit.Action{Label: kit.T("Move to the next lane"), Key: ">", Do: func() { d.step(current, lanes, 1) }},
			kit.Action{Label: kit.T("Move to the previous lane"), Key: "<", Do: func() { d.step(current, lanes, -1) }},
			kit.Action{Label: label, Key: "x", Do: mark})...)
	} else {
		kit.UseActions(c, kit.T("This task"))
	}

	return component.Col(component.Props{Style: kit.Fill},
		kit.Buttons(create, narrow, every, archive, bulk),
		holdups(r),
		component.Col(component.Props{Key: "lanes", Style: kit.Fill}, kit.Load(tasks, func(r *kanbanv1.TasksResponse) element.Node {
			return lanesView(lanesProps{
				desk: d, lanes: r.GetColumns(), rows: rows, lane: lane, current: current, marked: marked.Get(), grab: grab,
				enter: enter, choose: func(lane, task string) { here.Update(func(s spot) spot { return s.at(lane, task) }) },
				drop: func(id, lane string) {
					for _, t := range r.GetTasks() {
						if t.GetId() == id {
							d.drop(t, lane)
						}
					}
				},
			})
		})),
		component.Col(component.Props{Key: "task", FlexShrink: style.Off}, kit.Buttons(onTask...)),
	)
})

// locate returns the current lane and its selected task. When the selected task moves to another lane, the board follows it. If nothing
// has been selected yet, the current lane is the first lane that has tasks.
func locate(s spot, lanes []string, rows map[string][]*kanbanv1.Row) (string, *kanbanv1.Row) {
	if s.Task != "" {
		for lane, tasks := range rows {
			for _, t := range tasks {
				if t.GetId() == s.Task {
					return lane, t
				}
			}
		}
	}
	lane := s.Lane
	if !slices.Contains(lanes, lane) {
		lane = ""
		for _, l := range lanes {
			if len(rows[l]) > 0 {
				lane = l
				break
			}
		}
		if lane == "" && len(lanes) > 0 {
			lane = lanes[0]
		}
	}
	if len(rows[lane]) > 0 {
		return lane, rows[lane][0]
	}
	return lane, nil
}

// narrowed reports whether a filter leaves tasks out.
func narrowed(f *kanbanv1.TasksRequest) bool {
	return f.GetAssignee()+f.GetTenant()+f.GetStatus()+f.GetSession()+f.GetProject() != "" || f.GetMine()
}

// filter asks which tasks the board shows and in which order.
func (d desk) filter(now *kanbanv1.TasksRequest, projects []*kanbanv1.Project, set func(*kanbanv1.TasksRequest)) {
	d.withWho(kit.T("Filter"), func(who []kit.Choice) {
		statuses := make([]kit.Choice, len(laneKeys))
		for i, key := range laneKeys {
			statuses[i] = kit.Choice{Value: key, Label: laneName(key)}
		}
		d.env.Ask(kit.T("Filter"), kit.FormProps{
			Message: now, Hide: []string{"board"}, Yes: kit.T("Show"),
			Labels: map[string]string{
				"archived": kit.T("Include archived tasks"), "status": kit.T("Lane"), "session": kit.T("Created in session"),
				"sort": kit.T("Order"), "mine": kit.T("Only this profile's tasks"),
			},
			Choices: map[string][]kit.Choice{
				"assignee": who, "status": statuses,
				"project": append([]kit.Choice{{Value: "none", Label: kit.T("Tasks without a project")}}, projectChoices(projects)...),
				"sort": {
					{Value: "priority-desc", Label: kit.T("Highest priority first")}, {Value: "priority", Label: kit.T("Lowest priority first")},
					{Value: "created-desc", Label: kit.T("Newest first")}, {Value: "created", Label: kit.T("Oldest first")},
					{Value: "updated", Label: kit.T("By last change")}, {Value: "title", Label: kit.T("By title")},
					{Value: "assignee", Label: kit.T("By assignee")}, {Value: "status", Label: kit.T("By lane")},
					{Value: "completed-desc", Label: kit.T("Last completed first")},
				},
			},
			OnSubmit: func(_ context.Context, m proto.Message) error {
				set(m.(*kanbanv1.TasksRequest))
				return nil
			},
		})
	})
}

// projectChoices returns projects as options.
func projectChoices(projects []*kanbanv1.Project) []kit.Choice {
	all := make([]kit.Choice, len(projects))
	for i, p := range projects {
		all[i] = kit.Choice{Value: p.GetId(), Label: p.GetName(), About: p.GetSlug()}
	}
	return all
}

// holdups shows why ready tasks do not start, as far as the server knows.
func holdups(r *kanbanv1.TasksResponse) element.Node {
	said := r.GetStuck()
	if said == "" && slices.ContainsFunc(r.GetColumns(), func(l *kanbanv1.Column) bool { return l.GetKey() == "ready" && l.GetCount() > 0 }) {
		said = strings.Join(r.GetWaits(), " ")
	}
	if said == "" {
		return nil
	}
	return component.Box(component.Props{MaxHeight: 2, FlexShrink: style.Off, Overflow: style.OverflowHidden, Tooltip: said},
		kit.Banner(style.Warning, said))
}

// lanesProps are the props of lanesView.
type lanesProps struct {
	desk    desk
	lanes   []*kanbanv1.Column
	rows    map[string][]*kanbanv1.Row
	lane    string        // Current lane
	current *kanbanv1.Row // Selected task, or nil
	marked  map[string]bool
	grab    int                     // Counts up when the current lane should take the focus
	enter   func(lane string)       // Moves to a lane
	choose  func(lane, task string) // Selects a task
	drop    func(task, lane string) // Moves a dragged task to a lane
}

// lanesView shows as many lanes as fit, including the current lane. If some lanes do not fit, a line above the lanes lists them.
var lanesView = component.New(func(c *state.Ctx, props lanesProps) element.Node {
	from := state.UseRef(c, 0)
	return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
		fit := min(max((size.W+1)/(laneWide+1), 1), len(props.lanes))
		at := max(slices.IndexFunc(props.lanes, func(l *kanbanv1.Column) bool { return l.GetKey() == props.lane }), 0)
		start := min(max(from.Current, at-fit+1), at, len(props.lanes)-fit)
		from.Current = start
		shown := make([]element.Node, 0, fit)
		for _, l := range props.lanes[start : start+fit] {
			shown = append(shown, laneView(laneProps{lanesProps: props, column: l}).Key(l.GetKey()))
		}
		var all element.Node
		if fit < len(props.lanes) {
			all = strip(stripProps{before: props.lanes[:start], after: props.lanes[start+fit:], enter: props.enter})
		}
		return component.Col(component.Props{Style: kit.Fill}, all,
			component.Row(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1, AlignItems: style.Stretch})}, shown...),
		)
	})
})

// stripProps are the props of strip.
type stripProps struct {
	before, after []*kanbanv1.Column // The lanes to the left and to the right of the visible lanes
	enter         func(lane string)
}

// strip is a line that lists the hidden lanes with their task counts, each on the side where the lane is.
var strip = component.New(func(c *state.Ctx, props stripProps) element.Node {
	theme := state.Use(c, app.Theme)
	arrow := func(sign string, on bool) element.Node {
		if !on {
			return nil
		}
		return component.Text(sign, style.Style{Ink: style.Ink{FG: theme.Primary}, FlexShrink: style.Off})
	}
	side := func(lanes []*kanbanv1.Column) element.Node {
		return element.Each(lanes, (*kanbanv1.Column).GetKey, func(_ int, l *kanbanv1.Column) element.Node {
			ink := style.Ink{FG: theme.FGSecondary}
			if l.GetCount() > 0 {
				ink.FG = theme.FG
			}
			return component.Box(component.Props{FlexShrink: style.Off, Listeners: kit.OnClick(func() { props.enter(l.GetKey()) })},
				component.Text(l.GetLabel()+" "+strconv.Itoa(int(l.GetCount())), style.Style{Ink: ink}))
		})
	}
	return component.Row(component.Props{Gap: 1, Height: 1, FlexShrink: style.Off, Overflow: style.OverflowHidden},
		arrow("◂", len(props.before) > 0), side(props.before), component.Spacer(), side(props.after), arrow("▸", len(props.after) > 0))
})

// laneProps are the props of laneView.
type laneProps struct {
	lanesProps
	column *kanbanv1.Column
}

// laneView is one lane: its name and a scrolling list of its tasks. A task can be dragged from one lane to another.
var laneView = component.New(func(c *state.Ctx, props laneProps) element.Node {
	theme := state.Use(c, app.Theme)
	key, tasks := props.column.GetKey(), props.rows[props.column.GetKey()]
	current := key == props.lane
	list := state.UseRef(c, component.ListHandle{})
	state.UseLayoutEffect(c, func() state.Cleanup {
		if current && props.grab > 0 {
			list.Current.Focus()
		}
		return nil
	}, state.On(props.grab, current))
	selected := ""
	if current && props.current != nil {
		selected = props.current.GetId()
	}
	ink := style.Ink{FG: theme.FGSecondary, Attrs: style.Bold}
	if current {
		ink.FG = theme.Primary
	}
	var empty element.Node
	if len(tasks) == 0 {
		empty = component.Box(component.Props{Position: style.PositionAbsolute, Top: 2, Left: 1}, kit.Quiet(kit.T("No tasks.")))
	}
	return component.Col(component.Props{
		Style: style.Merge(kit.Fill, style.Style{Position: style.PositionRelative, When: style.When{
			style.DropTarget: {Surface: style.Surface{Material: style.Tint, Tone: style.Primary}},
		}}),
		Listeners: event.Listeners{Handlers: event.Handlers{
			OnDragOver: func(ev *event.DragEvent) {
				if _, ok := ev.Data.(dragged); ok {
					ev.PreventDefault()
				}
			},
			OnDrop: func(ev *event.DragEvent) {
				if t, ok := ev.Data.(dragged); ok {
					props.drop(string(t), key)
				}
			},
		}},
	},
		component.Row(component.Props{Gap: 1, Padding: style.XY(1, 0), FlexShrink: style.Off},
			component.Text(props.column.GetLabel(), style.Style{Ink: ink, TextWrap: style.WrapTruncate}),
			kit.Quiet(strconv.Itoa(int(props.column.GetCount())))),
		component.Divider(component.Props{Style: style.Style{FlexShrink: style.Off, Border: style.Border{Color: ink.FG}}}),
		component.List(component.ListProps[*kanbanv1.Row]{
			Collection: component.Collection[*kanbanv1.Row]{
				Props: component.Props{Label: props.column.GetLabel(), AutoFocus: current, Style: kit.Fill},
				Ref:   list, Items: tasks, ItemKey: (*kanbanv1.Row).GetId, ItemText: (*kanbanv1.Row).GetTitle,
				Selected:   state.Bind(selected, func(id string) { props.choose(key, id) }),
				OnActivate: func(e component.Entry[*kanbanv1.Row]) { props.desk.openRow(e.Item) },
			},
			RowHeight: func(*kanbanv1.Row, int) int { return 4 },
			Render: func(e component.Entry[*kanbanv1.Row]) element.Node {
				return card(cardProps{task: e.Item, marked: props.marked[e.Item.GetId()]})
			},
		}),
		empty,
	)
})

// dragged is a task ID that is being dragged to another lane.
type dragged string

// cardProps are the props of card.
type cardProps struct {
	task   *kanbanv1.Row
	marked bool
}

// card is a task on the board: its title, with its status marks and its assignee below.
var card = component.New(func(c *state.Ctx, props cardProps) element.Node {
	theme := state.Use(c, app.Theme)
	t := props.task
	title := t.GetTitle()
	ink := style.Ink{FG: theme.FGHighlight}
	if props.marked {
		title, ink = "✓ "+title, style.Ink{FG: theme.Secondary, Attrs: style.Bold}
	}
	var facts []element.Node
	add := func(said string, tone style.Tone) {
		if said != "" {
			facts = append(facts, component.Box(component.Props{FlexShrink: style.Off}, kit.Toned(said, tone)))
		}
	}
	if t.GetLive() || t.GetRun() != 0 {
		add("●", style.Success)
	}
	if t.GetFailures() > 0 {
		add("✗"+strconv.Itoa(int(t.GetFailures())), style.Danger)
	}
	if t.GetPriority() != 0 {
		add("P"+strconv.Itoa(int(t.GetPriority())), style.Warning)
	}
	if t.GetParents() > 0 {
		add("↑"+strconv.Itoa(int(t.GetParents())), style.Neutral)
	}
	if t.GetChildren() > 0 {
		add("↓"+strconv.Itoa(int(t.GetChildren())), style.Neutral)
	}
	facts = append(facts, component.Text(kit.Or(t.GetAssignee(), kit.T("nobody")),
		style.Style{Ink: style.Ink{FG: theme.FGSecondary}, TextWrap: style.WrapTruncate}))
	return component.Col(component.Props{Drag: dragged(t.GetId()), Padding: style.Edges{Bottom: 1}},
		component.Box(component.Props{MaxHeight: 3, Overflow: style.OverflowHidden}, component.Text(title, style.Style{Ink: ink})),
		component.Row(component.Props{Gap: 1, Height: 1, Overflow: style.OverflowHidden}, facts...),
	)
})

// bulk changes all marked tasks at once and shows which of them could not be changed.
func (d desk) bulk(ids, lanes []string, done func()) {
	title := kit.N(len(ids), "Change %d task", "Change %d tasks", len(ids))
	d.withWho(title, func(who []kit.Choice) {
		statuses := make([]kit.Choice, 0, len(lanes))
		for _, key := range lanes {
			if key != "archived" {
				statuses = append(statuses, kit.Choice{Value: key, Label: laneName(key)})
			}
		}
		d.env.Ask(title, kit.FormProps{
			Message: &kanbanv1.BulkRequest{Board: d.board, Ids: ids}, Hide: []string{"board", "ids"}, Yes: title,
			Lines: []string{"result", "summary", "metadata"},
			Labels: map[string]string{
				"status": kit.T("Move to"), "archive": kit.T("Archive"), "reclaim": kit.T("Stop their workers"), "metadata": kit.T("Facts"),
			},
			Hints: map[string]string{
				"status":   kit.T("Leave it empty to keep the tasks in their lanes."),
				"archive":  kit.T("Removes the tasks from the board. You can reopen them from the archive."),
				"assignee": kit.T("Leave it empty to keep the current assignees."),
				"reclaim":  kit.T("A running task can only be reassigned after its worker is stopped."),
				"priority": kit.T("Tasks with higher numbers go first. Leave it empty to keep the current priorities."),
				"result":   kit.T("The result to record when the tasks move to Done."),
				"summary":  kit.T("A summary for others to read when the tasks move to Done or Review."),
				"metadata": kit.T("Facts to record when the tasks move to Done, as a JSON object."),
				"model":    kit.T("Enter none to use the profile's model. Leave it empty to keep the current models."),
				"provider": kit.T("The model's provider."),
				"effort":   kit.T("How much the model thinks. Leave it empty to keep the current effort."),
			},
			Choices: map[string][]kit.Choice{"status": statuses, "assignee": append([]kit.Choice{nobody()}, who...), "effort": efforts()},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				answer, err := d.client().Bulk(ctx, m.(*kanbanv1.BulkRequest))
				if err != nil {
					return err
				}
				done()
				failed := slices.ContainsFunc(answer.GetResults(), func(o *kanbanv1.BulkOutcome) bool { return !o.GetOk() })
				if !failed {
					return d.told(answer.GetMessage(), nil)
				}
				facts := make([]kit.Fact, len(answer.GetResults()))
				for i, o := range answer.GetResults() {
					facts[i] = kit.Fact{Label: o.GetId(), Value: kit.T("Changed"), Tone: style.Success}
					if !o.GetOk() {
						facts[i].Value, facts[i].Tone = o.GetError(), style.Danger
					}
				}
				d.env.Show(kit.T("Some tasks were not changed"), component.Col(component.Props{Gap: 1},
					component.Text(answer.GetMessage()), kit.Facts(facts...)))
				return nil
			},
		})
	})
}
