package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
)

// kanbanName returns the name of the board the view shows, for the quiet line beside the view's title.
func kanbanName(s kanbanShared) string {
	return cmp.Or(s.tasks.Value.GetName(), s.board)
}

// kanbanJoin joins the parts that say something with a quiet dot.
func kanbanJoin(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(part string) bool { return strings.TrimSpace(part) == "" }), " · ")
}

// kanbanState returns whether a tab still waits for what it lists, and why it cannot show it: its own read failed, or the boards could
// not be followed. read says the tab's own data arrived. A profile without a board waits for nothing.
func kanbanState(s kanbanShared, read bool, problem string) (bool, string) {
	problem = cmp.Or(problem, s.boardsProblem)
	return !read && problem == "" && !(s.boardsReady && s.board == ""), problem
}

// kanbanWorkersTab lists the workers busy on the board and whether each is alive, and stops them.
var kanbanWorkersTab = m.Component(func(c *m.Ctx, s kanbanShared) m.Node {
	k := kanbanUse(c, s)
	w := k.w
	loading, problem := kanbanState(s, s.workers.Value != nil, s.workers.Problem)
	return kit.Browse(kit.BrowseProps[*kanbanv1.Worker]{
		Page: kit.PageProps{Title: w.T("Task board"), Note: kanbanName(s), Tabs: s.tabs, Tab: s.tab, OnTab: s.setTab, Close: s.open.Close,
			Busy: k.run.Busy, Actions: []kit.Action{{Key: "D", Title: w.T("dispatch"), Run: k.dispatch}}},
		ID: "kanban-workers", Items: s.workers.Value.GetWorkers(),
		Empty: kit.EmptyProps{Loading: loading, Problem: problem,
			Title:  w.T("No worker is busy"),
			About:  w.T("A worker starts on a ready task that has an assignee, while Start tasks is on."),
			Action: &kit.Action{Title: w.T("Dispatch now"), Run: k.dispatch}},
		Row: func(worker *kanbanv1.Worker) kit.Row {
			run := worker.GetRun()
			badge := ""
			switch {
			case run.GetClaim() != "":
				badge = w.T("by hand")
			case run.GetLane() == kanbanReview:
				badge = w.As("state", "review")
			}
			return kit.Row{Key: strconv.FormatInt(run.GetId(), 10), Title: kit.OneLine(cmp.Or(worker.GetTitle(), run.GetTask())),
				Note:  kanbanJoin(cmp.Or(worker.GetAssignee(), run.GetProfile()), k.label(worker.GetStatus()), kanbanLasted(run.GetStarted(), nil)),
				Badge: badge, Busy: worker.GetLive(), Tone: core.ToneWarn, Find: run.GetTask() + " " + run.GetSession()}
		},
		Detail: func(worker *kanbanv1.Worker) m.Node {
			return kanbanWorkerSheet(kanbanWorkerProps{k: k, worker: worker, tick: s.tick})
		},
		Actions: func(worker *kanbanv1.Worker) []kit.Action {
			run := worker.GetRun()
			task, title, session := run.GetTask(), cmp.Or(worker.GetTitle(), run.GetTask()), run.GetSession()
			why := ""
			switch {
			case session == "":
				why = w.T("The worker has no session yet.")
			case run.GetProfile() != k.profile:
				why = w.T("The worker's session belongs to the profile %s.", run.GetProfile())
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("show task"), Main: true, Run: func() { s.show(task) }},
				{Key: "x", Title: w.T("stop"), Danger: true, Run: func() { k.terminate(run.GetId(), title) }},
				{Key: "o", Title: w.T("log"), Run: func() { k.log(task, title) }},
				{Key: "w", Title: w.T("watch"), Off: why, Run: func() { k.nav.Session(session) }},
				{Key: "c", Title: w.T("copy ID"), Run: func() { k.copy(task) }},
			}
		},
	})
})

// kanbanWorkerProps are the data for drawing a busy worker's detail.
type kanbanWorkerProps struct {
	// k is the kit the detail uses, and worker the worker from the list
	k      kanbanKit
	worker *kanbanv1.Worker
	// tick changes when the board's events say something happened
	tick uint64
}

