package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// agentsView is the view that lists the subagents in the shown session.
func agentsView() View {
	return View{
		Target: "agents", Also: []string{"tasks", "replay"}, Title: "Subagents",
		About: "This session's subagents and what they do, the saved subagents from earlier replies, and busy sessions",
		Group: GroupSession, Words: "tasks delegation spawn tree fan-out replay compare steer interrupt pause roster background",
		Render: func(open Open) m.Node { return agentsPage(open) },
	}
}

// The view's tabs: the working subagents, the saved subagents from earlier replies, and the sessions that run work.
const (
	agentsLive  = "live"
	agentsSaved = "saved"
	agentsBusy  = "busy"
)

// agentsAsked is what the view opens on, read from the command name and argument that /agents and /replay take.
type agentsAsked struct {
	// tab is the tab to open
	tab string
	// pick is the subagent to choose, and place the saved reply to choose, counted back from the last one
	pick, place string
	// every lists the saved subagents from every session in the profile
	every bool
	// load is a saved file to show at once
	load string
	// baseline and candidate are two saved replies to compare at once
	baseline, candidate string
}

// agentsRead returns what name and argument ask the view to open on.
func agentsRead(name, argument string) agentsAsked {
	raw := strings.TrimSpace(argument)
	lower := strings.ToLower(raw)
	words := strings.Fields(raw)
	switch {
	case lower == "replay" || (raw == "" && strings.EqualFold(name, "replay")):
		return agentsAsked{tab: agentsSaved}
	case raw == "" || lower == "pause" || lower == "resume" || lower == "status":
		return agentsAsked{tab: agentsLive}
	case lower == "list" || lower == "ls":
		return agentsAsked{tab: agentsSaved}
	case lower == "last":
		return agentsAsked{tab: agentsSaved, place: "1"}
	case lower == "all" || lower == "list all" || lower == "ls all":
		return agentsAsked{tab: agentsSaved, every: true}
	case strings.HasPrefix(lower, "load ") || lower == "load":
		return agentsAsked{tab: agentsSaved, load: strings.TrimSpace(raw[len("load"):])}
	case len(words) == 2:
		return agentsAsked{tab: agentsSaved, baseline: words[0], candidate: words[1]}
	}
	if _, err := strconv.Atoi(raw); err == nil {
		return agentsAsked{tab: agentsSaved, place: raw}
	}
	return agentsAsked{tab: agentsLive, pick: raw}
}

// agentsItem is one row in the list of running subagents: a subagent in the reply's fan-out, one the server runs from an earlier
// reply, one that waits to resume, or a background task that failed.
type agentsItem struct {
	// key tells the row from every other row
	key string
	// level is how deep the row sits in the tree
	level int
	// group heads the rows that belong together
	group string
	// sub is the subagent as the fan-out merged its events, nil when the fan-out lacks it
	sub *agentv1.Subagent
	// live is what the server records about a subagent that runs or waits to start, nil when it records nothing
	live *agentv1.LiveSubagent
	// wait is a stopped subagent that resumes automatically, nil when the subagent does not wait
	wait *agentv1.WaitingSubagent
	// failed is a background task that failed, and every other row leaves it nil
	failed *agentv1.FailedDelegation
}

// agentsTail is the output a subagent wrote so far, with the subagent it belongs to.
type agentsTail struct {
	// id is the subagent the output belongs to
	id string
	// told is what the server answered
	told *agentv1.TailResponse
}

// agentsLoaded is a saved fan-out together with its file path.
type agentsLoaded struct {
	// path is where the fan-out was saved
	path string
	// tree is the fan-out
	tree *agentv1.SpawnTree
}

