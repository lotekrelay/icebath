package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
)

// The sizes for drawing the board.
const (
	// kanbanLane is the narrowest a column is drawn, in character cells
	kanbanLane = 26
	// kanbanSide is the narrowest the detail pane beside the columns is drawn, in character cells
	kanbanSide = 46
	// kanbanHistory is the number of recent events a task's detail shows
	kanbanHistory = 40
)

// kanbanBoardTab draws the board the view shows as columns of cards, the chosen task in full beside them, and runs every action on
// tasks. A window too narrow for columns lists the tasks under the column each is in.
var kanbanBoardTab = m.Component(func(c *m.Ctx, s kanbanShared) m.Node {
	k := kanbanUse(c, s)
	w, th := k.w, k.th
	handle := m.UseApp(c)
	win := m.UseWindowSize(c)
	measure, room := m.UseMeasure(c)
	filter, setFilter := m.UseState(c, "")
	scroll := m.UseRef(c, map[string]int{})
	shift := m.UseRef(c, 0)
	again, setAgain := m.UseUpdater(c, 0)
	reload := func() { setAgain(func(n int) int { return n + 1 }) }
	showing := s.opened && s.chosen != "" && s.board != ""
	inner := max(0, win.W-4)
	narrow := inner < 3*kanbanLane+2
	// reading says the chosen task is read in full: its detail is open, or the window is narrow, where the list shows the detail on the
	// right arrow.
	reading := s.chosen != "" && s.board != "" && (s.opened || narrow)

	ticks := kanbanCounter(c)
	taskTick, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(uint64)) func() {
		client := app.Client()
		if client == nil || !reading {
			return nil
		}
		bump := func() { each(ticks.Add(1)) }
		return client.FollowBoardEvents(ctx, &kanbanv1.WatchEventsRequest{Board: s.board, Task: s.chosen}, func(*kanbanv1.Event) { bump() },
			bump, icebath.FollowOptions{}).Stop
	}, s.board, s.chosen, reading)
	calm := m.UseDebounce(c, taskTick, 200*time.Millisecond)
	whole := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.TaskResponse, error) {
		if !reading {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Task(ctx, &kanbanv1.TaskRequest{Board: s.board, Id: s.chosen})
	}, []string{"projects"}, s.board, s.chosen, reading, calm, again)
	history := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.EventsResponse, error) {
		if !reading {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Events(ctx, &kanbanv1.EventsRequest{Board: s.board, Task: s.chosen,
			Limit: kanbanHistory})
	}, nil, s.board, s.chosen, reading, calm)
	follows := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.SubscriptionsResponse, error) {
		if !reading {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Subscriptions(ctx, &kanbanv1.SubscriptionsRequest{Board: s.board, Id: s.chosen})
	}, nil, s.board, s.chosen, reading, again)
	homes := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.HomeChannelsResponse, error) {
		if !reading {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).HomeChannels(ctx, &kanbanv1.HomeChannelsRequest{Board: s.board, Id: s.chosen})
	}, []string{"platforms"}, s.board, s.chosen, reading, again)
	if whole.Value.GetTask().GetId() == s.chosen && whole.Value != nil {
		k.whole = whole.Value
	}
	root := k.whole.GetTask().GetRole() == kanbanRoot || k.row(s.chosen).GetRole() == kanbanRoot
	blackboard := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.BlackboardResponse, error) {
		if !reading || !root {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Blackboard(ctx, &kanbanv1.BlackboardRequest{Board: s.board, Root: s.chosen})
	}, nil, s.board, s.chosen, reading, root, calm, again)

	columns := s.tasks.Value.GetColumns()
	needle := strings.ToLower(strings.TrimSpace(filter))
	lanes := make([][]*kanbanv1.Row, len(columns))
	var flat []*kanbanv1.Row
	for n, column := range columns {
		for _, row := range s.tasks.Value.GetTasks() {
			if row.GetStatus() != column.GetKey() || needle != "" && !strings.Contains(strings.ToLower(kanbanFind(row)), needle) {
				continue
			}
			lanes[n] = append(lanes[n], row)
			flat = append(flat, row)
		}
	}
	col, pos := -1, -1
	for n, lane := range lanes {
		for i, row := range lane {
			if row.GetId() == s.chosen {
				col, pos = n, i
			}
		}
	}
	if col < 0 && !showing {
		for n, lane := range lanes {
			if len(lane) > 0 {
				col, pos = n, 0
				break
			}
		}
	}
	var current *kanbanv1.Row
	if col >= 0 {
		current = lanes[col][pos]
	} else if showing {
		current = k.whole.GetTask()
	}
	held := ""
	if col >= 0 {
		held = current.GetId()
	}
	m.UseEffect(c, func() m.Cleanup {
		if held != "" && held != s.chosen {
			s.setChosen(held)
		}
		return nil
	}, held)

	split := !narrow && inner >= kanbanSide+2+2*kanbanLane+1
	paneW := max(kanbanSide, inner*42/100)
	opened := s.opened && (current != nil || showing)
	focusBoard := func() { handle.SetFocus("kanban-board") }
	open := func() {
		if s.opened {
			handle.SetFocus("kanban-detail")
			return
		}
		s.setOpened(true)
	}
	choose := func(n, i int) {
		if n < 0 || n >= len(lanes) || len(lanes[n]) == 0 {
			return
		}
		s.setChosen(lanes[n][max(0, min(i, len(lanes[n])-1))].GetId())
	}

	var acts []kit.Action
	if current != nil {
		acts = k.acts(current, open, reload)
		// An open task's detail shows already, so the key that opens it stays off its buttons and the hints.
		acts[0].Quiet = opened
	}
	refresh := kit.Action{Key: "R", Title: w.T("refresh"), Off: off(!reading, w.T("Open a task first. The board updates automatically.")),
		Run: reload}
	boardActs := append(k.boardActs(s), refresh)
	// The footer shows the task's most used actions, then the board's actions, then the task's other actions.
	lead := min(kanbanPrimary, len(acts))
	every := append(append(append([]kit.Action(nil), acts[:lead]...), boardActs...), acts[lead:]...)
	page := kit.PageProps{
		Title: w.T("Task board"), Tabs: s.tabs, Tab: s.tab, OnTab: s.setTab, Busy: k.run.Busy,
		Note: kanbanBoardNote(k, s),
		Close: func() {
			if s.opened {
				s.setOpened(false)
				focusBoard()
				return
			}
			s.open.Close()
		},
	}

	switch {
	case s.boardsProblem != "" && !s.boardsReady:
		return kit.Page(page, kit.Empty(kit.EmptyProps{Problem: s.boardsProblem}))
	case s.boardsReady && s.board == "":
		page.Actions = []kit.Action{{Key: "n", Title: w.T("new board"), Run: func() { k.newBoard("") }}}
		return kit.Page(page, kit.Empty(kit.EmptyProps{Title: w.T("No board yet"), About: w.T("A board sorts tasks into columns, from triage to done."),
			Action: &kit.Action{Title: w.T("New board"), Run: func() { k.newBoard("") }}}))
	case s.tasks.Value == nil && s.tasks.Problem != "":
		page.Actions = boardActs
		return kit.Page(page, kit.Empty(kit.EmptyProps{Problem: s.tasks.Problem}))
	case s.tasks.Value == nil:
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	case len(s.tasks.Value.GetTasks()) == 0 && !opened:
		page.Actions = boardActs
		empty := kit.EmptyProps{Title: w.T("No tasks on %s yet", cmp.Or(s.tasks.Value.GetName(), s.board)),
			About:  w.T("A task is work for an agent profile. Write what needs doing, and a worker starts on it once it is ready."),
			Action: &kit.Action{Title: w.T("New task"), Run: func() { k.create(&kanbanv1.SaveRequest{}) }}}
		if s.filters.narrow() {
			empty = kit.EmptyProps{Title: w.T("No task matches what the board shows"), About: w.T("The board leaves out the tasks the filters do not keep."),
				Action: &kit.Action{Title: w.T("Show every task"), Run: func() { s.setFilters(kanbanFilters{archived: s.filters.archived}) }}}
		}
		return kit.Page(page, kit.Empty(empty))
	}

	// detail draws a task in full from what the view read about the chosen one.
	detail := func(row *kanbanv1.Row) []m.Node {
		return k.detail(kanbanPane{row: row, whole: k.whole, problem: whole.Problem, history: history.Value.GetEvents(),
			follows: follows.Value.GetSubscriptions(), homes: homes.Value.GetChannels(), entries: blackboard.Value.GetEntries(), reload: reload})
	}
	var pane m.Node
	if opened {
		var parts []m.Node
		if current == nil {
			parts = []m.Node{kit.Empty(kit.EmptyProps{Loading: whole.Problem == "", Problem: whole.Problem})}
		} else {
			parts = append(detail(current), kit.Buttons("kanban-act", acts...))
		}
		style := kit.Fill()
		if split {
			style = m.NewStyle().HPct(100).W(paneW).Fixed()
		}
		pane = m.Box(m.Props{Style: style},
			m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD, Style: kit.Fill().PadXY(2, 1)},
				m.ScrollView(m.ScrollViewProps{ID: "kanban-detail", Focusable: true, AutoFocus: !split, Style: kit.Fill()},
					m.Col(m.Props{Key: s.chosen, Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 1, 0, 0)}, parts...))))
	}

	if narrow {
		if opened {
			page.Actions = every
			return kit.Page(page, pane)
		}
		// The list shows the chosen task in full on the right arrow, as every list of the client does. Enter opens it on its own page.
		page.Actions = boardActs
		return kit.Browse(kit.BrowseProps[*kanbanv1.Row]{
			Page: page, ID: "kanban-tasks", Items: flat, Choose: s.chosen,
			Chosen: func(row *kanbanv1.Row) { s.setChosen(row.GetId()) },
			Row: func(row *kanbanv1.Row) kit.Row {
				return kit.Row{Key: row.GetId(), Title: kit.OneLine(cmp.Or(row.GetTitle(), row.GetId())), Note: k.note(row), Tone: kanbanTone(row),
					Busy: row.GetLive(), Group: k.label(row.GetStatus()), Find: kanbanFind(row), Dim: row.GetStatus() == kanbanArchived}
			},
			Detail: func(row *kanbanv1.Row) m.Node {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, detail(row)...)
			},
			Actions: func(row *kanbanv1.Row) []kit.Action {
				acts := k.acts(row, open, reload)
				acts[0].Quiet = true
				return acts
			},
		})
	}

	// The columns that fit side by side show, and they scroll sideways to follow the chosen task.
	boardW := room.W
	if boardW <= 0 {
		boardW = inner
		if opened && split {
			boardW = inner - paneW - 2
		}
	}
	shown := max(1, min(len(columns), (boardW+1)/(kanbanLane+1)))
	first := shift.Current
	if col >= 0 {
		if col < first {
			first = col
		} else if col >= first+shown {
			first = col - shown + 1
		}
	}
	first = max(0, min(first, len(columns)-shown))
	shift.Current = first
	height := room.H
	if height <= 0 {
		height = max(6, win.H-12)
	}
	fits := max(1, (height-1)/3)
	tight := max(1, (height-5)/3)

	across := func(by int) {
		if col < 0 {
			return
		}
		at := pos - scroll.Current[columns[col].GetKey()]
		for n := col + by; n >= 0 && n < len(lanes); n += by {
			if len(lanes[n]) > 0 {
				choose(n, scroll.Current[columns[n].GetKey()]+at)
				return
			}
		}
	}
	keys := func(ev *m.KeyEvent) {
		if ev.Mod&(m.ModCtrl|m.ModAlt|m.ModSuper) != 0 {
			return
		}
		took := true
		switch {
		case ev.Key == m.KeyLeft && ev.Mod == 0:
			across(-1)
		case ev.Key == m.KeyRight && ev.Mod == 0:
			across(1)
		case ev.Key == m.KeyUp || ev.Matches("k"):
			choose(col, pos-1)
		case ev.Key == m.KeyDown || ev.Matches("j"):
			choose(col, pos+1)
		case ev.Key == m.KeyHome || ev.Matches("g"):
			choose(col, 0)
		case ev.Key == m.KeyEnd || ev.Matches("G"):
			if col >= 0 {
				choose(col, len(lanes[col])-1)
			}
		case ev.Key == m.KeyPageUp:
			choose(col, pos-tight)
		case ev.Key == m.KeyPageDown:
			choose(col, pos+tight)
		case ev.Matches("/"):
			handle.SetFocus("kanban-filter")
		default:
			took = false
		}
		if took {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	laneW := max(kanbanLane, (boardW-(shown-1))/shown)
	nodes := make([]m.Node, 0, shown)
	for n := first; n < first+shown && n < len(columns); n++ {
		column, lane := columns[n], lanes[n]
		key := column.GetKey()
		fit := fits
		if len(lane) > fits {
			fit = tight
		}
		top := scroll.Current[key]
		if n == col {
			if pos < top {
				top = pos
			} else if pos >= top+fit {
				top = pos - fit + 1
			}
		}
		top = max(0, min(top, len(lane)-fit))
		scroll.Current[key] = top
		ink := th.FGSecondary
		if n == col {
			ink = th.Primary
		}
		rows := []m.Node{m.Row(m.Props{Key: "head", Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
			m.Text(cmp.Or(column.GetLabel(), key), kit.Line().Bold().FGColor(ink).Shrink(1).MinW(0)),
			m.Text(strconv.Itoa(len(lane)), kit.Line().FGColor(kit.Faint(th))),
		)}
		if top > 0 {
			rows = append(rows, m.Text(w.T("%d more above", top), kit.Line().FGColor(kit.Faint(th))).Key("above"))
		}
		for i := top; i < len(lane) && i < top+fit; i++ {
			row := lane[i]
			chosen := n == col && i == pos
			rows = append(rows, kanbanCard(th, row, k.note(row), chosen, func() {
				if chosen {
					open()
					return
				}
				s.setChosen(row.GetId())
				focusBoard()
			}).Key(row.GetId()))
		}
		if below := len(lane) - top - fit; below > 0 {
			rows = append(rows, m.Text(w.T("%d more below", below), kit.Line().FGColor(kit.Faint(th))).Key("below"))
		}
		if len(lane) == 0 {
			rows = append(rows, m.Text(w.T("No tasks"), kit.Line().FGColor(kit.Faint(th))).Key("none"))
		}
		width := m.NewStyle().HPct(100).W(laneW).Fixed()
		if n == first+shown-1 || n == len(columns)-1 {
			width = m.NewStyle().HPct(100).Flex(1).MinW(kanbanLane)
		}
		wheel := func(ev *m.MouseEvent) {
			by := 0
			switch ev.Action {
			case m.MouseWheelDown:
				by = 1
			case m.MouseWheelUp:
				by = -1
			default:
				return
			}
			ev.StopPropagation()
			if n == col {
				choose(n, pos+by)
				return
			}
			choose(n, scroll.Current[key])
		}
		nodes = append(nodes, m.Box(m.Props{Key: "lane:" + key, Style: width, OnWheel: wheel},
			m.Surface(m.SurfaceProps{Elevation: -1, Borderless: true, Rounded: m.RadiusMD, Style: kit.Fill().PadXY(1, 0).Col()},
				m.Col(m.Props{Style: kit.Fill().GapAll(1)}, rows...))))
	}

	hidden := []m.Node{}
	if first > 0 {
		hidden = append(hidden, m.Text(w.N(first, "‹ %d column", "‹ %d columns", first), kit.Line().FGColor(kit.Faint(th))).Key("left"))
	}
	if after := len(columns) - first - shown; after > 0 {
		hidden = append(hidden, m.Text(w.N(after, "%d column ›", "%d columns ›", after), kit.Line().FGColor(kit.Faint(th))).Key("right"))
	}
	bar := m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2)}, append([]m.Node{
		m.Input(m.InputProps{ID: "kanban-filter", Value: &filter, Placeholder: w.T("Filter"), OnChange: setFilter,
			OnKeyDown: func(ev *m.KeyEvent) {
				switch ev.Key {
				case m.KeyEscape:
					ev.StopPropagation()
					ev.PreventDefault()
					if filter != "" {
						setFilter("")
					}
					focusBoard()
				case m.KeyDown, m.KeyEnter:
					ev.StopPropagation()
					ev.PreventDefault()
					focusBoard()
				}
			},
			Style: m.NewStyle().Flex(1).MinW(10)}).Key("filter"),
	}, hidden...)...)
	head := []m.Node{bar}
	// The warnings wrap in full, since their last words say what to do. A click on the reasons ready tasks wait checks the board.
	if stuck := strings.TrimSpace(s.tasks.Value.GetStuck()); stuck != "" {
		head = append(head, m.Text(kit.OneLine(stuck), m.NewStyle().WPct(100).FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	if waits := s.tasks.Value.GetWaits(); len(waits) > 0 {
		head = append(head, m.Box(m.Props{Style: m.NewStyle().WPct(100).CursorShape(m.MouseShapePointer),
			OnClick: func(*m.MouseEvent) { k.check(s.board) }},
			m.Text(kit.OneLine(w.T("Ready tasks wait: %s", strings.Join(waits, " "))), m.NewStyle().WPct(100).FGColor(th.Warning).WrapMode(m.WrapWord))))
	}
	var board m.Node = m.Row(m.Props{ID: "kanban-board", Focusable: true, AutoFocus: true, Ref: measure, OnKeyDown: keys,
		Style: m.NewStyle().WPct(100).Flex(1).MinH(0).MinW(0).GapAll(1)}, nodes...)
	if col < 0 && needle != "" {
		board = m.Col(m.Props{ID: "kanban-board", Focusable: true, AutoFocus: true, Ref: measure, OnKeyDown: keys,
			Style: m.NewStyle().WPct(100).Flex(1).MinH(0)}, m.Text(w.T("Nothing matches"), m.NewStyle().FGColor(th.FGSecondary).PadXY(1, 1)))
	}
	body := m.Col(m.Props{Style: kit.Fill().GapAll(1)}, append(head, board)...)
	page.Actions = every
	switch {
	case opened && split:
		return kit.Page(page, m.Row(m.Props{Style: kit.Fill().GapAll(2)},
			m.Box(m.Props{Style: m.NewStyle().HPct(100).Flex(1).MinW(0)}, body), pane))
	case opened:
		return kit.Page(page, pane)
	}
	return kit.Page(page, body)
})

// kanbanBoardNote says beside the view's title which board shows and how many tasks it has.
func kanbanBoardNote(k kanbanKit, s kanbanShared) string {
	name := cmp.Or(s.tasks.Value.GetName(), s.board)
	if name == "" {
		return ""
	}
	count := len(s.tasks.Value.GetTasks())
	parts := []string{name, k.w.N(count, "%d task", "%d tasks", count)}
	if s.filters.narrow() {
		parts = append(parts, k.w.T("narrowed"))
	}
	if s.filters.archived {
		parts = append(parts, k.w.T("with archived"))
	}
	return kanbanJoin(parts...)
}

// kanbanCard draws one task as a card in its column: its mark and title, and one quiet line of what is worth knowing. The chosen card
// is raised and tinted with the accent.
func kanbanCard(th m.Theme, row *kanbanv1.Row, note string, chosen bool, click func()) *m.Element {
	ink := th.FG
	switch {
	case chosen:
		ink = th.FGHighlight
	case row.GetStatus() == kanbanArchived:
		ink = th.FGSecondary
	}
	var mark m.Node = kit.Dot(th, kanbanTone(row))
	if row.GetLive() {
		mark = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Style: m.NewStyle().W(1).Fixed()})
	}
	elevation, role := 1, m.RoleDefault
	if chosen {
		elevation, role = 2, m.RolePrimary
	}
	return m.Surface(m.SurfaceProps{Elevation: elevation, Borderless: true, Rounded: m.RadiusSM, Tinted: chosen, Role: role,
		OnClick: func(*m.MouseEvent) { click() },
		Style:   m.NewStyle().WPct(100).H(2).Fixed().PadXY(1, 0).Col().CursorShape(m.MouseShapePointer)},
		m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)}, mark,
			m.Text(kit.OneLine(cmp.Or(row.GetTitle(), row.GetId())), kit.Line().FGColor(ink).Flex(1).MinW(0))),
		m.Text(note, kit.Line().WPct(100).FGColor(th.FGSecondary)),
	)
}

