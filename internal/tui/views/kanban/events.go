package kanban

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// eventsProps are the props of eventsTab.
type eventsProps struct {
	desk  desk
	start *kanbanv1.WatchEventsRequest // Events to show at first. Nil means all events.
	alone bool                         // Shows a single task and leaves its name out of the rows
}

// feed is everything a follower has received so far, with the newest event first.
type feed struct {
	Open   bool // The follower has started
	Gap    bool // Earlier events were missed
	Events []*kanbanv1.Event
}

// eventsMost is how many events the list keeps.
const eventsMost = 1000

// eventsPage is how many older events are read at a time.
const eventsPage = 200

// useFeed follows the board events that match a request. When events were missed, it drops everything before the gap, because those events
// may belong to a board that has been replaced.
func useFeed(c *state.Ctx, d desk, request *kanbanv1.WatchEventsRequest) kit.Query[feed] {
	return kit.UseStream(c, func(ctx context.Context, emit func(feed)) error {
		now := feed{Open: true}
		emit(now)
		ask := proto.Clone(request).(*kanbanv1.WatchEventsRequest)
		ask.Board, ask.Recent = d.board, ask.GetAfter() == 0
		f := d.env.Client.FollowBoardEvents(ctx, ask, func(e *kanbanv1.Event) {
			events := append([]*kanbanv1.Event{e}, now.Events...)
			now.Events = events[:min(len(events), eventsMost)]
			emit(now)
		}, func() {
			now = feed{Open: true, Gap: true}
			emit(now)
		}, icebath.FollowOptions{})
		err := f.Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, d.board, kit.JSON(request))
}

// eventsTab lists the events for a board or a task as they happen, newest first.
var eventsTab = component.New(func(c *state.Ctx, props eventsProps) element.Node {
	d := props.desk
	start := props.start
	if start == nil {
		start = &kanbanv1.WatchEventsRequest{}
	}
	request, setRequest := state.UseState(c, start)
	older, setOlder := state.UseState(c, []*kanbanv1.Event(nil))
	from, setFrom := state.UseState(c, int64(0)) // How far back the older events were read, or 0 before the first page
	live := useFeed(c, d, request)
	kinds := kit.UseQuery(c, func(ctx context.Context) (*kanbanv1.EventKindsResponse, error) {
		return d.client().EventKinds(ctx, &kanbanv1.EventKindsRequest{})
	})
	known := map[string]*kanbanv1.EventKind{}
	for _, k := range kinds.Value.GetKinds() {
		known[k.GetKind()] = k
	}
	title := func(kind string) string { return kit.Or(known[kind].GetTitle(), kit.Humanize(kind)) }

	gap := live.Value.Gap
	state.UseEffect(c, func() state.Cleanup {
		if gap {
			setOlder(nil)
			setFrom(0)
		}
		return nil
	}, state.On(gap))
	events := slices.Concat(live.Value.Events, older)
	oldest := from
	if oldest == 0 && len(events) > 0 {
		oldest = events[len(events)-1].GetId()
	}
	more := kit.Action{Label: kit.T("Older events"), Key: "p", Disabled: oldest <= 2, Run: func(ctx context.Context) error {
		// The server reads forward from a cursor, so the page before the oldest event starts one page of events earlier. Events that match
		// a filter can be far apart, so the search continues further back until it finds some.
		before := oldest
		for before > 2 {
			after := max(before-1-eventsPage, 1)
			r, err := d.client().Events(ctx, &kanbanv1.EventsRequest{
				Board: d.board, Task: request.GetTask(), Assignee: request.GetAssignee(), Tenant: request.GetTenant(),
				Kinds: request.GetKinds(), After: after, Limit: eventsPage,
			})
			if err != nil {
				return err
			}
			if r.GetMissed() {
				d.env.Notify(style.Warning, kit.T("Older events"), kit.T("The board has deleted all earlier events."))
				setFrom(1)
				return nil
			}
			var page []*kanbanv1.Event
			for _, e := range r.GetEvents() {
				if e.GetId() < before {
					page = append(page, e)
				}
			}
			before = after + 1
			if len(page) > 0 {
				slices.Reverse(page)
				setOlder(append(slices.Clone(older), page...))
				setFrom(before)
				return nil
			}
		}
		setFrom(1)
		d.env.Notify(style.Neutral, kit.T("Older events"), kit.T("There are no older events."))
		return nil
	}}
	narrow := kit.Action{Label: kit.T("Filter"), Key: "f", Do: func() {
		d.env.Dialog(kit.Dialog{Title: kit.T("Filter"), Width: 84, Body: func(shut func()) element.Node {
			return eventsFilter(eventsFilterProps{request: request, kinds: kinds.Value.GetKinds(), alone: props.alone, shut: shut,
				set: func(next *kanbanv1.WatchEventsRequest) {
					setOlder(nil)
					setFrom(0)
					setRequest(next)
				}})
		}})
	}}
	all := kit.Action{Label: kit.T("Show all events"), Key: "l", Do: func() {
		setOlder(nil)
		setFrom(0)
		next := &kanbanv1.WatchEventsRequest{}
		if props.alone {
			next.Task = request.GetTask()
		}
		setRequest(next)
	}, Hidden: request.GetAssignee()+request.GetTenant() == "" && len(request.GetKinds()) == 0 && request.GetAfter() == 0 &&
		(props.alone || request.GetTask() == "")}
	meaning := kit.Action{Label: kit.T("Explain the events"), Key: "k", Do: func() {
		facts := make([]kit.Fact, len(kinds.Value.GetKinds()))
		for i, k := range kinds.Value.GetKinds() {
			facts[i] = kit.Fact{Label: k.GetTitle(), Value: k.GetAbout()}
		}
		d.env.Show(kit.T("Event kinds"), kit.Facts(facts...))
	}}
	show := func(e *kanbanv1.Event) {
		var payload element.Node
		if e.GetPayload() != "" && e.GetPayload() != "{}" && e.GetPayload() != "null" {
			payload = kit.Section(kit.T("Facts"), code(e.GetPayload()))
		}
		d.env.Show(title(e.GetKind()), component.Col(component.Props{Gap: 1},
			kit.Quiet(known[e.GetKind()].GetAbout()),
			kit.Facts(
				kit.Fact{Label: kit.T("Task"), Value: kit.Or(e.GetTitle(), e.GetTask())},
				kit.Fact{Label: kit.T("When"), Value: when(e.GetAt())},
				kit.Fact{Label: kit.T("Assignee"), Value: e.GetAssignee()},
				kit.Fact{Label: kit.T("Attempt"), Value: count(int(e.GetRun()))},
				kit.Fact{Label: kit.T("Number"), Value: strconv.FormatInt(e.GetId(), 10)},
			), payload))
	}
	columns := []kit.Column[*kanbanv1.Event]{
		{Title: kit.T("When"), Width: 17, Quiet: true, Text: func(e *kanbanv1.Event) string { return kit.Short(at(e.GetAt())) }},
		{Title: kit.T("Event"), Width: 22, Text: func(e *kanbanv1.Event) string { return title(e.GetKind()) }},
	}
	if !props.alone {
		columns = append(columns, kit.Column[*kanbanv1.Event]{Title: kit.T("Task"), Width: style.Fr(1),
			Text: func(e *kanbanv1.Event) string { return kit.Or(e.GetTitle(), e.GetTask()) }})
	}
	columns = append(columns, kit.Column[*kanbanv1.Event]{Title: kit.T("Facts"), Width: style.Fr(1), Quiet: true,
		Text: func(e *kanbanv1.Event) string { return flat(e.GetPayload()) }})
	var missed element.Node
	if gap {
		missed = kit.Banner(style.Warning, kit.T("Earlier events are gone because the board deleted them or was replaced. The rest of the view was reloaded."))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{narrow, all, more, meaning}}, missed,
		kit.Load(live, func(feed) element.Node {
			return kit.Table(kit.TableProps[*kanbanv1.Event]{
				Label: kit.T("Events"), Items: events, Key: func(e *kanbanv1.Event) string { return strconv.FormatInt(e.GetId(), 10) },
				Empty: kit.T("Nothing has happened here yet. Events show up as they happen."), Columns: columns, OnOpen: show, NoSort: true,
				Actions: func(e *kanbanv1.Event) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Open the task"), Key: "t", Hidden: props.alone || e.GetKind() == "deleted",
							Do: func() { d.open(e.GetTask(), e.GetTitle()) }},
						{Label: kit.T("Open the attempt"), Key: "i", Hidden: e.GetRun() == 0, Do: func() { d.openRun(e.GetRun()) }},
					}
				},
			})
		}))
})