// agentsPage draws the shown session's subagents as a tree, the saved subagents from earlier replies, and the profile's sessions that
// still run work. It steers, stops and pauses subagents, and compares the subagents two replies started.
var agentsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown := m.UseStore(c, app.Shown)
	sessions := m.UseStore(c, app.Sessions)
	asked := agentsRead(open.Name, open.Argument)
	tab, setTab := m.UseState(c, asked.tab)
	every, setEvery := m.UseState(c, asked.every)
	subAt, setSubAt := m.UseState(c, asked.pick)
	treeAt, setTreeAt := m.UseState(c, "")
	sid := shown.ID

	var fan []*agentv1.Subagent
	settled, busy := false, false
	if shown.T != nil {
		fan, settled, busy = shown.T.Subagents(), shown.T.Settled(), shown.T.Busy()
	}
	shape := agentsShape(fan)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.SubagentsResponse, error) {
		if sid == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).Subagents(ctx, &agentv1.SubagentsRequest{SessionId: sid})
	}, nil, sid, shape)
	worktrees := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.WorktreesResponse, error) {
		if sid == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).Worktrees(ctx, &agentv1.WorktreesRequest{SessionId: sid})
	}, nil, sid, shape)

	items := agentsItems(w, fan, status.Value)
	var chosen agentsItem
	for _, item := range items {
		if item.key == subAt {
			chosen = item
		}
	}
	if chosen.key == "" && len(items) > 0 {
		chosen = items[0]
	}
	tailID := agentsID(chosen)
	tail := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (agentsTail, error) {
		if sid == "" || tailID == "" || tab != agentsLive {
			return agentsTail{}, nil
		}
		told, err := agentv1connect.NewAgentServiceClient(conn).Tail(ctx, &agentv1.TailRequest{SessionId: sid, SubagentId: tailID})
		return agentsTail{id: tailID, told: told}, err
	}, nil, sid, tailID, tab, agentsPulse(chosen.sub))

	trees := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.TreesResponse, error) {
		if sid == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).Trees(ctx, &agentv1.TreesRequest{SessionId: sid, Every: every})
	}, nil, sid, every, busy, shape)
	saved := trees.Value.GetTrees()
	counts := map[string]int{}
	for n, tree := range saved {
		if n < len(trees.Value.GetCounts()) {
			counts[tree.GetPath()] = int(trees.Value.GetCounts()[n])
		}
	}
	treePath := treeAt
	if n, err := strconv.Atoi(asked.place); treePath == "" && err == nil && n >= 1 && n <= len(saved) {
		treePath = saved[n-1].GetPath()
	}
	if treePath == "" && len(saved) > 0 {
		treePath = saved[0].GetPath()
	}
	tree := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (agentsLoaded, error) {
		if treePath == "" || tab != agentsSaved {
			return agentsLoaded{}, nil
		}
		told, err := agentv1connect.NewAgentServiceClient(conn).LoadTree(ctx, &agentv1.LoadTreeRequest{Path: treePath})
		return agentsLoaded{path: treePath, tree: told.GetTree()}, err
	}, nil, treePath, tab)

	roster := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.RosterResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Roster(ctx, &agentv1.RosterRequest{})
	}, nil, agentsWork(sessions))

	once := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if once.Current || sid == "" {
			return nil
		}
		switch {
		case asked.load != "":
			once.Current = true
			nav.Ask(func(close func()) m.Node { return agentsTreeDialog(agentsTreeProps{path: asked.load, close: close}) })
		case asked.baseline != "":
			once.Current = true
			nav.Ask(func(close func()) m.Node {
				return agentsCompare(agentsCompareProps{session: sid, baseline: asked.baseline, candidate: asked.candidate, close: close})
			})
		}
		return nil
	}, sid)

	if sid == "" {
		return kit.Page(kit.PageProps{Title: w.T("Subagents"), Close: open.Close},
			kit.Empty(kit.EmptyProps{Title: w.T("No session is open"),
				About:  w.T("Subagents belong to a session. Open a session or start a conversation, then come back here."),
				Action: &kit.Action{Title: w.T("Back to the conversation"), Run: nav.Home}}))
	}

	titles := agentsTitles(sessions)
	page := kit.PageProps{
		Title: w.T("Subagents"), Close: open.Close, Tab: tab, OnTab: setTab,
		Busy: run.Busy || (status.Loading && status.Ready) || (trees.Loading && trees.Ready) || (roster.Loading && roster.Ready),
		Tabs: []kit.Tab{
			{ID: agentsLive, Title: w.T("Current"), Count: len(items)},
			{ID: agentsSaved, Title: w.T("Saved"), Count: len(saved)},
			{ID: agentsBusy, Title: w.T("Busy sessions"), Count: len(roster.Value.GetSessions())},
		},
	}
	reread := kit.Action{Key: "R", Title: w.T("refresh"), Run: func() {
		status.Reload()
		worktrees.Reload()
		tail.Reload()
		trees.Reload()
		tree.Reload()
		roster.Reload()
	}}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("delegation") }}

	steer := func(id, goal string) {
		title, about := w.T("Steer every agent"), w.T("The agent and every subagent that works read this at their next step.")
		if id != "" {
			title, about = w.T("Steer the subagent"), w.T("The subagent working on “%s” reads this at its next step.", kit.OneLine(goal))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: title, About: about, Hint: w.T("Use the test database instead"), Action: w.T("Steer"),
				Close: close,
				Submit: func(ctx context.Context, text string) error {
					if strings.TrimSpace(text) == "" {
						return errors.New(w.T("Type what the agent should know."))
					}
					told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.SteerResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).Steer(ctx, &agentv1.SteerRequest{SessionId: sid, SubagentId: id,
							Text: strings.TrimSpace(text), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					if !told.GetQueued() {
						return errors.New(cmp.Or(told.GetReason(), w.T("No reply is running right now, so nothing can read it.")))
					}
					return nil
				}})
		})
	}
	stop := func(id, goal string, waiting bool) {
		title, action := w.T("Stop this subagent?"), w.T("Stop")
		about := w.T("It stops at its next step, its running tools are canceled, and the agent receives what it finished so far.")
		if waiting {
			title, action = w.T("Stop waiting to resume?"), w.T("Dismiss")
			about = w.T("The subagent stays stopped and will not resume automatically.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: kit.OneLine(goal), About: about, Action: action, Danger: true, Close: close,
				Run: func(ctx context.Context) error {
					told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.InterruptResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).Interrupt(ctx, &agentv1.InterruptRequest{SessionId: sid, SubagentId: id,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					if !told.GetFound() {
						return errors.New(w.T("The subagent ended already."))
					}
					status.Reload()
					return nil
				}})
		})
	}
	stopAll := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop every subagent and process?"), Action: w.T("Stop all"), Danger: true, Close: close,
				About: w.T("Every subagent in this session stops and returns what it finished so far, and every background process in the session is killed."),
				Run: func(ctx context.Context) error {
					said, err := agentsCommand(ctx, app, "/stop")
					if err == nil && strings.TrimSpace(said) != "" {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Subagents"), Text: said, Key: "agents"})
					}
					status.Reload()
					return err
				}})
		})
	}
	compare := func(first *agentv1.SpawnTree) {
		options := make([]kit.Option, 0, len(saved))
		for _, other := range saved {
			if other.GetPath() == first.GetPath() {
				continue
			}
			options = append(options, kit.Option{Value: other.GetPath(), Title: agentsTreeName(w, other),
				About: w.N(counts[other.GetPath()], "%d subagent", "%d subagents", counts[other.GetPath()])})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Compare with which reply?"), Options: options, Close: close,
				Submit: func(_ context.Context, path string) error {
					nav.Ask(func(close func()) m.Node {
						return agentsCompare(agentsCompareProps{session: sid, baseline: first.GetPath(), candidate: path, close: close})
					})
					return nil
				}})
		})
	}
	load := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Open saved subagents"), Action: w.T("Open"), Close: close,
				About: w.T("Type the path to a file with saved subagents. The server saves them in each profile's spawn-trees folder."),
				Hint:  w.T("Path to a saved file"),
				Submit: func(ctx context.Context, path string) error {
					told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.LoadTreeResponse, error) {
						return agentv1connect.NewAgentServiceClient(conn).LoadTree(ctx, &agentv1.LoadTreeRequest{Path: strings.TrimSpace(path)})
					})
					if err != nil {
						return err
					}
					nav.Ask(func(close func()) m.Node {
						return agentsTreeDialog(agentsTreeProps{path: strings.TrimSpace(path), tree: told.GetTree(), close: close})
					})
					return nil
				}})
		})
	}

	switch tab {
	case agentsSaved:
		// The tab counts the saved replies, so the note only says when the list reaches past this session.
		everyTitle := w.T("show every session")
		if every {
			everyTitle, page.Note = w.T("show this session"), w.T("from every session")
		}
		page.Actions = []kit.Action{
			{Key: "a", Title: everyTitle, Run: func() { setEvery(!every) }},
			{Key: "l", Title: w.T("open a saved file"), Run: load},
			settings, reread,
		}
		if !trees.Ready && trees.Problem == "" {
			return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
		}
		emptyAbout := w.T("When a reply that started subagents ends, the server saves them, so you can look at them again and compare two replies.")
		if every {
			emptyAbout = w.T("No session in this profile saved subagents yet. When a reply that started subagents ends, the server saves them here.")
		}
		return kit.Browse(kit.BrowseProps[*agentv1.SpawnTree]{
			Page: page, ID: "agents-saved", Items: saved, Choose: treePath,
			Chosen: func(one *agentv1.SpawnTree) { setTreeAt(one.GetPath()) },
			Empty: kit.EmptyProps{Problem: trees.Problem, Title: w.T("No saved replies yet"), About: emptyAbout,
				Action: &kit.Action{Title: w.T("Open a saved file"), Run: load}},
			Row: func(one *agentv1.SpawnTree) kit.Row {
				count := counts[one.GetPath()]
				note := w.N(count, "%d subagent", "%d subagents", count)
				if every && one.GetSessionId() != sid {
					note = w.T("%s, in %s", note, cmp.Or(titles[one.GetSessionId()], w.T("another session")))
				}
				return kit.Row{Key: one.GetPath(), Title: kit.OneLine(cmp.Or(one.GetLabel(), w.T("Subagents"))), Note: note, Plain: true,
					Badge: kit.Since(w, agentsWhen(one.GetFinished())), Group: kit.Day(w, agentsWhen(one.GetFinished())), Find: one.GetPath()}
			},
			Detail: func(one *agentv1.SpawnTree) m.Node {
				full := one
				if tree.Value.path == one.GetPath() && tree.Value.tree != nil {
					full = tree.Value.tree
				}
				rows := []m.Node{agentsTreeBody(th, w, titles, full, counts[one.GetPath()])}
				switch {
				case tree.Problem != "":
					rows = append(rows, m.Text(tree.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
				case tree.Value.path != one.GetPath():
					rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)
			},
			Actions: func(one *agentv1.SpawnTree) []kit.Action {
				return []kit.Action{
					{Key: "enter", Title: w.T("show"), Main: true, Run: func() {
						var held *agentv1.SpawnTree
						if tree.Value.path == one.GetPath() {
							held = tree.Value.tree
						}
						nav.Ask(func(close func()) m.Node {
							return agentsTreeDialog(agentsTreeProps{path: one.GetPath(), tree: held, close: close})
						})
					}},
					{Key: "v", Title: w.T("compare"), Run: func() { compare(one) },
						Off: off(len(saved) < 2, w.T("Only one reply has saved subagents so far."))},
					{Key: "c", Title: w.T("copy path"), Run: func() { clip.Copy(one.GetPath()) }},
				}
			},
		})

	case agentsBusy:
		listed := roster.Value.GetSessions()
		page.Actions = []kit.Action{reread}
		name := func(one *agentv1.RosterSession) string {
			return kit.OneLine(cmp.Or(one.GetTitle(), titles[one.GetSessionId()], w.T("Untitled")))
		}
		if !roster.Ready && roster.Problem == "" {
			return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
		}
		return kit.Browse(kit.BrowseProps[*agentv1.RosterSession]{
			Page: page, ID: "agents-busy", Items: listed, Choose: sid,
			Empty: kit.EmptyProps{Problem: roster.Problem, Title: w.T("Nothing is running in the background"),
				About: w.T("This profile's sessions that still run subagents or background commands appear here, even when no window has them open.")},
			Row: func(one *agentv1.RosterSession) kit.Row {
				parts := make([]string, 0, 2)
				if n := int(one.GetSubagents()); n > 0 {
					parts = append(parts, w.N(n, "%d subagent", "%d subagents", n))
				}
				if n := int(one.GetBackground()); n > 0 {
					parts = append(parts, w.N(n, "%d command", "%d commands", n))
				}
				row := kit.Row{Key: one.GetSessionId(), Title: name(one), Note: w.List(parts...), Busy: true}
				if one.GetSessionId() == sid {
					row.Badge = w.T("this session")
				}
				return row
			},
			Detail: func(one *agentv1.RosterSession) m.Node {
				lines := make([]m.Node, 0, len(one.GetTasks()))
				for n, task := range one.GetTasks() {
					word, tone, _ := agentsState(w, task.GetStatus())
					note := word
					if since := kit.Since(w, agentsWhen(task.GetStarted())); since != "" {
						note = w.T("%s, started %s", word, since)
					}
					lines = append(lines, m.Row(m.Props{Key: strconv.Itoa(n) + task.GetSubagentId(), Style: m.NewStyle().WPct(100).GapAll(1)},
						kit.Dot(th, tone),
						m.Text(kit.OneLine(cmp.Or(task.GetGoal(), w.T("Subagent"))), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)),
						m.Text(note, kit.Line().FGColor(th.FGSecondary)),
					))
				}
				var tasks m.Node
				if len(lines) > 0 {
					tasks = m.Col(m.Props{Style: m.NewStyle().WPct(100)}, lines...)
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, name(one), ""),
					kit.Facts([]kit.Fact{
						{Name: w.T("Subagents"), Value: agentsCount(w, int(one.GetSubagents()))},
						{Name: w.T("Commands"), Value: agentsCount(w, int(one.GetBackground()))},
					}),
					kit.Part(th, w.T("Running subagents"), tasks),
				)
			},
			Actions: func(one *agentv1.RosterSession) []kit.Action {
				id := one.GetSessionId()
				processes := kit.Action{Key: "o", Title: w.T("show its processes"), Run: func() { nav.Open("processes", "") },
					Off: off(one.GetBackground() == 0, w.T("This session runs nothing in the background."))}
				if id != sid {
					return []kit.Action{{Key: "enter", Title: w.T("open its session"), Main: true, Run: func() { nav.Session(id) }}}
				}
				// The window shows this session already, so its work is one step away here: its subagents, or its processes.
				if one.GetSubagents() == 0 && one.GetBackground() > 0 {
					processes.Key, processes.Also, processes.Main = "enter", []string{"o"}, true
					return []kit.Action{processes}
				}
				return []kit.Action{{Key: "enter", Title: w.T("show its subagents"), Main: true, Run: func() { setTab(agentsLive) }}, processes}
			},
		})
	}

	paused := status.Value.GetPaused()
	working, waiting := 0, 0
	for _, item := range items {
		switch agentsStatus(item) {
		case "running":
			working++
		case "queued":
			waiting++
		}
	}
	notes := make([]string, 0, 3)
	if working > 0 {
		notes = append(notes, w.T("%d working", working))
	}
	if waiting > 0 {
		notes = append(notes, w.T("%d waiting to start", waiting))
	}
	if paused {
		notes = append(notes, w.T("new subagents paused"))
	}
	page.Note = strings.Join(notes, ", ")
	pauseTitle := w.T("pause new")
	if paused {
		pauseTitle = w.T("allow new")
	}
	// Stopping everything also kills the session's background commands, which the busy sessions count.
	background := false
	for _, one := range roster.Value.GetSessions() {
		background = background || one.GetSessionId() == sid && one.GetBackground() > 0
	}
	idle := w.T("No reply is running right now, so nothing can read it.")
	page.Actions = []kit.Action{
		{Key: "space", Title: pauseTitle, Run: func() {
			run.Do(w.T("Subagents"), func(ctx context.Context, conn core.Conn) error {
				_, err := agentv1connect.NewAgentServiceClient(conn).Pause(ctx, &agentv1.PauseRequest{SessionId: sid, Paused: !paused})
				return err
			}, status.Reload)
		}},
		{Key: "M", Title: w.T("steer all"), Off: off(!busy, idle), Run: func() { steer("", "") }},
		{Key: "X", Title: w.T("stop all"), Danger: true, Run: stopAll,
			Off: off(!busy && working == 0 && waiting == 0 && !background, w.T("No subagent or background command runs in this session."))},
		settings, reread,
	}
	limits := ""
	if depth, wide := status.Value.GetMaxSpawnDepth(), status.Value.GetMaxConcurrentChildren(); depth > 0 && wide > 0 {
		limits = w.T("Subagents nest up to %d deep, with at most %d working at once.", depth, wide)
	}
	if !settled || (!status.Ready && status.Problem == "") {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	}
	// With saved replies, the way on from an empty list is to look at them, and without, to the settings that shape delegation.
	emptyAction := &kit.Action{Title: w.T("Subagent settings"), Run: settings.Run}
	if len(saved) > 0 {
		emptyAction = &kit.Action{Title: w.T("Show saved replies"), Run: func() { setTab(agentsSaved) }}
	}
	return kit.Browse(kit.BrowseProps[agentsItem]{
		Page: page, ID: "agents-live", Items: items, Choose: chosen.key,
		Chosen: func(item agentsItem) { setSubAt(item.key) },
		Empty: kit.EmptyProps{Problem: status.Problem, Title: w.T("No subagents are running"),
			About:  strings.TrimSpace(w.T("The agent starts subagents to work on parts of a task at the same time. They appear here while they work.") + " " + limits),
			Action: emptyAction},
		Row: func(item agentsItem) kit.Row { return agentsRow(w, item) },
		Detail: func(item agentsItem) m.Node {
			var told *agentv1.TailResponse
			if tail.Value.id == agentsID(item) && agentsID(item) != "" {
				told = tail.Value.told
			}
			return agentsDetail(th, w, item, told, worktrees.Value.GetWorktrees(), status.Value.GetMaxSpawnDepth())
		},
		Actions: func(item agentsItem) []kit.Action {
			if item.failed != nil {
				return []kit.Action{{Key: "c", Title: w.T("copy error"), Run: func() { clip.Copy(item.failed.GetError()) }}}
			}
			id, goal, state := agentsID(item), agentsGoal(w, item), agentsStatus(item)
			var told *agentv1.TailResponse
			if tail.Value.id == id && id != "" {
				told = tail.Value.told
			}
			child := cmp.Or(item.live.GetSessionId(), told.GetChildSessionId())
			working := state == "running"
			stoppable := working || state == "queued" || item.wait != nil
			output := told.GetText()
			return []kit.Action{
				{Key: "enter", Title: w.T("open its session"), Main: true, Off: off(child == "", w.T("This subagent does not have its own session yet.")),
					Run: func() { nav.Session(child) }},
				{Key: "m", Title: w.T("steer"), Run: func() { steer(id, goal) },
					Off: off(!working || (item.live != nil && !item.live.GetSteering()), w.T("Only a running subagent that is not finishing can be steered."))},
				{Key: "x", Title: w.T("stop"), Danger: true, Run: func() { stop(id, goal, item.wait != nil && !working) },
					Off: off(!stoppable || id == "", w.T("The subagent ended already."))},
				{Key: "o", Title: w.T("output"), Off: off(!told.GetAvailable() || strings.TrimSpace(output) == "", w.T("This subagent wrote no output yet.")),
					Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Show(kit.ShowProps{Title: kit.OneLine(goal), Text: output, Close: close})
						})
					}},
				{Key: "c", Title: w.T("copy output"), Off: off(strings.TrimSpace(cmp.Or(output, item.sub.GetSummary())) == "", w.T("This subagent wrote no output yet.")),
					Run: func() { clip.Copy(cmp.Or(output, item.sub.GetSummary())) }},
			}
		},
	})
})

