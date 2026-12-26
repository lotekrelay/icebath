package views

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// kanbanView is the task board: its boards, the tasks on them in columns, their attempts, and the workers busy with them.
func kanbanView() View {
	return View{
		Target: "kanban", Title: "Task board", About: "Tasks for agent profiles in columns, their attempts and the workers busy with them",
		Group: GroupAutomate, Words: "kanban tasks board todo cards columns workers dispatch swarm runs attempts triage",
		Render: func(open Open) m.Node { return kanbanPage(open) },
	}
}

// The task board view's tabs.
const (
	kanbanTabBoard    = "board"
	kanbanTabBoards   = "boards"
	kanbanTabWorkers  = "workers"
	kanbanTabProblems = "problems"
	kanbanTabActivity = "activity"
	kanbanTabPeople   = "assignees"
)

// The task statuses and the swarm role the board service documents, which the view treats in their own way.
const (
	kanbanTriage   = "triage"
	kanbanReady    = "ready"
	kanbanRunning  = "running"
	kanbanBlocked  = "blocked"
	kanbanReview   = "review"
	kanbanDone     = "done"
	kanbanArchived = "archived"
	kanbanRoot     = "swarm_root"
)

// kanbanCounter returns a component's own count of the changes its board streams brought. It only grows, so every change reads as news,
// even after a stream reconnects. It calls a hook, so a component calls it on every draw, at the same place.
func kanbanCounter(c *m.Ctx) *atomic.Uint64 {
	return m.UseRef(c, new(atomic.Uint64)).Current
}

// kanbanService is the board service client every action calls.
type kanbanService = kanbanv1connect.KanbanServiceClient

// kanbanFilters narrow the tasks the board shows and mirror the filters the board service takes.
type kanbanFilters struct {
	// assignee, tenant, project, session and status keep only the tasks that match, and sort orders them
	assignee, tenant, project, session, status, sort string
	// archived shows archived tasks in their own column, and mine keeps only the tasks assigned to the window's profile
	archived, mine bool
}

// request returns the request that reads the tasks of board the filters keep.
func (f kanbanFilters) request(board string) *kanbanv1.TasksRequest {
	return &kanbanv1.TasksRequest{Board: board, Archived: f.archived, Assignee: f.assignee, Tenant: f.tenant, Project: f.project,
		Session: f.session, Status: f.status, Sort: f.sort, Mine: f.mine}
}

// narrow reports whether the filters leave tasks out.
func (f kanbanFilters) narrow() bool {
	return f.assignee != "" || f.tenant != "" || f.project != "" || f.session != "" || f.status != "" || f.mine
}

// kanbanIntent is what the argument the view opens with asks for: a tab, a board, a task, and a dialog to open at once.
type kanbanIntent struct {
	// tab is the tab to show, board the board, and task the task to choose and open
	tab, board, task string
	// word is a lone word that specifies a board or a task, and the view decides which once it knows the boards
	word string
	// verb picks the dialog to open at once, and title is that dialog's initial text
	verb, title string
	// filters narrow the board the way the list verb's options ask
	filters kanbanFilters
}

// kanbanFlags are the /kanban options that never take a value, so the word after one of them is not its value.
var kanbanFlags = []string{"mine", "archived", "json", "triage", "goal", "blocked", "force", "dry-run", "all", "reclaim", "use", "delete",
	"no-attachments", "logs"}

// kanbanTaskVerbs maps the /kanban verbs that take a task first to the dialog the view opens for them. A verb without a dialog opens
// the task.
var kanbanTaskVerbs = map[string]string{
	"show": "", "attachments": "", "blackboard": "", "link": "", "unlink": "", "subscriptions": "follow", "home-channels": "follow",
	"runs": "runs", "log": "log", "context": "context", "attach": "attach", "comment": "comment", "assign": "assign", "reassign": "assign",
	"set-model": "model", "workspace": "workspace", "reclaim": "stop", "claim": "claim", "heartbeat": "claim", "edit": "edit",
	"estimate": "estimate", "subscribe": "follow", "unsubscribe": "follow", "home-subscribe": "follow", "home-unsubscribe": "follow",
	"post": "post", "archive": "remove", "delete": "remove", "decompose": "split", "specify": "move:specify", "complete": "move:complete",
	"block": "move:block", "schedule": "move:schedule", "unblock": "move:unblock", "promote": "move:promote",
	"request-review": "move:request-review", "request-changes": "move:request-changes", "reopen-review": "move:reopen-review",
	"reopen": "move:reopen",
}

