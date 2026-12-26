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

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	loopsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// controlView is the view that lists what runs the shown session automatically: its goal, the condition the goal waits on, and its loop
// and heartbeat.
func controlView() View {
	return View{
		Target: "control", Also: []string{"loop", "heartbeat", "hb"}, Title: "Automations",
		About: "The goal, loop and heartbeat that wake this session automatically, and what the goal waits for", Group: GroupSession,
		Words:  "automation loop heartbeat schedule recurring idle wake goal wait barrier controls",
		Render: func(open Open) m.Node { return controlPage(open) },
	}
}

// The automation kinds the loops service sets, in the server's spelling.
const (
	controlLoop      = "loop"
	controlHeartbeat = "heartbeat"
)

// controlGoal is the goal row's key in the view.
const controlGoal = "goal"

// controlItem is one row in the view: the session's goal, or one of its automations.
type controlItem struct {
	// key tells the row from every other row
	key string
	// goal is the session's goal and wait the condition it waits on, and an automation row leaves both nil
	goal *agentv1.Goal
	wait *agentv1.WaitBarrier
	// auto is the automation, and the goal row leaves it nil
	auto *agentv1.Automation
}

// controlFocus returns the initial automation filter and selected row from the command name and argument that opened the view.
func controlFocus(name, argument string) (filter, focus string) {
	called := strings.ToLower(strings.TrimSpace(name))
	if called == "hb" {
		called = controlHeartbeat
	}
	arg := strings.ToLower(strings.TrimSpace(argument))
	if arg == "hb" {
		arg = controlHeartbeat
	}
	if called == controlLoop || called == controlHeartbeat {
		filter = called
	}
	switch arg {
	case controlGoal, controlLoop, controlHeartbeat:
		return filter, arg
	}
	return filter, filter
}