// eventsFilterProps are the props of eventsFilter.
type eventsFilterProps struct {
	request *kanbanv1.WatchEventsRequest
	kinds   []*kanbanv1.EventKind
	alone   bool
	shut    func()
	set     func(*kanbanv1.WatchEventsRequest)
}

// eventsFilter asks which events to show.
var eventsFilter = component.New(func(c *state.Ctx, props eventsFilterProps) element.Node {
	r := props.request
	kinds := state.UseBinding(c, state.Default(r.GetKinds()))
	task := state.UseBinding(c, state.Default(r.GetTask()))
	who := state.UseBinding(c, state.Default(r.GetAssignee()))
	tenant := state.UseBinding(c, state.Default(r.GetTenant()))
	options := make([]component.Choice[string], len(props.kinds))
	for i, k := range props.kinds {
		options[i] = component.Choice[string]{
			Item: component.Item{ID: k.GetKind(), Label: k.GetTitle(), Description: k.GetAbout()}, Value: k.GetKind(),
		}
	}
	fields := []element.Node{component.MultiSelect(component.MultiSelectProps[string]{
		Field: component.Field[[]string]{
			Props: component.Props{Label: kit.T("Kinds"), Style: style.Style{MaxHeight: 9}},
			Hint:  kit.T("Leave it empty to show all kinds of events."), Value: kinds,
		},
		Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: true}},
	})}
	if !props.alone {
		fields = append(fields,
			textField(kit.T("Task"), kit.T("A task ID. Leave it empty to show all tasks."), "", task),
			textField(kit.T("Assignee"), kit.T("Only this profile's tasks."), "", who),
			textField(kit.T("Tenant"), kit.T("Only this tenant's tasks."), "", tenant))
	}
	return sheet(sheetProps{fields: fields, yes: kit.T("Show"), shut: props.shut, send: func(context.Context) error {
		props.set(&kanbanv1.WatchEventsRequest{Task: strings.TrimSpace(task.Get()), Assignee: strings.TrimSpace(who.Get()),
			Tenant: strings.TrimSpace(tenant.Get()), Kinds: kinds.Get()})
		return nil
	}})
})
