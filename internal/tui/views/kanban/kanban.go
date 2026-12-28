// Package kanban is the view for the shared task boards. It shows a board with its lanes side by side, and a page for each task with its
// comments, links, files, attempts and log. Other tabs show the busy workers, the swarms with their blackboards, the board's events as
// they happen, its numbers and health, how it plans work, who gets its notices, and the profile's boards.
package kanban

import (
	"context"
	"slices"

	icebath "github.com/lotekrelay/icebath-server/v2"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "kanban", Title: kit.T("Task board"), Group: kit.T("Automation"),
		About:    kit.T("Shared task boards for you and the agent's workers"),
		Keywords: []string{"kanban", "board", "task", "todo", "worker", "swarm", "dispatch", "lane", "blackboard"},
		Render:   func(arg string) element.Node { return root(arg) },
	}}
}

// Tab IDs in the view.
const (
	tabBoard   = "board"
	tabWorkers = "workers"
	tabSwarms  = "swarms"
	tabEvents  = "events"
	tabUpkeep  = "upkeep"
	tabBoards  = "boards"
)

// Tab IDs in the Upkeep tab.
const (
	keepNumbers = "numbers"
	keepHealth  = "health"
	keepPlan    = "plan"
	keepNotices = "notices"
)

// useBoards follows the profile's boards. The server sends the whole list again whenever a board changes.
func useBoards(c *state.Ctx, archived bool) kit.Query[*kanbanv1.BoardsResponse] {
	env := kit.Use(c)
	return kit.UseFollow(c, func(ctx context.Context, each func(*kanbanv1.BoardsResponse)) *icebath.Follower {
		return env.Client.FollowBoards(ctx, &kanbanv1.BoardsRequest{Archived: archived}, each, icebath.FollowOptions{}).Follower
	}, archived)
}

// root is the view: a board with its tabs, or the page that the argument opens.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	at, goTo := state.UseState(c, parse(arg))
	slug, look := state.UseState(c, at.Board)
	tab, setTab := state.UseState(c, at.Tab)
	listed := useBoards(c, false)
	env := kit.Use(c)

	home := func() { goTo(place{Tab: tabBoard}) }
	return kit.Load(listed, func(r *kanbanv1.BoardsResponse) element.Node {
		// If the visible board is archived or deleted, the default board replaces it.
		d := desk{env: env, board: r.GetCurrent()}
		if slices.ContainsFunc(r.GetBoards(), func(b *kanbanv1.Board) bool { return b.GetSlug() == slug }) {
			d.board = slug
		}
		back := kit.Action{Label: kit.T("Back to the board"), Key: "b", Do: home}
		inline := func(content element.Node) element.Node {
			return kit.Body(kit.BodyProps{Actions: []kit.Action{back}, Plain: true}, content)
		}
		switch at.Page {
		case pageTask:
			return inline(taskPage(taskProps{desk: d, id: at.Ref, tab: at.Part, leave: home}))
		case pageAttempt:
			return inline(attemptPage(attemptProps{desk: d, run: at.Run}))
		case pageCreate:
			return editor(editorProps{desk: d, start: at.Draft, done: func(t *kanbanv1.Row) {
				goTo(place{Page: pageTask, Ref: t.GetId()})
			}, cancel: home})
		}

		show := func(board string) {
			look(board)
			setTab(tabBoard)
		}
		tabs := []kit.Tab{
			{ID: tabBoard, Label: kit.T("Board"), Content: boardTab(boardProps{desk: d, filter: at.Filter})},
			{ID: tabWorkers, Label: kit.T("Workers"), Content: workersTab(d)},
			{ID: tabSwarms, Label: kit.T("Swarms"), Content: swarmsTab(swarmsProps{desk: d, root: at.Ref})},
			{ID: tabEvents, Label: kit.T("Events"), Content: eventsTab(eventsProps{desk: d, start: at.Events})},
			{ID: tabUpkeep, Label: kit.T("Upkeep"), Content: kit.Tabs(at.Part,
				kit.Tab{ID: keepNumbers, Label: kit.T("Numbers"), Content: numbersTab(d)},
				kit.Tab{ID: keepHealth, Label: kit.T("Health"), Content: healthTab(healthProps{desk: d, severity: at.Severity})},
				kit.Tab{ID: keepPlan, Label: kit.T("Planning"), Content: planTab(d)},
				kit.Tab{ID: keepNotices, Label: kit.T("Notices"), Content: noticesTab(noticesProps{desk: d})},
			)},
			{ID: tabBoards, Label: kit.T("Boards"), Content: boardsTab(boardsProps{
				desk: d, show: show, leave: func() { look("") }, archived: at.All,
			})},
		}
		panels := make([]component.Panel, len(tabs))
		for i, t := range tabs {
			// The key resets a tab when it shows another board. The list of boards is the same for every board.
			key := t.ID
			if t.ID != tabBoards {
				key += "/" + d.board
			}
			panels[i] = component.Panel{Item: component.Item{ID: t.ID, Label: t.Label},
				Content: component.Col(component.Props{Key: key, Style: kit.Fill}, t.Content)}
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0)})},
			boardHead(headProps{desk: d, boards: r, show: look}),
			component.Tabs(component.TabsProps{
				Props: component.Props{Style: kit.Fill}, Panels: panels, Selected: state.Bind(tab, setTab),
			}),
		)
	})
})

// headProps are the props of boardHead.
type headProps struct {
	desk   desk
	boards *kanbanv1.BoardsResponse
	show   func(board string) // Shows another board
}

// boardHead is the line that shows the current board's name, with a button for switching to another board.
var boardHead = component.New(func(c *state.Ctx, props headProps) element.Node {
	env, boards := props.desk.env, props.boards.GetBoards()
	change := kit.Action{Label: kit.T("Switch board"), Key: "b", Do: func() {
		options := make([]kit.Choice, len(boards))
		for i, b := range boards {
			options[i] = kit.Choice{Value: b.GetSlug(), Label: kit.Or(b.GetName(), b.GetSlug()),
				About: b.GetSlug() + ", " + kit.N(b.GetTotal(), "%d task", "%d tasks", b.GetTotal())}
			if b.GetCurrent() {
				options[i].Badge = kit.T("default")
			}
		}
		env.Choose(kit.Choosing{Title: kit.T("Switch board"), Options: options, Pick: func(_ context.Context, slug string) error {
			props.show(slug)
			return nil
		}})
	}}
	kit.UseActions(c, kit.T("Task board"), change)
	name, about, mark := props.desk.board, "", ""
	if i := slices.IndexFunc(boards, func(b *kanbanv1.Board) bool { return b.GetSlug() == props.desk.board }); i >= 0 {
		b := boards[i]
		name, about = kit.Or(b.GetName(), b.GetSlug()), kit.Or(b.GetDescription(), b.GetProjectName())
		if b.GetCurrent() {
			mark = kit.T("default")
		}
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off, Height: 1},
		kit.Strong(name), kit.Badge(mark, style.Neutral),
		component.Box(component.Props{Style: style.Merge(kit.Fill, style.Style{Height: 1, Overflow: style.OverflowHidden})}, kit.Quiet(about)),
		kit.Buttons(change),
	)
})