// controlPage draws the shown session's goal and automations live from the server, and pauses, resumes, wakes, changes and stops
// them. It also sets a loop, a heartbeat or a goal.
var controlPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown := m.UseStore(c, app.Shown)
	initFilter, initFocus := controlFocus(open.Name, open.Argument)
	filter, setFilter := m.UseState(c, initFilter)
	picked, setPicked := m.UseState(c, initFocus)
	sid := shown.ID
	var live *agentv1.SessionControl
	if shown.T != nil {
		live = shown.T.Control()
	}
	base := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.ControlsResponse, error) {
		if sid == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).Controls(ctx, &agentv1.ControlsRequest{SessionId: sid})
	}, nil, sid, live.GetRevision())
	control := live
	if control == nil {
		control = base.Value.GetControl()
	}
	revision := control.GetRevision()
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*loopsv1.StatusResponse, error) {
		if sid == "" {
			return nil, nil
		}
		return loopsv1connect.NewLoopsServiceClient(conn).Status(ctx, &loopsv1.LoopRequest{Session: sid})
	}, nil, sid, revision)
	loops := map[string]*loopsv1.Loop{}
	for _, loop := range status.Value.GetLoops() {
		loops[loop.GetKind()] = loop
	}

	items := make([]controlItem, 0, len(control.GetAutomations())+1)
	if goal := control.GetGoal(); goal != nil {
		items = append(items, controlItem{key: controlGoal, goal: goal, wait: control.GetWait()})
	}
	for n, auto := range control.GetAutomations() {
		key := auto.GetKind()
		if slices.ContainsFunc(items, func(item controlItem) bool { return item.key == key }) {
			key += ":" + strconv.Itoa(n)
		}
		items = append(items, controlItem{key: key, auto: auto})
	}
	reload := func() {
		base.Reload()
		status.Reload()
	}
	ask := func(ctx context.Context, conn core.Conn, action, text string, index int, expected string) (string, error) {
		told, err := agentv1connect.NewAgentServiceClient(conn).Control(ctx, &agentv1.ControlRequest{SessionId: sid, Action: action, Text: text,
			Index: int32(index), ExpectedRevision: expected, RequestId: uuid.NewString()})
		if err != nil {
			return "", err
		}
		base.Reload()
		return told.GetSaid(), nil
	}
	call := func(action string) func(ctx context.Context, text string, index int) (string, error) {
		return func(ctx context.Context, text string, index int) (string, error) {
			return core.Call(app, func(ctx context.Context, conn core.Conn) (string, error) {
				return ask(ctx, conn, action, text, index, "")
			})
		}
	}
	do := func(action string) {
		run.Do(w.T("Automations"), func(ctx context.Context, conn core.Conn) error {
			said, err := ask(ctx, conn, action, "", 0, revision)
			if err == nil {
				controlSaid(app, said)
			}
			return err
		})
	}
	var goal *agentv1.Goal
	if len(items) > 0 {
		goal = items[0].goal
	}
	present := func(kind string) *agentv1.Automation {
		for _, item := range items {
			if item.auto.GetKind() == kind {
				return item.auto
			}
		}
		return nil
	}
	add := func() {
		// A kind the session has already is marked in use, and its description says that a new one takes its place.
		goalAbout := w.T("Keeps the agent working across replies until a judge model finds it met.")
		loopAbout, beatAbout := w.T("Runs a prompt again and again on a schedule."), w.T("Runs a prompt whenever the session sits idle for a while.")
		loopBadge, beatBadge, goalBadge := "", "", ""
		if present(controlLoop) != nil {
			loopBadge, loopAbout = w.T("in use"), loopAbout+" "+w.T("A new loop replaces this session's loop.")
		}
		if present(controlHeartbeat) != nil {
			beatBadge, beatAbout = w.T("in use"), beatAbout+" "+w.T("A new heartbeat replaces this session's heartbeat.")
		}
		if goalsHeld(goal) {
			goalBadge, goalAbout = w.T("in use"), goalAbout+" "+w.T("A new goal replaces this session's goal.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("What should run automatically?"), Close: close,
				Options: []kit.Option{
					{Value: controlGoal, Title: w.T("Goal"), About: goalAbout, Badge: goalBadge},
					{Value: controlLoop, Title: w.T("Loop"), About: loopAbout, Badge: loopBadge},
					{Value: controlHeartbeat, Title: w.T("Heartbeat"), About: beatAbout, Badge: beatBadge},
				},
				Submit: func(_ context.Context, kind string) error {
					switch kind {
					case controlGoal:
						goalsSetGoal(app, nav, w, sid, goal, "", false, false, reload)
					case controlLoop:
						controlSetLoop(app, nav, w, sid, nil, nil, reload)
					case controlHeartbeat:
						controlSetHeartbeat(app, nav, w, sid, nil, nil, reload)
					}
					return nil
				}})
		})
	}

	addFor := add
	switch filter {
	case controlLoop:
		addFor = func() {
			controlSetLoop(app, nav, w, sid, present(controlLoop), loops[controlLoop].GetWritable(), reload)
		}
	case controlHeartbeat:
		addFor = func() {
			controlSetHeartbeat(app, nav, w, sid, present(controlHeartbeat), loops[controlHeartbeat].GetWritable(), reload)
		}
	}
	actions := []kit.Action{
		{Key: "n", Title: w.T("new"), Run: addFor},
	}
	if filter != "" {
		actions = append(actions, kit.Action{Key: "a", Title: w.T("show all"), Run: func() { setFilter("") }})
	}
	actions = append(actions, kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("loops") }})
	page := kit.PageProps{Title: w.T("Automations"), Close: open.Close, Busy: run.Busy || (base.Loading && base.Ready),
		Actions: actions}
	if sid == "" {
		page.Actions = nil
		return kit.Page(page, kit.Empty(kit.EmptyProps{Title: w.T("No session is open"),
			About:  w.T("A goal, loop, or heartbeat runs a session automatically. Open a session or start a conversation first."),
			Action: &kit.Action{Title: w.T("Back to the conversation"), Run: nav.Home}}))
	}
	var notes []string
	if filter != "" {
		notes = append(notes, controlKind(w, filter))
	}
	if updated := agentsWhen(control.GetUpdated()); !updated.IsZero() {
		notes = append(notes, w.T("changed %s", kit.Since(w, updated)))
	}
	page.Note = strings.Join(notes, "  ·  ")
	if control == nil && !base.Ready && base.Problem == "" {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	}
	shownItems := items
	if filter != "" {
		shownItems = make([]controlItem, 0, len(items))
		for _, item := range items {
			if item.auto.GetKind() == filter {
				shownItems = append(shownItems, item)
			}
		}
	}
	empty := kit.EmptyProps{Problem: base.Problem, Title: w.T("No automation runs this session yet"),
		About:  w.T("A goal keeps the agent working across replies, a loop runs a prompt repeatedly on a schedule, and a heartbeat runs one whenever the session sits idle."),
		Action: &kit.Action{Title: w.T("Add one"), Run: add}}
	switch filter {
	case controlLoop:
		empty.Title = w.T("No loop runs this session yet")
		empty.About = w.T("A loop sends a prompt repeatedly on a schedule.")
		empty.Action = &kit.Action{Title: w.T("Set a loop"), Run: addFor}
	case controlHeartbeat:
		empty.Title = w.T("No heartbeat runs this session yet")
		empty.About = w.T("A heartbeat sends a prompt whenever this session sits idle.")
		empty.Action = &kit.Action{Title: w.T("Set a heartbeat"), Run: addFor}
	}
	return kit.Browse(kit.BrowseProps[controlItem]{
		Page: page, ID: "control", Items: shownItems, Choose: picked,
		Chosen: func(item controlItem) { setPicked(item.key) },
		Empty:  empty,
		Row: func(item controlItem) kit.Row {
			if item.goal != nil {
				word, tone := goalsState(w, item.goal)
				note := word
				if waits := controlBarrier(w, item.wait); waits != "" {
					note = w.T("%s, %s", word, waits)
				}
				return kit.Row{Key: item.key, Title: kit.OneLine(item.goal.GetText()), Note: note, Tone: tone, Group: w.T("Goal")}
			}
			// The green mark says an automation is active, so the note says its state only when it is paused or ended.
			auto := item.auto
			word, tone := controlState(w, auto.GetStatus())
			note := word
			switch cadence := kit.OneLine(auto.GetCadence()); {
			case cadence != "" && auto.GetStatus() == "active":
				note = cadence
			case cadence != "":
				note = w.T("%s, %s", word, cadence)
			}
			return kit.Row{Key: item.key, Title: kit.OneLine(cmp.Or(auto.GetPrompt(), controlKind(w, auto.GetKind()))), Note: note,
				Badge: controlKind(w, auto.GetKind()), Tone: tone, Busy: auto.GetRunning(), Dim: auto.GetStatus() == "done",
				Group: w.T("Automations")}
		},
		Detail: func(item controlItem) m.Node {
			if item.goal != nil {
				return controlGoalDetail(th, w, item.goal, item.wait)
			}
			return controlAutoDetail(th, w, item.auto, loops[item.auto.GetKind()])
		},
		Actions: func(item controlItem) []kit.Action {
			if item.goal != nil {
				current := item.goal
				status := current.GetStatus()
				toggle := kit.Action{Key: "space", Title: w.T("pause"), Run: func() { do("goal.pause") },
					Off: off(status != goalsActive, w.T("The goal is not active."))}
				if status == goalsPaused {
					toggle = kit.Action{Key: "space", Title: w.T("resume"), Run: func() { do("goal.resume") }}
				}
				waits := item.wait.GetType() != "" || current.GetWaiting() != ""
				// The buttons are what a goal needs most. The rest stay a key away, and in the list of everything the goal can do.
				return []kit.Action{
					{Key: "enter", Title: w.T("open in goals"), Main: true, Run: func() { nav.Open("goals", sid) }},
					toggle,
					{Key: "e", Title: w.T("change"), Run: func() { goalsSetGoal(app, nav, w, sid, current, "", false, true, reload) }},
					{Key: "a", Title: w.T("add criterion"), Run: func() {
						goalsCriterion(app, nav, w, "", func(ctx context.Context, text string) (string, error) {
							return call("subgoal.add")(ctx, text, 0)
						}, reload)
					}},
					{Key: "t", Title: w.T("add check"), Run: func() { goalsGate(app, nav, w, sid, "", nil, reload) }},
					{Key: "w", Title: w.T("wake now"), Quiet: !waits, Off: off(!waits, w.T("The goal waits for nothing.")), Run: func() { do("goal.unwait") }},
					{Key: "d", Title: w.T("clear"), Danger: true, Run: func() {
						goalsClear(app, nav, w, current, func(ctx context.Context) (string, error) {
							return call("goal.clear")(ctx, "", 0)
						}, reload)
					}},
					{Key: "W", Title: w.T("wait for a process"), Quiet: true, Run: func() { goalsWaitFor(nav, sid) },
						Off: off(status != goalsActive, w.T("Only an active goal can wait."))},
					{Key: "A", Title: w.T("remove criterion"), Quiet: true, Off: off(len(current.GetSubgoals()) == 0, w.T("The goal has no criteria.")),
						Run: func() {
							goalsUncriterion(app, nav, w, current, func(ctx context.Context, index int) (string, error) {
								if index == 0 {
									return call("subgoal.clear")(ctx, "", 0)
								}
								return call("subgoal.remove")(ctx, "", index)
							}, reload)
						}},
					{Key: "T", Title: w.T("remove check"), Quiet: true, Off: off(len(current.GetGates()) == 0, w.T("The goal has no checks.")),
						Run: func() { goalsUngate(app, nav, w, current, reload) }},
					{Key: "c", Title: w.T("copy goal"), Quiet: true, Run: func() { clip.Copy(current.GetText()) }},
				}
			}
			return controlAutoActions(controlAutoProps{app: app, nav: nav, w: w, sid: sid, auto: item.auto, loop: loops[item.auto.GetKind()],
				do: do, then: reload, keep: clip.Copy})
		},
	})
})