// kanbanParse reads the /kanban argument, which takes the same words as the command.
func kanbanParse(argument string) kanbanIntent {
	var in kanbanIntent
	var words []string
	values := map[string]string{}
	flags := map[string]bool{}
	fields := strings.Fields(argument)
	for n := 0; n < len(fields); n++ {
		field := fields[n]
		name, value, valued := strings.Cut(strings.TrimLeft(field, "-"), "=")
		switch {
		case !strings.HasPrefix(field, "--"):
			words = append(words, field)
		case valued:
			values[name] = value
		case slices.Contains(kanbanFlags, name):
			flags[name] = true
		case n+1 < len(fields):
			values[name] = fields[n+1]
			n++
		}
	}
	in.board = values["board"]
	in.filters = kanbanFilters{assignee: values["assignee"], tenant: values["tenant"], project: values["project"], session: values["session"],
		status: values["status"], sort: values["sort"], archived: flags["archived"], mine: flags["mine"]}
	if len(words) == 0 {
		return in
	}
	verb := strings.ToLower(words[0])
	rest := words[1:]
	first := ""
	if len(rest) > 0 {
		first = rest[0]
	}
	switch verb {
	case "list", "ls", "help":
	case "boards":
		in.tab = kanbanTabBoards
		switch strings.ToLower(first) {
		case "create":
			in.verb = "new-board"
			if len(rest) > 1 {
				in.title = rest[1]
			}
		case "import":
			in.verb = "import"
		case "export":
			in.verb = "export"
			if len(rest) > 1 {
				in.board = rest[1]
			}
		case "use", "switch", "rename", "workdir", "project", "remove", "rm":
			if len(rest) > 1 {
				in.board = rest[1]
			}
		}
	case "stats":
		in.tab = kanbanTabBoards
	case "init":
		in.tab, in.verb = kanbanTabBoards, "check"
	case "orchestration":
		in.tab, in.verb = kanbanTabBoards, "planning"
	case "assignees":
		in.tab = kanbanTabPeople
	case "diagnostics", "diag":
		in.tab = kanbanTabProblems
	case "workers", "inspect", "terminate", "run":
		in.tab = kanbanTabWorkers
	case "events":
		in.tab = kanbanTabActivity
		if first != "" {
			in.tab, in.task = kanbanTabBoard, first
		}
	case "create":
		in.verb, in.title = "create", strings.Join(rest, " ")
	case "swarm", "bulk", "dispatch", "gc", "repair", "workflow":
		in.verb = verb
	default:
		dialog, named := kanbanTaskVerbs[verb]
		switch {
		case named && (verb == "specify" || verb == "decompose") && (first == "" || flags["all"]):
			in.verb = verb + "-all"
		case named && verb == "unlink" && len(rest) > 1:
			in.task = rest[1]
		case named && first != "":
			in.task, in.verb = first, dialog
		case !named && len(words) == 1:
			in.word = words[0]
		}
	}
	return in
}

// kanbanShared is the state every tab in the task board view shares: where the user is, and what the view read about the board.
type kanbanShared struct {
	// open is how the view was opened
	open Open
	// tabs are the view's tabs, tab the one that shows, and setTab switches to another
	tabs   []kit.Tab
	tab    string
	setTab func(string)
	// board is the slug for the board the view shows, and setBoard shows another
	board    string
	setBoard func(string)
	// boards are all of the profile's boards, archived or not, boardsReady says they were read, and boardsProblem why reading them failed
	boards        *kanbanv1.BoardsResponse
	boardsReady   bool
	boardsProblem string
	// tasks are the board's columns and the tasks the filters keep
	tasks kit.Load[*kanbanv1.TasksResponse]
	// chosen is the task the user chose, and opened says its detail shows
	chosen    string
	setChosen func(string)
	opened    bool
	setOpened func(bool)
	// filters narrow the board, and setFilters changes them
	filters    kanbanFilters
	setFilters func(kanbanFilters)
	// workers are the open attempts for the board's running tasks
	workers kit.Load[*kanbanv1.WorkersResponse]
	// problems are the board's task diagnostics at severity or worse, and setSeverity changes the severity
	problems    kit.Load[*kanbanv1.DiagnosticsResponse]
	severity    string
	setSeverity func(string)
	// people are the profiles that take tasks and every assignee the board names
	people kit.Load[*kanbanv1.AssigneesResponse]
	// kinds are the event kinds the board records, and workflow its columns and every move between them
	kinds    kit.Load[*kanbanv1.EventKindsResponse]
	workflow kit.Load[*kanbanv1.WorkflowResponse]
	// tick changes each time the board's event stream brought something, a little after the last of a burst
	tick uint64
	// session is the session the window shows, empty when there is none
	session string
	// show chooses the task id on the board, opens its detail and shows the board
	show func(id string)
}