// kanbanWorkerSheet draws a busy worker in full: its attempt, and whether it is alive and what it does.
var kanbanWorkerSheet = m.Component(func(c *m.Ctx, p kanbanWorkerProps) m.Node {
	th := m.UseTheme(c)
	k := p.k
	w := k.w
	run := p.worker.GetRun()
	inspect := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.InspectResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).Inspect(ctx, &kanbanv1.RunRequest{Board: k.board, Run: run.GetId()})
	}, nil, run.GetId(), p.tick)
	alive, tone := "", core.ToneInfo
	if found := inspect.Value; found != nil {
		alive, tone = w.T("No"), core.ToneWarn
		if found.GetAlive() {
			alive, tone = w.T("Yes"), core.ToneGood
		}
	}
	runtime := kanbanLasted(run.GetStarted(), nil)
	if seconds := inspect.Value.GetRuntimeSeconds(); seconds > 0 {
		runtime = kit.Took(time.Duration(seconds) * time.Second)
	}
	longest := ""
	if seconds := run.GetMaxRuntimeSeconds(); seconds > 0 {
		longest = kit.Took(time.Duration(seconds) * time.Second)
	}
	heartbeat := kanbanAgo(w, run.GetHeartbeat())
	if seconds := inspect.Value.GetHeartbeatAgeSeconds(); seconds > 0 {
		heartbeat = w.T("%s ago", kit.Took(time.Duration(seconds)*time.Second))
	}
	where := w.T("on another icebath server")
	if p.worker.GetLive() {
		where = w.T("on this server")
	}
	nodes := []m.Node{
		kit.Heading(th, kit.OneLine(cmp.Or(p.worker.GetTitle(), run.GetTask())), kanbanJoin(cmp.Or(p.worker.GetAssignee(), run.GetProfile()),
			k.label(p.worker.GetStatus()), where)),
		kit.Facts([]kit.Fact{
			{Name: w.T("Alive"), Value: alive, Tone: tone},
			{Name: w.T("Why not"), Value: inspect.Value.GetReason()},
			{Name: w.T("Attempt"), Value: w.Number(run.GetId())},
			{Name: w.T("Profile"), Value: run.GetProfile()},
			{Name: w.T("Running for"), Value: runtime},
			{Name: w.T("Maximum run time"), Value: longest},
			{Name: w.T("Last heartbeat"), Value: heartbeat},
			{Name: w.T("Goal turns"), Value: kanbanCount(w, kanbanFirst(inspect.Value.GetTurns(), run.GetTurns()))},
			{Name: w.T("Resumed"), Value: kanbanCount(w, kanbanFirst(inspect.Value.GetResumes(), run.GetResumes()))},
			{Name: w.T("Claimed by hand"), Value: run.GetClaim()},
			{Name: w.T("Claim runs out"), Value: kanbanAt(w, run.GetExpires())},
			{Name: w.T("Started"), Value: kanbanAt(w, run.GetStarted())},
			{Name: w.T("Session"), Value: run.GetSession(), Code: true},
			{Name: w.T("Task"), Value: run.GetTask(), Code: true},
		}),
	}
	if inspect.Problem != "" {
		nodes = append(nodes, m.Text(inspect.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	if summary := kit.Prose(run.GetSummary()); summary != nil {
		nodes = append(nodes, kit.Part(th, w.T("Handoff summary"), summary))
	}
	if failure := strings.TrimSpace(run.GetError()); failure != "" {
		nodes = append(nodes, kit.Part(th, w.T("Failure"), m.Text(kit.Clean(failure), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
})

// kanbanFirst returns the first count above zero.
func kanbanFirst(counts ...int32) int32 {
	for _, count := range counts {
		if count > 0 {
			return count
		}
	}
	return 0
}

// kanbanProblem is one row on the problems tab: one diagnostic for one task.
type kanbanProblem struct {
	// task is the task with its diagnostics, and warning the one diagnostic
	task    *kanbanv1.TaskDiagnostics
	warning *kanbanv1.Warning
	// key tells the diagnostic from every other one of the list
	key string
}

// kanbanProblemsTab lists what is wrong with the board's tasks, the most urgent first, under the task each is about, and runs the
// fixes each one suggests.
var kanbanProblemsTab = m.Component(func(c *m.Ctx, s kanbanShared) m.Node {
	k := kanbanUse(c, s)
	w, th := k.w, k.th
	var items []kanbanProblem
	for _, task := range s.problems.Value.GetTasks() {
		for n, warning := range task.GetWarnings() {
			items = append(items, kanbanProblem{task: task, warning: warning, key: task.GetTask() + ":" + strconv.Itoa(n)})
		}
	}
	severities := []kit.Option{
		{Value: "", Title: w.T("Every problem")},
		{Value: "warning", Title: w.T("Warnings and worse")},
		{Value: "error", Title: w.T("Errors and worse")},
		{Value: "critical", Title: w.T("Only critical ones")},
	}
	loading, problem := kanbanState(s, s.problems.Value != nil, s.problems.Problem)
	note := kanbanName(s)
	// Any profile may take tasks unless a setting says which, so the note mentions the setting only when it limits them.
	if allowed := s.problems.Value.GetAllowed(); allowed != "" && allowed != "any" {
		note = kanbanJoin(note, w.T("only %s may take tasks", allowed))
	}
	return kit.Browse(kit.BrowseProps[kanbanProblem]{
		Page: kit.PageProps{Title: w.T("Task board"), Note: note, Tabs: s.tabs, Tab: s.tab, OnTab: s.setTab, Close: s.open.Close, Busy: k.run.Busy,
			Actions: []kit.Action{{Key: "F", Title: w.T("severity"), Run: func() {
				k.nav.Ask(func(close func()) m.Node {
					return kit.Pick(kit.PickProps{Title: w.T("Which problems show"), Options: severities, Current: s.severity, Close: close,
						Submit: func(_ context.Context, value string) error {
							s.setSeverity(value)
							return nil
						}})
				})
			}}}},
		ID: "kanban-problems", Items: items,
		Empty: kit.EmptyProps{Loading: loading, Problem: problem,
			Title: w.T("Nothing needs attention"), About: w.T("Task problems and their fixes appear here.")},
		Row: func(p kanbanProblem) kit.Row {
			warning := p.warning
			return kit.Row{Key: p.key, Title: kit.OneLine(cmp.Or(warning.GetTitle(), warning.GetKind())),
				Note:  kanbanJoin(w.N(warning.GetCount(), "seen %d time", "seen %d times", warning.GetCount()), kanbanAgo(w, warning.GetLast())),
				Badge: warning.GetSeverity(), Tone: kanbanSeverity(warning.GetSeverity()),
				Group: kanbanJoin(kit.OneLine(cmp.Or(p.task.GetTitle(), p.task.GetTask())), k.label(p.task.GetStatus())),
				Find:  p.task.GetTask() + " " + p.task.GetAssignee() + " " + warning.GetKind()}
		},
		Detail: func(p kanbanProblem) m.Node {
			warning := p.warning
			nodes := []m.Node{
				kit.Heading(th, kit.OneLine(cmp.Or(warning.GetTitle(), warning.GetKind())),
					kanbanJoin(kit.OneLine(cmp.Or(p.task.GetTitle(), p.task.GetTask())), k.label(p.task.GetStatus()), p.task.GetAssignee())),
				kit.Facts([]kit.Fact{
					{Name: w.T("Severity"), Value: w.Capital(warning.GetSeverity()), Tone: kanbanSeverity(warning.GetSeverity())},
					{Name: w.T("Seen"), Value: w.N(warning.GetCount(), "%d time", "%d times", warning.GetCount())},
					{Name: w.T("First seen"), Value: kanbanAt(w, warning.GetFirst())},
					{Name: w.T("Last seen"), Value: kanbanAt(w, warning.GetLast())},
					{Name: w.T("Attempt"), Value: kanbanCount(w, int32(warning.GetRun()))},
					{Name: w.T("Kind"), Value: warning.GetKind(), Code: true},
					{Name: w.T("Task"), Value: p.task.GetTask(), Code: true},
				}),
			}
			if detail := kit.Prose(warning.GetDetail()); detail != nil {
				nodes = append(nodes, detail)
			}
			// The supporting data reads as named facts, without a long value that the text above already quotes in full.
			var data []kit.Fact
			for _, fact := range kanbanPayload(w, warning.GetData()) {
				if len(fact.Value) < 24 || !strings.Contains(warning.GetDetail(), fact.Value) {
					data = append(data, fact)
				}
			}
			if facts := kanbanFacts(data, 0); facts != nil {
				nodes = append(nodes, kit.Part(th, w.T("Supporting data"), facts))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(p kanbanProblem) []kit.Action {
			id := p.task.GetTask()
			row := k.row(id)
			if row == nil {
				row = &kanbanv1.Row{Id: id, Title: p.task.GetTitle(), Status: p.task.GetStatus(), Assignee: p.task.GetAssignee()}
			}
			// A suggested fix is the main action when there is one. Without one, showing the task is the main action.
			suggested := slices.ContainsFunc(p.warning.GetActions(), func(remedy *kanbanv1.Action) bool { return remedy.GetSuggested() })
			acts := []kit.Action{{Key: "enter", Title: w.T("show task"), Main: !suggested, Run: func() { s.show(id) }}}
			return append(acts, k.remedies(row, p.warning, true)...)
		},
	})
})

// kanbanActivityTab lists what happens on the board live, newest first, and narrows the list to kinds of events.
var kanbanActivityTab = m.Component(func(c *m.Ctx, s kanbanShared) m.Node {
	k := kanbanUse(c, s)
	w, th := k.w, k.th
	kinds, setKinds := m.UseState(c, "")
	events := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*kanbanv1.EventsResponse, error) {
		if s.board == "" {
			return nil, nil
		}
		var only []string
		if kinds != "" {
			only = strings.Split(kinds, ",")
		}
		return kanbanv1connect.NewKanbanServiceClient(conn).Events(ctx, &kanbanv1.EventsRequest{Board: s.board, Kinds: only, Limit: 200})
	}, nil, s.board, kinds, s.tick)
	loading, problem := kanbanState(s, events.Value != nil, events.Problem)
	items := slices.Clone(events.Value.GetEvents())
	slices.Reverse(items)
	note := kanbanName(s)
	if kinds != "" {
		count := len(strings.Split(kinds, ","))
		note = kanbanJoin(note, w.N(count, "%d kind of event", "%d kinds of events", count))
	}
	pick := func() {
		options := make([]kit.Option, 0, len(k.kinds.GetKinds()))
		for _, kind := range k.kinds.GetKinds() {
			options = append(options, kit.Option{Value: kind.GetKind(), Title: cmp.Or(kind.GetTitle(), kind.GetKind()), About: kind.GetAbout()})
		}
		var chosen []string
		if kinds != "" {
			chosen = strings.Split(kinds, ",")
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Many(kit.ManyProps{Title: w.T("Which events show"), About: w.T("Select the event kinds to show. Leave all unchecked to show every kind."),
				Options: options, Chosen: chosen, Action: w.T("Show"), Close: close,
				Submit: func(_ context.Context, values []string) error {
					setKinds(strings.Join(values, ","))
					return nil
				}})
		})
	}
	return kit.Browse(kit.BrowseProps[*kanbanv1.Event]{
		Page: kit.PageProps{Title: w.T("Task board"), Note: note, Tabs: s.tabs, Tab: s.tab, OnTab: s.setTab, Close: s.open.Close, Busy: k.run.Busy,
			Actions: []kit.Action{{Key: "F", Title: w.T("kinds of events"), Off: off(len(k.kinds.GetKinds()) == 0, w.T("The kinds of events are not read yet.")),
				Run: pick}}},
		ID: "kanban-activity", Items: items,
		Empty: kit.EmptyProps{Loading: loading, Problem: problem,
			Title: w.T("Nothing happened on the board yet"), About: w.T("Each change to a task shows here as it happens.")},
		Row: func(event *kanbanv1.Event) kit.Row {
			title, _ := k.event(event.GetKind())
			at := kanbanTime(event.GetAt())
			return kit.Row{Key: strconv.FormatInt(event.GetId(), 10), Title: title, Note: kit.OneLine(cmp.Or(event.GetTitle(), event.GetTask())),
				Badge: w.Clock(at), Group: kit.Day(w, at), Plain: true,
				Find: event.GetTask() + " " + event.GetAssignee() + " " + event.GetKind() + " " + event.GetPayload()}
		},
		Detail: func(event *kanbanv1.Event) m.Node {
			title, about := k.event(event.GetKind())
			nodes := []m.Node{
				kit.Heading(th, title, kit.OneLine(cmp.Or(event.GetTitle(), event.GetTask()))),
				kit.Quiet(th, about),
				kit.Facts([]kit.Fact{
					{Name: w.T("When"), Value: kanbanAt(w, event.GetAt())},
					{Name: w.T("Assignee"), Value: event.GetAssignee()},
					{Name: w.T("Attempt"), Value: kanbanCount(w, int32(event.GetRun()))},
					{Name: w.T("Task"), Value: event.GetTask(), Code: true},
					{Name: w.T("Event"), Value: w.Number(event.GetId()), Code: true},
				}),
				kit.Part(th, w.T("Contents"), kanbanFacts(kanbanPayload(w, event.GetPayload()), 0)),
			}
			kept := nodes[:0]
			for _, node := range nodes {
				if node != nil {
					kept = append(kept, node)
				}
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, kept...)
		},
		Actions: func(event *kanbanv1.Event) []kit.Action {
			task := event.GetTask()
			return []kit.Action{
				{Key: "enter", Title: w.T("show task"), Main: true, Off: off(event.GetKind() == "deleted" || task == "", w.T("The task is deleted.")),
					Run: func() { s.show(task) }},
				{Key: "c", Title: w.T("copy the event data"), Run: func() {
					k.clip.Copy(kanbanJSON(event.GetPayload()))
					k.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Task board"), Text: w.T("Copied the event data."), Key: "kanban"})
				}},
			}
		},
	})
})

// kanbanPeopleTab lists the profiles that take tasks and every assignee the board names, with their tasks by column.
var kanbanPeopleTab = m.Component(func(c *m.Ctx, s kanbanShared) m.Node {
	k := kanbanUse(c, s)
	w, th := k.w, k.th
	loading, problem := kanbanState(s, s.people.Value != nil, s.people.Problem)
	return kit.Browse(kit.BrowseProps[*kanbanv1.Assignee]{
		Page: kit.PageProps{Title: w.T("Task board"), Note: kanbanName(s), Tabs: s.tabs, Tab: s.tab, OnTab: s.setTab, Close: s.open.Close,
			Busy: k.run.Busy},
		ID: "kanban-people", Items: s.people.Value.GetAssignees(),
		Empty: kit.EmptyProps{Loading: loading, Problem: problem,
			Title: w.T("No profile takes tasks yet"), About: w.T("Each profile on this computer can take tasks, and so can any other profile you assign a task.")},
		Row: func(person *kanbanv1.Assignee) kit.Row {
			badge := ""
			if !person.GetOnDisk() {
				badge = w.T("not on this computer")
			}
			return kit.Row{Key: person.GetName(), Title: person.GetName(), Note: cmp.Or(k.summary(person.GetCounts()), w.T("no tasks")), Badge: badge,
				Plain: true, Dim: !person.GetOnDisk()}
		},
		Detail: func(person *kanbanv1.Assignee) m.Node {
			about := w.T("A profile on this computer")
			if !person.GetOnDisk() {
				about = w.T("Named on the board, with no profile on this computer")
			}
			var rows []m.Node
			for _, row := range s.tasks.Value.GetTasks() {
				if row.GetAssignee() != person.GetName() {
					continue
				}
				id := row.GetId()
				rows = append(rows, m.Row(m.Props{Key: id, Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1).CursorShape(m.MouseShapePointer),
					OnClick: func(*m.MouseEvent) { s.show(id) }},
					kit.Dot(th, kanbanTone(row)),
					m.RichText(m.Props{Style: kit.Line().Flex(1).MinW(0)}, m.S(kit.OneLine(cmp.Or(row.GetTitle(), id)), m.NewStyle().FGColor(th.FG)),
						m.S("  "+k.label(row.GetStatus()), m.NewStyle().FGColor(th.FGSecondary)))))
			}
			nodes := []m.Node{kit.Heading(th, person.GetName(), about)}
			if facts := kanbanFacts(k.tally(person.GetCounts()), 0); facts != nil {
				nodes = append(nodes, facts)
			}
			if len(rows) > 0 {
				nodes = append(nodes, kit.Part(th, w.T("Tasks on this board"), m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
		},
		Actions: func(person *kanbanv1.Assignee) []kit.Action {
			name := person.GetName()
			return []kit.Action{
				{Key: "enter", Title: w.T("show their tasks"), Main: true, Run: func() {
					s.setFilters(kanbanFilters{assignee: name, archived: s.filters.archived})
					s.setTab(kanbanTabBoard)
				}},
				{Key: "n", Title: w.T("new task"), Run: func() { k.create(&kanbanv1.SaveRequest{Assignee: name}) }},
			}
		},
	})
})