// controlAutoProps are what the actions on one automation are made from.
type controlAutoProps struct {
	// app is the window, nav the way around it, and w its language
	app *core.App
	nav kit.Nav
	w   *lang.Language
	// sid is the shown session
	sid string
	// auto is the automation, and loop the loops service's entry for it, nil when that service lacks an entry
	auto *agentv1.Automation
	loop *loopsv1.Loop
	// do applies a control action, then hears that a change worked, and keep copies text to the clipboard
	do   func(action string)
	then func()
	keep func(text string)
}

// controlAutoActions returns what the user can do with one automation: the control actions the server offers for it, and for a loop or
// a heartbeat, changing it and the folders it may change.
func controlAutoActions(p controlAutoProps) []kit.Action {
	w, auto := p.w, p.auto
	kind, status := auto.GetKind(), auto.GetStatus()
	var acts []kit.Action
	stopAsk, removeAsk := w.T("Stop this automation?"), w.T("Remove this automation?")
	switch kind {
	case controlLoop:
		stopAsk, removeAsk = w.T("Stop the loop?"), w.T("Remove the loop?")
	case controlHeartbeat:
		stopAsk, removeAsk = w.T("Stop the heartbeat?"), w.T("Remove the heartbeat?")
	}
	// confirm asks before a control action that ends or deletes the automation, and tells what the server said once it ran.
	confirm := func(action, ask, about, label string) func() {
		return func() {
			p.nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: ask, Detail: kit.OneLine(auto.GetPrompt()), Action: label, Danger: true, Close: close,
					About: about,
					Run: func(ctx context.Context) error {
						said, err := core.Call(p.app, func(ctx context.Context, conn core.Conn) (string, error) {
							told, err := agentv1connect.NewAgentServiceClient(conn).Control(ctx, &agentv1.ControlRequest{SessionId: p.sid,
								Action: action, RequestId: uuid.NewString()})
							return told.GetSaid(), err
						})
						if err == nil {
							controlSaid(p.app, said)
							p.then()
						}
						return err
					}})
			})
		}
	}
	for _, verb := range auto.GetActions() {
		action := kind + "." + verb
		switch verb {
		case "pause":
			if status == "active" {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("pause"), Run: func() { p.do(action) }})
			}
		case "resume":
			if status != "active" {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("resume"), Run: func() { p.do(action) }})
			}
		case "stop", "clear", "cancel", "off":
			acts = append(acts, kit.Action{Key: "x", Title: w.T("stop"), Danger: true, Off: off(status == "done", w.T("It ended already.")),
				Run: confirm(action, stopAsk, w.T("It no longer wakes the session, and any active wakeup is canceled."), w.T("Stop"))})
		case "remove", "delete":
			acts = append(acts, kit.Action{Key: "d", Title: w.T("remove"), Danger: true,
				Run: confirm(action, removeAsk, w.T("It leaves this session for good, with its prompt, its schedule and its folders."), w.T("Remove"))})
		case "writable":
			// The folders action below changes the folders a wakeup may change.
		default:
			acts = append(acts, kit.Action{Title: verb, Run: func() { p.do(action) }})
		}
	}
	var writable []string
	if p.loop != nil {
		writable = p.loop.GetWritable()
	}
	switch kind {
	case controlLoop:
		acts = append(acts, kit.Action{Key: "e", Title: w.T("change"), Run: func() { controlSetLoop(p.app, p.nav, w, p.sid, auto, writable, p.then) }})
	case controlHeartbeat:
		acts = append(acts, kit.Action{Key: "e", Title: w.T("change"), Run: func() { controlSetHeartbeat(p.app, p.nav, w, p.sid, auto, writable, p.then) }})
	}
	if kind == controlLoop || kind == controlHeartbeat {
		acts = append(acts, kit.Action{Key: "f", Title: w.T("folders"), Run: func() { controlFolders(p.app, p.nav, w, p.sid, kind, writable, p.then) }})
	}
	return append(acts, kit.Action{Key: "c", Title: w.T("copy prompt"), Run: func() { p.keep(auto.GetPrompt()) }})
}