// kanbanPage draws the task board view: it follows the profile's boards and the shown board's events, reads what every tab shows,
// and draws the tab the user is on.
var kanbanPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	intent, _ := m.UseStateInit(c, func() kanbanIntent { return kanbanParse(open.Argument) })
	tab, setTab := m.UseState(c, cmp.Or(intent.tab, kanbanTabBoard))
	slug, setSlug := m.UseState(c, intent.board)
	chosen, setChosen := m.UseState(c, intent.task)
	opened, setOpened := m.UseState(c, intent.task != "")
	filters, setFilters := m.UseState(c, intent.filters)
	severity, setSeverity := m.UseState(c, "")
	problem, setProblem := m.UseState(c, "")
	session := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })

	listed, listedReady := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*kanbanv1.BoardsResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowBoards(ctx, &kanbanv1.BoardsRequest{Archived: true}, each, icebath.FollowOptions{Events: func(event icebath.FollowEvent) {
			switch event.Kind {
			case icebath.FollowEnded:
				if event.Err != nil && ctx.Err() == nil {
					setProblem(app.Say(event.Err))
				}
			case icebath.FollowOpened, icebath.FollowResumed:
				setProblem("")
			}
		}}).Stop
	})
	board := ""
	if listedReady {
		board = cmp.Or(kanbanActive(listed, slug), kanbanActive(listed, intent.word), listed.GetCurrent())
	}

	// A lone word refers to a board when the profile has a board by that name, and to a task otherwise.
	m.UseEffect(c, func() m.Cleanup {
		switch {
		case !listedReady || intent.word == "":
		case kanbanActive(listed, intent.word) != "":
			setSlug(intent.word)
		default:
			setChosen(intent.word)
			setOpened(true)
		}
		return nil
	}, listedReady)

	ticks := kanbanCounter(c)
	tick, _ := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(uint64)) func() {
		client := app.Client()
		if client == nil || board == "" {
			return nil
		}
		bump := func() { each(ticks.Add(1)) }
		return client.FollowBoardEvents(ctx, &kanbanv1.WatchEventsRequest{Board: board}, func(*kanbanv1.Event) { bump() }, bump,
			icebath.FollowOptions{}).Stop
	}, board)
	calm := m.UseDebounce(c, tick, 250*time.Millisecond)

	tasks := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.TasksResponse, error) {
		if board == "" {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Tasks(ctx, filters.request(board))
	}, []string{"projects"}, board, filters, calm)
	workers := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.WorkersResponse, error) {
		if board == "" {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Workers(ctx, &kanbanv1.WorkersRequest{Board: board})
	}, nil, board, calm)
	problems := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.DiagnosticsResponse, error) {
		if board == "" {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Diagnostics(ctx, &kanbanv1.DiagnosticsRequest{Board: board, Severity: severity})
	}, nil, board, severity, calm)
	people := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.AssigneesResponse, error) {
		if board == "" {
			return nil, nil
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Assignees(ctx, &kanbanv1.AssigneesRequest{Board: board})
	}, nil, board, calm)
	kinds := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.EventKindsResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).EventKinds(ctx, &kanbanv1.EventKindsRequest{})
	}, nil)
	workflow := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.WorkflowResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).Workflow(ctx, &kanbanv1.WorkflowRequest{})
	}, nil)

	active := 0
	for _, each := range listed.GetBoards() {
		if !each.GetArchived() {
			active++
		}
	}
	shared := kanbanShared{
		open: open, tab: tab, setTab: setTab, board: board,
		setBoard: func(to string) {
			setSlug(to)
			setChosen("")
			setOpened(false)
		},
		boards: listed, boardsReady: listedReady, boardsProblem: problem, tasks: tasks,
		chosen: chosen, setChosen: setChosen, opened: opened, setOpened: setOpened, filters: filters, setFilters: setFilters,
		workers: workers, problems: problems, severity: severity, setSeverity: setSeverity, people: people, kinds: kinds, workflow: workflow,
		tick: calm, session: session,
		show: func(id string) {
			setChosen(id)
			setOpened(true)
			setTab(kanbanTabBoard)
		},
	}
	shared.tabs = []kit.Tab{
		{ID: kanbanTabBoard, Title: w.T("Board")},
		{ID: kanbanTabBoards, Title: w.T("Boards"), Count: active},
		{ID: kanbanTabWorkers, Title: w.T("Workers"), Count: len(workers.Value.GetWorkers())},
		{ID: kanbanTabProblems, Title: w.T("Problems"), Count: int(problems.Value.GetCount())},
		{ID: kanbanTabActivity, Title: w.T("Activity")},
		{ID: kanbanTabPeople, Title: w.T("Assignees")},
	}

	// The dialog the argument asks for opens once the board it acts on is read.
	k := kanbanUse(c, shared)
	asked := m.UseRef(c, false)
	ready := listedReady && (tasks.Value != nil || tasks.Problem != "" || board == "")
	m.UseEffect(c, func() m.Cleanup {
		if asked.Current || !ready || intent.verb == "" {
			return nil
		}
		asked.Current = true
		k.start(intent)
		return nil
	}, ready)

	switch tab {
	case kanbanTabBoards:
		return kanbanBoardsTab(shared)
	case kanbanTabWorkers:
		return kanbanWorkersTab(shared)
	case kanbanTabProblems:
		return kanbanProblemsTab(shared)
	case kanbanTabActivity:
		return kanbanActivityTab(shared)
	case kanbanTabPeople:
		return kanbanPeopleTab(shared)
	}
	return kanbanBoardTab(shared)
})