// agentsItems returns the list of running subagents: the reply's fan-out as a tree, then the subagents the server still runs from
// earlier replies, the ones that wait to resume, and the background tasks that failed.
func agentsItems(w *lang.Language, fan []*agentv1.Subagent, status *agentv1.SubagentsResponse) []agentsItem {
	live := map[string]*agentv1.LiveSubagent{}
	for _, one := range status.GetSubagents() {
		live[one.GetId()] = one
	}
	waits := map[string]*agentv1.WaitingSubagent{}
	for _, one := range status.GetWaiting() {
		waits[one.GetId()] = one
	}
	order, levels := agentsTree(fan)
	seen := map[string]bool{}
	items := make([]agentsItem, 0, len(order)+len(status.GetSubagents())+len(status.GetWaiting())+len(status.GetFailed()))
	for n, sub := range order {
		key := agentsKey(sub)
		seen[key] = true
		item := agentsItem{key: key, level: levels[n], sub: sub}
		if id := sub.GetId(); id != "" {
			item.live, item.wait = live[id], waits[id]
		}
		items = append(items, item)
	}
	var more []agentsItem
	for _, one := range status.GetSubagents() {
		if !seen[one.GetId()] {
			seen[one.GetId()] = true
			more = append(more, agentsItem{key: one.GetId(), level: int(one.GetDepth()), group: w.T("Also running"), live: one,
				wait: waits[one.GetId()]})
		}
	}
	for _, one := range status.GetWaiting() {
		if !seen[one.GetId()] {
			seen[one.GetId()] = true
			more = append(more, agentsItem{key: one.GetId(), group: w.T("Waiting to resume"), wait: one})
		}
	}
	for n, one := range status.GetFailed() {
		key := "failed:" + one.GetDelegationId() + ":" + strconv.Itoa(int(one.GetTaskIndex())) + ":" + strconv.Itoa(n)
		more = append(more, agentsItem{key: key, group: w.T("Failed in the background"), failed: one})
	}
	if len(more) > 0 {
		for n := range items {
			items[n].group = w.T("This reply")
		}
	}
	return append(items, more...)
}