// controlGoalDetail draws the session's goal: its state, what it waits on, and its criteria and checks.
func controlGoalDetail(th m.Theme, w *lang.Language, goal *agentv1.Goal, wait *agentv1.WaitBarrier) m.Node {
	word, tone := goalsState(w, goal)
	replies := ""
	if used, most := goal.GetTurnsUsed(), goal.GetMaxTurns(); most > 0 {
		replies = w.T("%d of %d", used, most)
	}
	criteria := make([]string, 0, len(goal.GetSubgoals()))
	for n, text := range goal.GetSubgoals() {
		criteria = append(criteria, w.T("%d. %s", n+1, kit.OneLine(text)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.Clean(goal.GetText()), goal.GetWaiting()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: word, Tone: tone},
			{Name: w.T("Replies"), Value: replies},
			{Name: w.T("Waits"), Value: controlBarrier(w, wait)},
			{Name: w.T("Because"), Value: wait.GetReason()},
			{Name: w.T("Paused because"), Value: goal.GetPausedReason()},
			{Name: w.T("Judge said"), Value: goal.GetLastVerdict()},
		}),
		kit.Part(th, w.T("The judge's reason"), kit.Quiet(th, goal.GetLastReason())),
		kit.Part(th, w.T("Criteria"), kit.Items(th, core.ToneInfo, criteria...)),
		kit.Part(th, w.T("Checks"), goalsGates(th, w, goal.GetGates())),
	)
}