// kanbanStep returns the move that takes a task to the nearest column in the direction by that one of its moves reaches, nil when none
// does.
func kanbanStep(columns []*kanbanv1.Column, row *kanbanv1.Row, moves []*kanbanv1.Move, by int) *kanbanv1.Move {
	at := slices.IndexFunc(columns, func(column *kanbanv1.Column) bool { return column.GetKey() == row.GetStatus() })
	if at < 0 {
		return nil
	}
	var best *kanbanv1.Move
	gap := len(columns) + 1
	for _, move := range moves {
		to := slices.IndexFunc(columns, func(column *kanbanv1.Column) bool { return column.GetKey() == move.GetTo() })
		if to < 0 || (to-at)*by <= 0 {
			continue
		}
		if distance := (to - at) * by; distance < gap {
			best, gap = move, distance
		}
	}
	return best
}

// boardActs returns what a user does on the board as a whole: add a task or a swarm, change many tasks, dispatch, narrow the board,
// check it, and the rest of what the board service offers. The filter is the frame's own key, which the board's keys take.
func (k kanbanKit) boardActs(s kanbanShared) []kit.Action {
	w := k.w
	active := 0
	for _, board := range k.boards.GetBoards() {
		if !board.GetArchived() {
			active++
		}
	}
	acts := []kit.Action{
		{Key: "n", Title: w.T("new task"), Run: func() { k.create(&kanbanv1.SaveRequest{}) }},
		{Key: "b", Title: w.T("board"), Off: off(active < 2, w.T("The profile has one board. Make another under Boards.")), Run: k.pickBoard},
		{Key: "B", Title: w.T("change many"), Off: off(len(k.tasks.GetTasks()) == 0, w.T("The board has no tasks yet.")), Run: k.bulk},
		{Key: "D", Title: w.T("dispatch"), Run: k.dispatch},
		{Key: "F", Title: w.T("narrow"), Run: func() { k.narrow(s.filters, s.setFilters, s.session) }},
		{Key: "N", Title: w.T("new swarm"), Run: k.swarm},
		{Key: "t", Title: w.T("check"), Run: func() { k.check(k.board) }},
		{Key: "s", Title: w.T("settings"), Run: func() { k.nav.Setting("kanban") }},
	}
	return append(acts, k.extras()...)
}