// agentsRow says how one row in the list of running subagents reads: its goal, what it does or how it ended, and how long it worked.
func agentsRow(w *lang.Language, item agentsItem) kit.Row {
	if item.failed != nil {
		failed := item.failed
		word, _, _ := agentsState(w, failed.GetStatus())
		return kit.Row{Key: item.key, Title: kit.OneLine(cmp.Or(failed.GetGoal(), w.T("Subagent"))), Note: cmp.Or(kit.OneLine(failed.GetError()), word),
			Tone: core.ToneError, Group: item.group, Badge: kit.Since(w, agentsWhen(failed.GetCompleted()))}
	}
	state := agentsStatus(item)
	word, tone, working := agentsState(w, state)
	note := word
	if doing := agentsDoing(item); doing != "" {
		note = doing
	}
	badge := ""
	switch {
	case item.sub.GetDurationSeconds() > 0:
		badge = kit.Took(time.Duration(item.sub.GetDurationSeconds() * float64(time.Second)))
	case working:
		if started := agentsWhen(cmp.Or(item.sub.GetStarted(), item.live.GetStarted())); !started.IsZero() {
			badge = kit.Took(time.Since(started))
		}
	}
	return kit.Row{Key: item.key, Title: kit.OneLine(agentsGoal(w, item)), Note: note, Badge: badge, Tone: tone, Busy: working, Group: item.group,
		Depth: item.level, Dim: state == "queued", Find: agentsID(item) + " " + item.sub.GetModel()}
}