// controlAutoDetail draws one automation: its schedule, how often it woke and when it wakes next, and the folders it may change.
// loop is the loops service's entry for it, nil when that service lacks an entry.
func controlAutoDetail(th m.Theme, w *lang.Language, auto *agentv1.Automation, loop *loopsv1.Loop) m.Node {
	word, tone := controlState(w, auto.GetStatus())
	// The server's own words for the schedule head the detail, so the schedule fact only shows when those words are missing.
	schedule := ""
	switch {
	case auto.GetCadence() != "":
	case auto.GetKind() == controlHeartbeat && auto.GetIntervalSeconds() > 0:
		schedule = w.T("After %s idle", controlEvery(auto.GetIntervalSeconds()))
	case auto.GetMode() == "paced" || auto.GetKind() == controlLoop && auto.GetIntervalSeconds() == 0:
		schedule = w.T("The agent sets its own pace")
	case auto.GetIntervalSeconds() > 0:
		schedule = w.T("Every %s", controlEvery(auto.GetIntervalSeconds()))
	}
	// A loop on a fixed interval rests that interval, so the rest only shows when it differs, which happens for a loop that sets its pace.
	delay := ""
	if auto.GetKind() != controlHeartbeat && auto.GetDelaySeconds() > 0 && auto.GetDelaySeconds() != auto.GetIntervalSeconds() {
		delay = controlEvery(auto.GetDelaySeconds())
	}
	wakeups := ""
	switch runs, most := auto.GetRuns(), auto.GetTimes(); {
	case most > 0 && auto.GetBudget():
		wakeups = w.T("%d of %d, the profile's limit", runs, most)
	case most > 0:
		wakeups = w.T("%d of %d", runs, most)
	case runs > 0:
		wakeups = w.Number(runs)
	}
	running, deferred, quiet := "", "", ""
	if auto.GetRunning() {
		running = w.T("A wakeup runs now")
	}
	if auto.GetDeferredByGoal() {
		deferred = w.T("While the goal is pursued")
	}
	if auto.GetQuiet() {
		quiet = w.T("Only the final reply goes to a linked chat")
	}
	var folders m.Node
	if paths := loop.GetWritable(); len(paths) > 0 {
		shown := make([]string, 0, len(paths))
		for _, path := range paths {
			shown = append(shown, kit.Tilde(path))
		}
		folders = kit.Items(th, core.ToneInfo, shown...)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.Clean(cmp.Or(auto.GetPrompt(), controlKind(w, auto.GetKind()))), auto.GetCadence()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: word, Tone: tone},
			{Name: w.T("Kind"), Value: controlKind(w, auto.GetKind())},
			{Name: w.T("Schedule"), Value: schedule},
			{Name: w.T("Rests after a wakeup"), Value: delay},
			{Name: w.T("Wakeups"), Value: wakeups},
			{Name: w.T("Stops when"), Value: auto.GetUntil()},
			{Name: w.T("Last wakeup"), Value: kit.Since(w, agentsWhen(auto.GetLast()))},
			{Name: w.T("Next wakeup"), Value: agentsAt(w, auto.GetNext())},
			{Name: w.T("Now"), Value: running},
			{Name: w.T("Held back"), Value: deferred},
			{Name: w.T("Replies"), Value: quiet},
			{Name: w.T("Why"), Value: auto.GetReason()},
			{Name: w.T("Set by"), Value: loop.GetSetBy()},
			{Name: w.T("Set on"), Value: agentsAt(w, auto.GetCreated())},
		}),
		kit.Part(th, w.T("Folders it may change"), folders),
	)
}