// kanbanActive returns slug when the profile has an active board with that slug, and nothing otherwise.
func kanbanActive(listed *kanbanv1.BoardsResponse, slug string) string {
	if slug == "" {
		return ""
	}
	for _, board := range listed.GetBoards() {
		if board.GetSlug() == slug && !board.GetArchived() {
			return slug
		}
	}
	return ""
}

// kanbanKit is everything the task board's actions use: the window, the board, and what the view read about it.
type kanbanKit struct {
	// app is the window, w the words it speaks, th its theme, nav the way around it, run how changes run, and clip its clipboard
	app  *core.App
	w    *lang.Language
	th   m.Theme
	nav  kit.Nav
	run  kit.Run
	clip m.ClipboardHandle
	// board is the slug for the board the view shows, and session the session the window shows, empty when there is none
	board, session string
	// here says the server runs on this computer, so a path on this computer is a path on the host too
	here bool
	// folder is the client's starting folder, where files are looked for and saved first
	folder string
	// profile is the profile the window works in
	profile string
	// boards, tasks, people and workflow are the profile's boards, the board's tasks, its assignees, and its columns and moves
	boards   *kanbanv1.BoardsResponse
	tasks    *kanbanv1.TasksResponse
	people   *kanbanv1.AssigneesResponse
	workflow *kanbanv1.WorkflowResponse
	// kinds are the event kinds the board records
	kinds *kanbanv1.EventKindsResponse
	// whole is the task the detail pane read in full, nil when the pane has not read a task
	whole *kanbanv1.TaskResponse
	// show chooses a task on the board and opens it, and setBoard shows another board
	show     func(id string)
	setBoard func(string)
	// setTab switches the view to another tab
	setTab func(string)
}

// kanbanUse gathers what the task board's actions work with. It calls hooks, so a component calls it on every draw, at the same place.
func kanbanUse(c *m.Ctx, s kanbanShared) kanbanKit {
	app := kit.UseApp(c)
	link := kit.UseLink(c)
	return kanbanKit{app: app, w: kit.UseWords(c), th: m.UseTheme(c), nav: kit.UseNav(c), run: kit.UseRun(c), clip: m.UseClipboard(c),
		board: s.board, session: s.session, here: link.Reach.Server == "" || link.Reach.Local, folder: cmp.Or(app.Folder, app.Home),
		profile: link.Reach.Profile, boards: s.boards, tasks: s.tasks.Value, people: s.people.Value, workflow: s.workflow.Value,
		kinds: s.kinds.Value, show: s.show, setBoard: s.setBoard, setTab: s.setTab}
}