// agentsDetail draws one row in the list of running subagents, what it is and how it does: its facts, its current step, what it
// changed, and the output it wrote so far.
func agentsDetail(th m.Theme, w *lang.Language, item agentsItem, told *agentv1.TailResponse, trees []*agentv1.SessionWorktree,
	deepest int32) m.Node {
	if item.failed != nil {
		failed := item.failed
		word, tone, _ := agentsState(w, failed.GetStatus())
		return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Heading(th, kit.OneLine(cmp.Or(failed.GetGoal(), w.T("Subagent"))), failed.GetError()),
			kit.Facts([]kit.Fact{
				{Name: w.T("State"), Value: word, Tone: tone},
				{Name: w.T("Task"), Value: w.Number(failed.GetTaskIndex() + 1)},
				{Name: w.T("Started"), Value: agentsAt(w, failed.GetDispatched())},
				{Name: w.T("Ended"), Value: agentsAt(w, failed.GetCompleted())},
				{Name: w.T("Task call"), Value: failed.GetDelegationId(), Code: true},
			}),
		)
	}
	sub, live, wait := item.sub, item.live, item.wait
	state := agentsStatus(item)
	word, tone, working := agentsState(w, state)
	about := cmp.Or(sub.GetFailureWords(), wait.GetNote())
	took := ""
	switch {
	case sub.GetDurationSeconds() > 0:
		took = kit.Took(time.Duration(sub.GetDurationSeconds() * float64(time.Second)))
	case working:
		if started := agentsWhen(cmp.Or(sub.GetStarted(), live.GetStarted())); !started.IsZero() {
			took = kit.Took(time.Since(started))
		}
	}
	task := ""
	if count := cmp.Or(sub.GetTaskCount(), live.GetTaskCount()); count > 1 {
		task = w.T("%d of %d", cmp.Or(sub.GetTaskIndex(), live.GetTaskIndex())+1, count)
	}
	level := ""
	if depth := cmp.Or(sub.GetDepth(), live.GetDepth()); depth > 0 || deepest > 0 {
		level = w.Number(depth + 1)
		if deepest > 0 {
			level = w.T("%d of at most %d", depth+1, deepest)
		}
	}
	role := sub.GetRole()
	switch role {
	case "orchestrator":
		role = w.T("Starts its own subagents")
	case "leaf":
		role = w.T("Works alone")
	}
	tokens := ""
	if in, out := sub.GetInputTokens(), sub.GetOutputTokens(); in+out > 0 {
		tokens = w.T("%s in, %s out", kit.Short(in), kit.Short(out))
		if thought := sub.GetReasoningTokens(); thought > 0 {
			tokens = w.T("%s in, %s out, %s reasoning", kit.Short(in), kit.Short(out), kit.Short(thought))
		}
	}
	steering := ""
	if working && live != nil {
		steering = w.T("No, it is finishing")
		if live.GetSteering() {
			steering = w.T("Yes")
		}
	}
	tools := cmp.Or(sub.GetToolCount(), live.GetToolCount())
	child := cmp.Or(live.GetSessionId(), told.GetChildSessionId())
	facts := kit.Facts([]kit.Fact{
		{Name: w.T("State"), Value: word, Tone: tone},
		{Name: w.T("Model"), Value: cmp.Or(sub.GetModel(), live.GetModel(), wait.GetModel())},
		{Name: w.T("Role"), Value: role},
		{Name: w.T("Task"), Value: task},
		{Name: w.As("depth", "Level"), Value: level},
		{Name: w.As("duration", "Worked"), Value: took},
		{Name: w.T("Tool calls"), Value: agentsCount(w, int(tools))},
		{Name: w.T("Model calls"), Value: agentsCount(w, int(sub.GetApiCalls()))},
		{Name: w.T("Tokens"), Value: tokens},
		{Name: w.T("Cost"), Value: kit.Cost(sub.GetCost())},
		{Name: w.T("Started"), Value: agentsAt(w, cmp.Or(sub.GetStarted(), live.GetStarted()))},
		{Name: w.T("Takes steering"), Value: steering},
		{Name: w.T("Session"), Value: child, Code: true},
		{Name: w.T("ID"), Value: agentsID(item), Code: true},
	})

	var doing m.Node
	if working {
		doing = kit.Quiet(th, cmp.Or(strings.TrimSpace(sub.GetTool()+" "+sub.GetPreview()), sub.GetText(), live.GetLastTool()))
	}
	recent := make([]m.Node, 0, len(sub.GetOutputTail()))
	for _, out := range sub.GetOutputTail() {
		tone := core.ToneInfo
		if out.GetError() {
			tone = core.ToneError
		}
		recent = append(recent, kit.Items(th, tone, strings.TrimSpace(kit.OneLine(out.GetTool())+": "+kit.OneLine(out.GetPreview()))))
	}
	var recentNode m.Node
	if len(recent) > 0 {
		recentNode = m.Col(m.Props{Style: m.NewStyle().WPct(100)}, recent...)
	}
	var tree m.Node
	for _, one := range trees {
		if one.GetSubagentId() != "" && (one.GetSubagentId() == child || one.GetSubagentId() == agentsID(item)) {
			tree = kit.Facts([]kit.Fact{
				{Name: w.T("Folder"), Value: kit.Tilde(one.GetPath()), Code: true},
				{Name: w.T("Branch"), Value: one.GetBranch(), Code: true},
				{Name: w.T("Repository"), Value: kit.Tilde(one.GetRepo()), Code: true},
			})
		}
	}
	var resume m.Node
	if wait != nil {
		attempts := ""
		if wait.GetAttempts() > 0 {
			attempts = w.Number(wait.GetAttempts())
		}
		resume = kit.Facts([]kit.Fact{
			{Name: w.T("Why"), Value: wait.GetNote()},
			{Name: w.T("Next try"), Value: cmp.Or(agentsAt(w, wait.GetNextAttempt()), w.T("When the server starts again"))},
			{Name: w.T("Tries so far"), Value: attempts},
			{Name: w.T("Gives up"), Value: agentsAt(w, wait.GetGivesUp())},
		})
	}
	var output m.Node
	if told.GetAvailable() && strings.TrimSpace(told.GetText()) != "" {
		lines := strings.Split(strings.TrimRight(kit.Clean(told.GetText()), "\n"), "\n")
		stream := m.Stream(m.StreamProps{ID: "agents-tail", Lines: lines, SoftWrap: true,
			Style: m.NewStyle().WPct(100).H(max(3, min(len(lines)+1, 14)))})
		if told.GetTruncated() {
			output = m.Col(m.Props{Style: m.NewStyle().WPct(100)}, kit.Quiet(th, w.T("Only the end of the output shows here.")), stream)
		} else {
			output = stream
		}
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(agentsGoal(w, item)), about),
		facts,
		kit.Part(th, w.T("Doing now"), doing),
		kit.Part(th, w.T("Summary"), kit.Prose(sub.GetSummary())),
		kit.Part(th, w.T("Recent tools"), recentNode),
		kit.Part(th, w.T("Changed files"), agentsFiles(th, w, sub.GetFilesWritten())),
		kit.Part(th, w.T("Read files"), agentsFiles(th, w, sub.GetFilesRead())),
		kit.Part(th, w.T("Worktree"), tree),
		kit.Part(th, w.T("Waiting to resume"), resume),
		kit.Part(th, w.T("Output so far"), output),
	)
}