// controlSetLoop asks for a loop on session and sets it, replacing any loop the session has. current is that loop and writable its
// folders, both empty while the session lacks a loop.
func controlSetLoop(app *core.App, nav kit.Nav, w *lang.Language, session string, current *agentv1.Automation, writable []string, then func()) {
	times, forever := "", false
	if current != nil && !current.GetBudget() {
		if current.GetTimes() > 0 {
			times = strconv.Itoa(int(current.GetTimes()))
		} else {
			forever = true
		}
	}
	every := ""
	if current.GetMode() != "paced" {
		every = controlEvery(current.GetIntervalSeconds())
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Loop"), Action: w.As("verb", "Set"), Close: close,
			About: w.T("A loop sends the session a prompt again and again on a schedule. Setting one replaces the loop the session has."),
			Fields: []kit.Field{
				{Key: "prompt", Label: w.T("Prompt"), Kind: kit.FieldLong, Value: current.GetPrompt(), Needed: true,
					Help: w.T("The text each wakeup sends to the session.")},
				{Key: "every", Label: w.T("Every"), Value: every, Hint: "10m",
					Help: w.T("How long between wakeups, such as 10m or 2h. Leave it blank and the agent sets its own pace.")},
				{Key: "times", Label: w.T("Most wakeups"), Value: times, Hint: "20", Help: w.T("Leave it blank for the profile's limit.")},
				{Key: "until", Label: w.T("Stop when"), Value: current.GetUntil(), Help: w.T("A condition the agent checks after each wakeup.")},
				{Key: "forever", Label: w.T("Run past the profile's limit, until it is stopped"), Kind: kit.FieldToggle,
					Value: strconv.FormatBool(forever)},
				{Key: "later", Label: w.T("Wait one interval before the first wakeup"), Kind: kit.FieldToggle, Value: "false"},
				{Key: "writable", Label: w.T("Folders it may change"), Kind: kit.FieldLong, Value: strings.Join(writable, "\n"),
					Help: w.T("Absolute folders wakeups may change without asking, one per line, besides the session folder.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				most := 0
				if text := strings.TrimSpace(values["times"]); text != "" {
					n, err := strconv.Atoi(text)
					if err != nil || n < 0 {
						return errors.New(w.T("Type the most wakeups as a whole number, such as 20."))
					}
					most = n
				}
				told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*loopsv1.ChangeResponse, error) {
					return loopsv1connect.NewLoopsServiceClient(conn).SetLoop(ctx, &loopsv1.SetLoopRequest{Session: session,
						Every: strings.TrimSpace(values["every"]), Prompt: strings.TrimSpace(values["prompt"]), Times: int32(most),
						Until: strings.TrimSpace(values["until"]), Writable: controlLines(values["writable"]), Later: values["later"] == "true",
						Forever: values["forever"] == "true", RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				controlSaid(app, told.GetMessage())
				then()
				return nil
			}})
	})
}

// controlSetHeartbeat asks for a heartbeat on session and sets it, replacing any heartbeat the session has. current is that
// heartbeat and writable its folders, both empty while the session lacks a heartbeat.
func controlSetHeartbeat(app *core.App, nav kit.Nav, w *lang.Language, session string, current *agentv1.Automation, writable []string,
	then func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Heartbeat"), Action: w.As("verb", "Set"), Close: close,
			About: w.T("A heartbeat sends the session a prompt whenever it sits idle for a while. Setting one replaces the heartbeat the session has."),
			Fields: []kit.Field{
				{Key: "every", Label: w.T("After idle for"), Value: controlEvery(current.GetIntervalSeconds()), Hint: "30m", Needed: true,
					Help: w.T("How long the session sits idle before a wakeup, such as 30m or 2h.")},
				{Key: "prompt", Label: w.T("Prompt"), Kind: kit.FieldLong, Value: current.GetPrompt(), Needed: true,
					Help: w.T("The text each wakeup sends to the session.")},
				{Key: "writable", Label: w.T("Folders it may change"), Kind: kit.FieldLong, Value: strings.Join(writable, "\n"),
					Help: w.T("Absolute folders wakeups may change without asking, one per line, besides the session folder.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*loopsv1.ChangeResponse, error) {
					return loopsv1connect.NewLoopsServiceClient(conn).SetHeartbeat(ctx, &loopsv1.SetHeartbeatRequest{Session: session,
						Every: strings.TrimSpace(values["every"]), Prompt: strings.TrimSpace(values["prompt"]),
						Writable: controlLines(values["writable"]), RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				controlSaid(app, told.GetMessage())
				then()
				return nil
			}})
	})
}

// controlFolders asks for the folders that wakeups may change without asking, for the automation kind, and keeps them.
func controlFolders(app *core.App, nav kit.Nav, w *lang.Language, session, kind string, writable []string, then func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Folders it may change"), Action: w.T("Save"), Close: close,
			About: w.T("Wakeups may change files in these folders without asking, besides the session folder. With no folders here, wakeups use the profile's folders."),
			Fields: []kit.Field{{Key: "writable", Label: w.T("Folders"), Kind: kit.FieldLong, Value: strings.Join(writable, "\n"),
				Help: w.T("Absolute folders, one per line.")}},
			Submit: func(ctx context.Context, values map[string]string) error {
				told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*loopsv1.ChangeResponse, error) {
					return loopsv1connect.NewLoopsServiceClient(conn).SetWritable(ctx, &loopsv1.SetWritableRequest{Session: session, Kind: kind,
						Writable: controlLines(values["writable"])})
				})
				if err != nil {
					return err
				}
				controlSaid(app, told.GetMessage())
				then()
				return nil
			}})
	})
}

// controlSaid tells the user what the server said about a change to an automation.
func controlSaid(app *core.App, text string) {
	if strings.TrimSpace(text) != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: app.Words.Get().T("Automations"), Text: text, Key: "control"})
	}
}

// controlState says in a word how far an automation got, and its mark's tone.
func controlState(w *lang.Language, status string) (string, core.Tone) {
	switch status {
	case "active":
		return w.T("active"), core.ToneGood
	case "paused":
		return w.T("paused"), core.ToneWarn
	case "done":
		return w.T("ended"), core.ToneInfo
	}
	return status, core.ToneInfo
}

// controlKind returns an automation kind's name in the window's language. A kind the client does not know comes back in the server's
// spelling.
func controlKind(w *lang.Language, kind string) string {
	switch kind {
	case controlLoop:
		return w.T("Loop")
	case controlHeartbeat:
		return w.T("Heartbeat")
	}
	return kind
}

// controlBarrier says what a goal waits on, and nothing when it waits on nothing.
func controlBarrier(w *lang.Language, wait *agentv1.WaitBarrier) string {
	switch wait.GetType() {
	case "until":
		if at := agentsAt(w, wait.GetUntil()); at != "" {
			return w.T("waits until %s", at)
		}
	case "process":
		return w.T("waits until process %s ends", wait.GetTarget())
	}
	return ""
}

// controlEvery returns a length in seconds the way the loops service takes it, such as 10m or 1h30m, and nothing when the length is
// zero.
func controlEvery(seconds float64) string {
	if seconds <= 0 {
		return ""
	}
	text := time.Duration(seconds * float64(time.Second)).Round(time.Second).String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}

// controlLines returns the lines of text that say something, each without the space around it.
func controlLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