// agentsFiles draws file paths as a list: the first twelve, then a count for the rest.
func agentsFiles(th m.Theme, w *lang.Language, paths []string) m.Node {
	if len(paths) == 0 {
		return nil
	}
	shown := make([]string, 0, 13)
	for n, path := range paths {
		if n == 12 {
			shown = append(shown, w.T("and %d more", len(paths)-12))
			break
		}
		shown = append(shown, kit.Tilde(path))
	}
	return kit.Items(th, core.ToneInfo, shown...)
}

// agentsTreeBody draws a saved fan-out: when it ran, what it took, and its subagents as a tree.
func agentsTreeBody(th m.Theme, w *lang.Language, titles map[string]string, tree *agentv1.SpawnTree, count int) m.Node {
	started, finished := agentsWhen(tree.GetStarted()), agentsWhen(tree.GetFinished())
	took := ""
	if !started.IsZero() && !finished.IsZero() && finished.After(started) {
		took = kit.Took(finished.Sub(started))
	}
	tools, tokens, cost := 0, int64(0), 0.0
	for _, sub := range tree.GetSubagents() {
		tools += int(sub.GetToolCount())
		tokens += sub.GetInputTokens() + sub.GetOutputTokens()
		cost += sub.GetCost()
	}
	if count == 0 {
		count = len(tree.GetSubagents())
	}
	session := ""
	if id := tree.GetSessionId(); id != "" {
		session = cmp.Or(titles[id], id)
	}
	tokenText := ""
	if tokens > 0 {
		tokenText = kit.Short(tokens)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(cmp.Or(tree.GetLabel(), w.T("Subagents"))), agentsAt(w, tree.GetFinished())),
		kit.Facts([]kit.Fact{
			{Name: w.T("Subagents"), Value: agentsCount(w, count)},
			{Name: w.T("Started"), Value: agentsAt(w, tree.GetStarted())},
			{Name: w.T("Took"), Value: took},
			{Name: w.T("Tool calls"), Value: agentsCount(w, tools)},
			{Name: w.T("Tokens"), Value: tokenText},
			{Name: w.T("Cost"), Value: kit.Cost(cost)},
			{Name: w.T("Session"), Value: session},
			{Name: w.T("File"), Value: kit.Tilde(tree.GetPath()), Code: true},
		}),
		kit.Part(th, w.T("Subagents"), agentsTreeRows(th, w, tree.GetSubagents())),
	)
}

// agentsTreeRows draws a fan-out's subagents as a tree: each one under the one that started it, with its mark, its goal and how it
// did.
func agentsTreeRows(th m.Theme, w *lang.Language, subs []*agentv1.Subagent) m.Node {
	order, levels := agentsTree(subs)
	rows := make([]m.Node, 0, len(order))
	for n, sub := range order {
		word, tone, _ := agentsState(w, agentsStatus(agentsItem{sub: sub}))
		rows = append(rows, m.Row(m.Props{Key: strconv.Itoa(n) + ":" + agentsKey(sub),
			Style: m.NewStyle().WPct(100).GapAll(1).PadTRBL(0, 0, 0, 2*min(levels[n], 6))},
			kit.Dot(th, tone),
			m.Text(kit.OneLine(cmp.Or(sub.GetGoal(), w.T("Subagent"))), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)),
			m.Text(word, kit.Line().FGColor(th.FGSecondary)),
		))
	}
	if len(rows) == 0 {
		return nil
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// agentsTreeProps configure the dialog that shows one saved fan-out.
type agentsTreeProps struct {
	// path is where the fan-out is saved
	path string
	// tree is the fan-out when the view read it already, nil to read it from path
	tree *agentv1.SpawnTree
	// close closes the dialog
	close func()
}

// agentsTreeDialog shows one saved fan-out in a dialog: when it ran, what it took, and its subagents as a tree.
var agentsTreeDialog = m.Component(func(c *m.Ctx, p agentsTreeProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	sessions := m.UseStore(c, app.Sessions)
	loaded := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.SpawnTree, error) {
		if p.tree != nil {
			return p.tree, nil
		}
		told, err := agentv1connect.NewAgentServiceClient(conn).LoadTree(ctx, &agentv1.LoadTreeRequest{Path: p.path})
		return told.GetTree(), err
	}, nil, p.path)
	var body m.Node
	switch {
	case loaded.Problem != "":
		body = m.Text(loaded.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case !loaded.Ready:
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	default:
		body = agentsTreeBody(th, w, agentsTitles(sessions), loaded.Value, 0)
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Saved subagents"), Width: kit.DialogWidth(win.W, 100), OnClose: p.close},
		m.ScrollView(m.ScrollViewProps{ID: "agents-tree", Focusable: true, AutoFocus: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-10))},
			body))
})

// agentsCompareProps configure the dialog that compares two saved fan-outs.
type agentsCompareProps struct {
	// session is the session that holds the saved fan-outs
	session string
	// baseline and candidate are the fan-outs to compare, each a saved file or the place of a reply counted back from the last one
	baseline, candidate string
	// close closes the dialog
	close func()
}

// agentsCompare shows two saved fan-outs side by side in a dialog: each measure in both and how it changed, then both trees.
var agentsCompare = m.Component(func(c *m.Ctx, p agentsCompareProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	told := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.CompareTreesResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).CompareTrees(ctx, &agentv1.CompareTreesRequest{SessionId: p.session,
			Baseline: p.baseline, Candidate: p.candidate})
	}, nil, p.session, p.baseline, p.candidate)
	var body m.Node
	switch {
	case told.Problem != "":
		body = m.Text(told.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case !told.Ready:
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	default:
		cell := func(text string, ink m.Color, width int) m.Node {
			return m.Text(text, kit.Line().W(width).FGColor(ink).AlignText(m.TextRight))
		}
		rows := []m.Node{m.Row(m.Props{Key: "head", Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text("", kit.Line().Flex(1).MinW(12)),
			cell(w.As("comparison", "First"), th.FGSecondary, 12), cell(w.T("Second"), th.FGSecondary, 12), cell(w.As("comparison", "Change"), th.FGSecondary, 12),
		)}
		for _, metric := range told.Value.GetMetrics() {
			change := w.T("same")
			ink := th.FGSecondary
			switch {
			case metric.GetChange() > 0:
				change, ink = "+"+w.Number(metric.GetChange()), th.FGHighlight
			case metric.GetChange() < 0:
				change, ink = "-"+w.Number(-metric.GetChange()), th.FGHighlight
			}
			rows = append(rows, m.Row(m.Props{Key: metric.GetName(), Style: m.NewStyle().WPct(100).GapAll(2)},
				m.Text(cmp.Or(metric.GetTitle(), metric.GetName()), kit.Line().Flex(1).MinW(12).FGColor(th.FGSecondary)),
				cell(w.Number(metric.GetBaseline()), th.FG, 12), cell(w.Number(metric.GetCandidate()), th.FG, 12), cell(change, ink, 12),
			))
		}
		first, second := told.Value.GetBaseline(), told.Value.GetCandidate()
		body = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...),
			kit.Part(th, w.T("First: %s", agentsTreeName(w, first)), agentsTreeRows(th, w, first.GetSubagents())),
			kit.Part(th, w.T("Second: %s", agentsTreeName(w, second)), agentsTreeRows(th, w, second.GetSubagents())),
		)
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Compare two replies"), Width: kit.DialogWidth(win.W, 100), OnClose: p.close},
		m.ScrollView(m.ScrollViewProps{ID: "agents-compare", Focusable: true, AutoFocus: true,
			Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-10))}, body))
})

// agentsTree orders a fan-out as a tree: each subagent after the one that started it, and siblings by depth and task index. It
// returns the subagents with how deep each sits.
func agentsTree(fan []*agentv1.Subagent) ([]*agentv1.Subagent, []int) {
	known := map[string]bool{}
	for _, sub := range fan {
		if id := sub.GetId(); id != "" {
			known[id] = true
		}
	}
	children := map[string][]*agentv1.Subagent{}
	for _, sub := range fan {
		parent := sub.GetParentId()
		if !known[parent] || parent == sub.GetId() {
			parent = ""
		}
		children[parent] = append(children[parent], sub)
	}
	for _, kids := range children {
		slices.SortStableFunc(kids, func(a, b *agentv1.Subagent) int {
			return cmp.Or(cmp.Compare(a.GetDepth(), b.GetDepth()), cmp.Compare(a.GetTaskIndex(), b.GetTaskIndex()))
		})
	}
	order := make([]*agentv1.Subagent, 0, len(fan))
	levels := make([]int, 0, len(fan))
	placed := map[string]bool{}
	var walk func(parent string, level int)
	walk = func(parent string, level int) {
		for _, sub := range children[parent] {
			key := agentsKey(sub)
			if placed[key] {
				continue
			}
			placed[key] = true
			order, levels = append(order, sub), append(levels, level)
			if id := sub.GetId(); id != "" {
				walk(id, level+1)
			}
		}
	}
	walk("", 0)
	for _, sub := range fan {
		if !placed[agentsKey(sub)] {
			placed[agentsKey(sub)] = true
			order, levels = append(order, sub), append(levels, int(sub.GetDepth()))
		}
	}
	return order, levels
}

// agentsKey returns what tells one subagent in a fan-out from the others: its ID, and before it gets an ID, its task call and its
// place in that call.
func agentsKey(sub *agentv1.Subagent) string {
	if id := sub.GetId(); id != "" {
		return id
	}
	return sub.GetDelegationId() + ":" + strconv.Itoa(int(sub.GetTaskIndex()))
}

// agentsID returns a row's subagent ID. A failed background task never gets an ID, and a subagent gets its ID once it starts.
func agentsID(item agentsItem) string {
	return cmp.Or(item.sub.GetId(), item.live.GetId(), item.wait.GetId())
}

// agentsGoal returns a row's goal, and the word Subagent while the server has not sent a goal.
func agentsGoal(w *lang.Language, item agentsItem) string {
	return cmp.Or(item.sub.GetGoal(), item.live.GetGoal(), item.wait.GetGoal(), item.failed.GetGoal(), w.T("Subagent"))
}

// agentsStatus returns a row's status in the server's spelling. A subagent without a status yet gets the status its last event kind
// implies.
func agentsStatus(item agentsItem) string {
	switch {
	case item.sub != nil && item.sub.GetStatus() != "":
		return item.sub.GetStatus()
	case item.sub != nil:
		switch item.sub.GetKind() {
		case "spawn_requested":
			return "queued"
		case "complete":
			return "completed"
		}
		return "running"
	case item.live != nil:
		return item.live.GetStatus()
	case item.wait != nil:
		return "waiting"
	}
	return item.failed.GetStatus()
}

// agentsDoing returns a row's current step or how it ended, in one line, empty when only its state says something.
func agentsDoing(item agentsItem) string {
	sub := item.sub
	switch {
	case agentsStatus(item) == "running" && sub.GetTool() != "":
		return kit.OneLine(sub.GetTool() + " " + sub.GetPreview())
	case agentsStatus(item) == "running":
		return kit.OneLine(cmp.Or(sub.GetText(), item.live.GetLastTool()))
	case sub.GetFailureWords() != "":
		return kit.OneLine(sub.GetFailureWords())
	case item.wait != nil:
		return kit.OneLine(item.wait.GetNote())
	}
	return ""
}

// agentsState says how a subagent with a status does: a few words, its mark's tone, and whether it works at the moment.
func agentsState(w *lang.Language, status string) (string, core.Tone, bool) {
	switch status {
	case "running":
		return w.T("working"), core.ToneInfo, true
	case "queued":
		return w.T("waiting to start"), core.ToneInfo, false
	case "completed":
		return w.T("done"), core.ToneGood, false
	case "failed", "error":
		return w.T("failed"), core.ToneError, false
	case "timeout":
		return w.T("ran out of time"), core.ToneError, false
	case "interrupted":
		return w.T("stopped"), core.ToneWarn, false
	case "waiting":
		return w.T("waiting to resume"), core.ToneWarn, false
	}
	return status, core.ToneInfo, false
}

// agentsShape returns a mark that changes when a subagent joins or leaves the fan-out or changes its status, so the reads that
// follow the fan-out run again.
func agentsShape(fan []*agentv1.Subagent) string {
	var mark strings.Builder
	for _, sub := range fan {
		mark.WriteString(agentsKey(sub))
		mark.WriteByte('=')
		mark.WriteString(sub.GetStatus())
		mark.WriteByte(';')
	}
	return mark.String()
}

// agentsPulse returns a mark that changes with each step a subagent takes, so its output gets read again after each step.
func agentsPulse(sub *agentv1.Subagent) string {
	return strings.Join([]string{sub.GetStatus(), strconv.Itoa(int(sub.GetToolCount())), sub.GetTool(), sub.GetPreview(), sub.GetText(),
		strconv.FormatInt(sub.GetOutputTokens(), 10), strconv.Itoa(len(sub.GetOutputTail()))}, "\x00")
}

// agentsWork returns a mark that changes when one of the profile's sessions starts or ends a reply, so the busy sessions get read
// again.
func agentsWork(sessions core.Sessions) string {
	ids := make([]string, 0, len(sessions.Live))
	for id, live := range sessions.Live {
		if live.GetBusy() {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}

// agentsTitles returns the title of every session the window lists, by session ID.
func agentsTitles(sessions core.Sessions) map[string]string {
	titles := make(map[string]string, len(sessions.Rows))
	for _, session := range sessions.Rows {
		titles[session.GetId()] = kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview()))
	}
	return titles
}

// agentsTreeName returns how a saved fan-out reads in a list: its label and when it was saved.
func agentsTreeName(w *lang.Language, tree *agentv1.SpawnTree) string {
	name := kit.OneLine(cmp.Or(tree.GetLabel(), w.T("Subagents")))
	if at := agentsAt(w, tree.GetFinished()); at != "" {
		return w.T("%s, %s", name, at)
	}
	return name
}

// agentsCount returns a count as a number, and nothing when the count is zero.
func agentsCount(w *lang.Language, n int) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}

// agentsWhen returns the time a timestamp gives in this computer's time zone, and the zero time without a timestamp.
func agentsWhen(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// agentsAt returns the date and time a timestamp gives in the window's language, and nothing without a timestamp.
func agentsAt(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return w.When(kit.At(at))
}

// agentsCommand runs one slash command line in the shown session and returns what it said, and an error with its words when it did
// not run.
func agentsCommand(ctx context.Context, app *core.App, line string) (string, error) {
	answer, err := app.Run(ctx, line)
	if err != nil {
		return "", err
	}
	if answer.GetOutcome() != "ran" {
		return "", errors.New(cmp.Or(answer.GetOutput(), line))
	}
	return answer.GetOutput(), nil
}
