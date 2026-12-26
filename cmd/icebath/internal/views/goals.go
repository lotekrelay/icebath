package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	terminalv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// goalsView is the view that lists the standing goals in the profile's sessions.
func goalsView() View {
	return View{
		Target: "goals", Also: []string{"goal"}, Title: "Goals",
		About: "Standing goals the agent works toward across replies, with their criteria and checks", Group: GroupSession,
		Words:  "goal objective target criteria subgoal gate check verify judge contract wait",
		Render: func(open Open) m.Node { return goalsPage(open) },
	}
}

// The view's tabs: the goals the agent pursues or keeps paused, and the goals that were met or cleared.
const (
	goalsStanding = "standing"
	goalsFinished = "finished"
)

// The goal states in the server's spelling.
const (
	goalsActive  = "active"
	goalsPaused  = "paused"
	goalsDone    = "done"
	goalsCleared = "cleared"
)

// goalsAsked is what the view opens on, read from the argument /goal and /subgoal take.
type goalsAsked struct {
	// session picks the session that owns the goal to choose
	session string
	// set opens the form that sets the goal, and draft has the judge model draft its terms
	set, draft bool
	// add opens the criterion to add, and remove the choice of a criterion to remove
	add, remove bool
	// gate opens the check to add, and ungate the choice of a check to remove
	gate, ungate bool
	// wait opens the choice of a process the goal waits for
	wait bool
	// text is the goal, the criterion or the command to start the form with, and freeze the paths a check to add fixes
	text   string
	freeze []string
}

// goalsRead returns what argument asks the view to open on.
func goalsRead(argument string) goalsAsked {
	raw := strings.TrimSpace(argument)
	head, rest, _ := strings.Cut(raw, " ")
	verb, rest := strings.ToLower(head), strings.TrimSpace(rest)
	switch {
	case raw == "" || rest == "" && (verb == "status" || verb == "show" || verb == "subgoals" || verb == "list" || verb == "pause" ||
		verb == "resume" || verb == "continue" || verb == "clear" || verb == "stop" || verb == "unwait" || verb == "gate"):
		return goalsAsked{}
	case verb == "--":
		return goalsAsked{set: true, text: rest}
	case verb == "draft":
		return goalsAsked{set: true, draft: true, text: rest}
	case verb == "add":
		return goalsAsked{add: true, text: rest}
	case verb == "remove" || verb == "rm":
		return goalsAsked{remove: true}
	case verb == "wait":
		return goalsAsked{wait: true}
	case verb == "gate":
		what, command, _ := strings.Cut(rest, " ")
		switch strings.ToLower(what) {
		case "add":
			text, freeze := goalsFrozen(command)
			return goalsAsked{gate: true, text: text, freeze: freeze}
		case "rm", "remove", "clear":
			return goalsAsked{ungate: true}
		}
		return goalsAsked{}
	case rest == "":
		return goalsAsked{session: raw}
	}
	return goalsAsked{set: true, text: raw}
}

// goalsFrozen splits a check command as /goal gate add takes it into the command and the paths each --freeze names.
func goalsFrozen(text string) (string, []string) {
	words := strings.Fields(text)
	var freeze []string
	for len(words) >= 2 && words[0] == "--freeze" {
		freeze = append(freeze, words[1])
		words = words[2:]
	}
	return strings.Join(words, " "), freeze
}

// goalsPage draws the goals in all the profile's sessions, the shown session's goal first, and pauses, resumes, changes and clears
// them, with their criteria and their checks.
var goalsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown := m.UseStore(c, app.Shown)
	sessions := m.UseStore(c, app.Sessions)
	asked := goalsRead(open.Argument)
	tab, setTab := m.UseState(c, goalsStanding)
	picked, setPicked := m.UseState(c, cmp.Or(asked.session, shown.ID))
	sid := shown.ID
	var live *agentv1.SessionControl
	if shown.T != nil {
		live = shown.T.Control()
	}
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*agentv1.GoalsResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Goals(ctx, &agentv1.GoalsRequest{All: true})
	}, nil, sid, live.GetRevision())

	all := goalsMerge(listed.Value.GetGoals(), sid, live)
	var standing, finished []*agentv1.Goal
	var mine *agentv1.Goal
	for _, goal := range all {
		if goalsHeld(goal) {
			standing = append(standing, goal)
		} else {
			finished = append(finished, goal)
		}
		if sid != "" && goal.GetSessionId() == sid {
			mine = goal
		}
	}

	once := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if once.Current || !listed.Ready {
			return nil
		}
		once.Current = true
		for _, goal := range finished {
			if asked.session != "" && goal.GetSessionId() == asked.session {
				setTab(goalsFinished)
			}
		}
		if sid == "" {
			return nil
		}
		switch {
		case asked.set:
			goalsSetGoal(app, nav, w, sid, mine, asked.text, asked.draft, false, listed.Reload)
		case asked.add && goalsHeld(mine):
			goalsCriterion(app, nav, w, asked.text, goalsAdder(app, sid), listed.Reload)
		case asked.remove && len(mine.GetSubgoals()) > 0:
			goalsUncriterion(app, nav, w, mine, goalsDropper(app, sid), listed.Reload)
		case asked.gate && goalsHeld(mine):
			goalsGate(app, nav, w, sid, asked.text, asked.freeze, listed.Reload)
		case asked.ungate && len(mine.GetGates()) > 0:
			goalsUngate(app, nav, w, mine, listed.Reload)
		case asked.wait && mine.GetStatus() == goalsActive:
			goalsWaitFor(nav, sid)
		}
		return nil
	}, listed.Ready)

	titles := agentsTitles(sessions)
	items := standing
	if tab == goalsFinished {
		items = finished
	}
	page := kit.PageProps{
		Title: w.T("Goals"), Close: open.Close, Tab: tab, OnTab: setTab, Busy: run.Busy || (listed.Loading && listed.Ready),
		Tabs: []kit.Tab{
			{ID: goalsStanding, Title: w.T("Standing"), Count: len(standing)},
			{ID: goalsFinished, Title: w.T("Finished"), Count: len(finished)},
		},
		Actions: []kit.Action{
			{Key: "n", Title: w.T("new goal"), Off: off(sid == "", w.T("A goal belongs to a session. Open a session first.")),
				Run: func() { goalsSetGoal(app, nav, w, sid, mine, "", false, false, listed.Reload) }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("agent.goals.max_turns") }},
			{Key: "R", Title: w.T("refresh"), Run: listed.Reload},
		},
	}
	empty := kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No standing goals"),
		About: w.T("A goal keeps the agent working across replies until a judge model finds it met. Set a goal for this session to start.")}
	switch {
	case tab == goalsFinished:
		empty.Title, empty.About = w.T("No finished goals"), w.T("Goals that were met or cleared show here.")
	case sid == "":
		empty.About = w.T("A goal keeps the agent working across replies until a judge model finds it met. Open a session to set a goal.")
		empty.Action = &kit.Action{Title: w.T("Back to the conversation"), Run: nav.Home}
	default:
		empty.Action = &kit.Action{Title: w.T("Set a goal"), Run: func() { goalsSetGoal(app, nav, w, sid, mine, "", false, false, listed.Reload) }}
	}

	return m.Box(m.Props{Key: tab, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*agentv1.Goal]{
		Page: page, ID: "goals-" + tab, Items: items, Choose: picked, Empty: empty,
		Chosen: func(goal *agentv1.Goal) { setPicked(goal.GetSessionId()) },
		Row: func(goal *agentv1.Goal) kit.Row {
			word, tone := goalsState(w, goal)
			busy, _, _ := sessions.State(goal.GetSessionId())
			group := w.T("Other sessions")
			switch {
			case tab == goalsFinished:
				group = kit.Day(w, goalsChanged(goal))
			case goal.GetSessionId() == sid:
				group = w.T("This session")
			}
			return kit.Row{Key: goal.GetSessionId(), Title: kit.OneLine(goal.GetText()), Badge: word, Tone: tone, Group: group,
				Note: goalsSession(w, goal, titles), Busy: busy && goal.GetStatus() == goalsActive && goal.GetWaiting() == "",
				Dim: goal.GetStatus() == goalsCleared}
		},
		Detail: func(goal *agentv1.Goal) m.Node { return goalsDetail(th, w, goal, titles) },
		Actions: func(goal *agentv1.Goal) []kit.Action {
			id, status := goal.GetSessionId(), goal.GetStatus()
			held := goalsHeld(goal)
			ended := w.T("The goal ended. Change it to set it again.")
			told := func(text string) {
				goalsSaid(app, text)
				listed.Reload()
			}
			toggle := kit.Action{Key: "space", Title: w.T("pause"), Off: off(!held, ended), Run: func() {
				run.Do(w.T("Goals"), func(ctx context.Context, conn core.Conn) error {
					answer, err := agentv1connect.NewAgentServiceClient(conn).PauseGoal(ctx, &agentv1.PauseGoalRequest{SessionId: id})
					if err == nil {
						told(answer.GetSaid())
					}
					return err
				})
			}}
			if status == goalsPaused {
				toggle = kit.Action{Key: "space", Title: w.T("resume"), Run: func() {
					run.Do(w.T("Goals"), func(ctx context.Context, conn core.Conn) error {
						answer, err := agentv1connect.NewAgentServiceClient(conn).ResumeGoal(ctx, &agentv1.ResumeGoalRequest{SessionId: id,
							RequestId: uuid.NewString()})
						if err == nil {
							told(answer.GetSaid())
						}
						return err
					})
				}}
			}
			back := kit.Action{Key: "enter", Title: w.T("open its session"), Main: true, Run: func() { nav.Session(id) }}
			if id == sid {
				back.Run = nav.Home
			}
			toggle.Quiet = !held
			// The buttons are what a goal needs most. The rest stay a key away, and in the list of everything the goal can do.
			return []kit.Action{
				back,
				toggle,
				{Key: "e", Title: w.T("change"), Run: func() { goalsSetGoal(app, nav, w, id, goal, "", false, true, listed.Reload) }},
				{Key: "a", Title: w.T("add criterion"), Quiet: !held, Off: off(!held, ended),
					Run: func() { goalsCriterion(app, nav, w, "", goalsAdder(app, id), listed.Reload) }},
				{Key: "t", Title: w.T("add check"), Quiet: !held, Off: off(!held, ended),
					Run: func() { goalsGate(app, nav, w, id, "", nil, listed.Reload) }},
				{Key: "w", Title: w.T("wake now"), Quiet: goal.GetWaiting() == "", Off: off(goal.GetWaiting() == "", w.T("The goal waits for nothing.")),
					Run: func() {
						run.Do(w.T("Goals"), func(ctx context.Context, conn core.Conn) error {
							answer, err := agentv1connect.NewAgentServiceClient(conn).UnwaitGoal(ctx, &agentv1.UnwaitGoalRequest{SessionId: id,
								RequestId: uuid.NewString()})
							if err == nil {
								told(answer.GetSaid())
							}
							return err
						})
					}},
				{Key: "d", Title: w.T("clear"), Danger: true, Quiet: status == goalsCleared, Off: off(status == goalsCleared, w.T("The goal is cleared already.")),
					Run: func() {
						goalsClear(app, nav, w, goal, func(ctx context.Context) (string, error) {
							answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.ClearGoalResponse, error) {
								return agentv1connect.NewAgentServiceClient(conn).ClearGoal(ctx, &agentv1.ClearGoalRequest{SessionId: id})
							})
							return answer.GetSaid(), err
						}, listed.Reload)
					}},
				{Key: "W", Title: w.T("wait for a process"), Quiet: true, Run: func() { goalsWaitFor(nav, id) },
					Off: cmp.Or(off(status != goalsActive, w.T("Only an active goal can wait.")),
						off(id != sid, w.T("Only the shown session's goal can wait for a process.")))},
				{Key: "A", Title: w.T("remove criterion"), Quiet: true, Off: off(len(goal.GetSubgoals()) == 0, w.T("The goal has no criteria.")),
					Run: func() { goalsUncriterion(app, nav, w, goal, goalsDropper(app, id), listed.Reload) }},
				{Key: "T", Title: w.T("remove check"), Quiet: true, Off: off(len(goal.GetGates()) == 0, w.T("The goal has no checks.")),
					Run: func() { goalsUngate(app, nav, w, goal, listed.Reload) }},
				{Key: "c", Title: w.T("copy goal"), Quiet: true, Run: func() { clip.Copy(goal.GetText()) }},
			}
		},
	}))
})

// goalsMerge returns the listed goals with the shown session's goal taken from its stream. That goal replaces the listed one, goes
// first when the list lacks it, and drops out when the stream says the session lost its goal.
func goalsMerge(listed []*agentv1.Goal, sid string, live *agentv1.SessionControl) []*agentv1.Goal {
	out := make([]*agentv1.Goal, 0, len(listed)+1)
	found := false
	for _, goal := range listed {
		if sid == "" || live == nil || goal.GetSessionId() != sid {
			out = append(out, goal)
			continue
		}
		found = true
		switch {
		case live.GetGoal() != nil:
			out = append(out, live.GetGoal())
		case !goalsHeld(goal):
			out = append(out, goal)
		}
	}
	if !found && sid != "" && live.GetGoal() != nil {
		out = append([]*agentv1.Goal{live.GetGoal()}, out...)
	}
	return out
}

// goalsSession returns the title of the session a goal belongs to, and nothing when that title only repeats the goal, which happens
// when the goal gave the session its title.
func goalsSession(w *lang.Language, goal *agentv1.Goal, titles map[string]string) string {
	title := kit.OneLine(cmp.Or(goal.GetSessionTitle(), titles[goal.GetSessionId()], w.T("Untitled session")))
	if strings.EqualFold(title, kit.OneLine(goal.GetText())) {
		return ""
	}
	return title
}

// goalsHeld reports whether a goal is still on: the agent pursues it or keeps it paused.
func goalsHeld(goal *agentv1.Goal) bool {
	return goal.GetStatus() == goalsActive || goal.GetStatus() == goalsPaused
}

// goalsChanged returns when a goal last changed, or when it was set when it never changed.
func goalsChanged(goal *agentv1.Goal) time.Time {
	return cmp.Or(agentsWhen(goal.GetUpdated()), agentsWhen(goal.GetCreated()))
}

// goalsState says in a word or two how far a goal got, and its mark's tone.
func goalsState(w *lang.Language, goal *agentv1.Goal) (string, core.Tone) {
	switch goal.GetStatus() {
	case goalsActive:
		if goal.GetWaiting() != "" {
			return w.T("waiting"), core.ToneInfo
		}
		return w.T("active"), core.ToneGood
	case goalsPaused:
		return w.T("paused"), core.ToneWarn
	case goalsDone:
		return w.T("met"), core.ToneGood
	case goalsCleared:
		return w.T("cleared"), core.ToneInfo
	}
	return goal.GetStatus(), core.ToneInfo
}

// goalsDetail draws what a goal is and how it does: its state and replies, what it waits for, what the judge said last, its
// criteria, its checks and its terms.
func goalsDetail(th m.Theme, w *lang.Language, goal *agentv1.Goal, titles map[string]string) m.Node {
	word, tone := goalsState(w, goal)
	replies := ""
	switch used, most := goal.GetTurnsUsed(), goal.GetMaxTurns(); {
	case most > 0:
		replies = w.T("%d of %d", used, most)
	case used > 0:
		replies = w.Number(used)
	}
	criteria := make([]string, 0, len(goal.GetSubgoals()))
	for n, text := range goal.GetSubgoals() {
		criteria = append(criteria, w.T("%d. %s", n+1, kit.OneLine(text)))
	}
	terms := make([]kit.Fact, 0, len(goal.GetContract()))
	for _, term := range goal.GetContract() {
		terms = append(terms, kit.Fact{Name: kit.OneLine(cmp.Or(term.GetTitle(), w.T("Term"))), Value: term.GetText()})
	}
	var contract m.Node
	if len(terms) > 0 {
		contract = kit.Facts(terms)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.Clean(goal.GetText()), goalsSession(w, goal, titles)),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: word, Tone: tone},
			{Name: w.T("Replies"), Value: replies},
			{Name: w.T("Judge said"), Value: goal.GetLastVerdict()},
			{Name: w.T("Set on"), Value: agentsAt(w, goal.GetCreated())},
			{Name: w.T("Changed"), Value: kit.Since(w, agentsWhen(goal.GetUpdated()))},
		}),
		kit.Part(th, w.T("Waiting for"), kit.Quiet(th, goal.GetWaiting())),
		kit.Part(th, w.T("Paused because"), kit.Quiet(th, goal.GetPausedReason())),
		kit.Part(th, w.T("The judge's reason"), kit.Quiet(th, goal.GetLastReason())),
		kit.Part(th, w.T("Criteria"), kit.Items(th, core.ToneInfo, criteria...)),
		kit.Part(th, w.T("Checks"), goalsGates(th, w, goal.GetGates())),
		kit.Part(th, w.T("Terms"), contract),
	)
}

// goalsGates draws a goal's checks: each command, how its last run ended, and the paths it fixes.
func goalsGates(th m.Theme, w *lang.Language, gates []*agentv1.GoalGate) m.Node {
	if len(gates) == 0 {
		return nil
	}
	rows := make([]m.Node, 0, len(gates))
	for n, gate := range gates {
		tone, said := core.ToneInfo, w.T("Not run yet")
		if gate != nil && gate.ExitCode != nil {
			tone, said = core.ToneGood, w.T("Passed")
			if code := gate.GetExitCode(); code != 0 {
				tone, said = core.ToneError, w.T("Failed with exit code %d", code)
			}
		}
		if tries := gate.GetAttempts(); tries > 0 {
			if most := gate.GetMaxRetries(); most > 0 {
				said = w.T("%s, try %d of %d", said, tries, most)
			} else {
				said = w.N(int(tries), "%s, %d try", "%s, %d tries", said, tries)
			}
		}
		var frozen m.Node
		if paths := gate.GetFrozen(); len(paths) > 0 {
			frozen = kit.Quiet(th, w.T("Fails when any of these change: %s", w.List(paths...)))
		}
		rows = append(rows, m.Col(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100)},
			m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, kit.Dot(th, tone),
				m.Text(said, m.NewStyle().Flex(1).MinW(0).FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord))),
			kit.Block(th, gate.GetCommand()),
			frozen,
		))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)
}

// goalsSaid tells the user what the server said about a change to a goal.
func goalsSaid(app *core.App, text string) {
	if strings.TrimSpace(text) != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: app.Words.Get().T("Goals"), Text: text, Key: "goals"})
	}
}

// goalsSetGoal asks for a goal for session and sets it. current is the session's goal, nil without one, and text and draft start
// the form. change edits the current goal, with its text in the field, and otherwise the form asks for a new goal.
func goalsSetGoal(app *core.App, nav kit.Nav, w *lang.Language, session string, current *agentv1.Goal, text string, draft, change bool,
	then func()) {
	title := w.T("Set a goal")
	about := w.T("The agent works toward the goal across replies until a judge model finds it met.")
	if change {
		text = cmp.Or(text, current.GetText())
	}
	fields := []kit.Field{
		{Key: "text", Label: w.T("Goal"), Kind: kit.FieldLong, Value: text, Hint: w.T("Make every test pass"), Needed: true,
			Help: w.T("A line such as “verify: make test” becomes a term the judge checks.")},
		{Key: "draft", Label: w.T("Let the judge model draft the terms it checks"), Kind: kit.FieldToggle, Value: strconv.FormatBool(draft)},
	}
	switch {
	case change && current != nil:
		title = w.T("Change the goal")
		fields = append(fields, kit.Field{Key: "keep", Label: w.T("Keep its criteria, checks and terms"), Kind: kit.FieldToggle, Value: "true"})
	case goalsHeld(current):
		title = w.T("Set a new goal")
		about = w.T("The new goal replaces the current goal. The agent works toward it across replies until a judge model finds it met.")
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, About: about, Fields: fields, Action: w.As("verb", "Set"), Close: close,
			Submit: func(ctx context.Context, values map[string]string) error {
				told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.SetGoalResponse, error) {
					return agentv1connect.NewAgentServiceClient(conn).SetGoal(ctx, &agentv1.SetGoalRequest{SessionId: session,
						Text: strings.TrimSpace(values["text"]), Draft: values["draft"] == "true", Keep: values["keep"] == "true",
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				goalsSaid(app, told.GetSaid())
				then()
				return nil
			}})
	})
}

// goalsAdder returns what adds a criterion to the goal of session.
func goalsAdder(app *core.App, session string) func(ctx context.Context, text string) (string, error) {
	return func(ctx context.Context, text string) (string, error) {
		told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.AddSubgoalResponse, error) {
			return agentv1connect.NewAgentServiceClient(conn).AddSubgoal(ctx, &agentv1.AddSubgoalRequest{SessionId: session, Text: text,
				RequestId: uuid.NewString()})
		})
		return told.GetSaid(), err
	}
}

// goalsDropper returns what removes a criterion from the goal in session: the criterion at index, counting from 1, or every
// criterion for 0.
func goalsDropper(app *core.App, session string) func(ctx context.Context, index int) (string, error) {
	return func(ctx context.Context, index int) (string, error) {
		if index == 0 {
			told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.ClearSubgoalsResponse, error) {
				return agentv1connect.NewAgentServiceClient(conn).ClearSubgoals(ctx, &agentv1.ClearSubgoalsRequest{SessionId: session})
			})
			return told.GetSaid(), err
		}
		told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.RemoveSubgoalResponse, error) {
			return agentv1connect.NewAgentServiceClient(conn).RemoveSubgoal(ctx, &agentv1.RemoveSubgoalRequest{SessionId: session,
				Index: int32(index), RequestId: uuid.NewString()})
		})
		return told.GetSaid(), err
	}
}

// goalsCriterion asks for a criterion the goal must meet too, starting with text, and adds it with add.
func goalsCriterion(app *core.App, nav kit.Nav, w *lang.Language, text string, add func(ctx context.Context, text string) (string, error),
	then func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Add a criterion"), Value: text, Hint: w.T("The docs describe every new option"),
			About: w.T("The goal counts as met only once the judge finds this met too."), Action: w.T("Add"), Close: close,
			Submit: func(ctx context.Context, value string) error {
				if strings.TrimSpace(value) == "" {
					return errors.New(w.T("Type what the goal must meet."))
				}
				said, err := add(ctx, strings.TrimSpace(value))
				if err != nil {
					return err
				}
				goalsSaid(app, said)
				then()
				return nil
			}})
	})
}

// goalsUncriterion asks which criterion of goal to remove, or all of them, and removes it with drop.
func goalsUncriterion(app *core.App, nav kit.Nav, w *lang.Language, goal *agentv1.Goal, drop func(ctx context.Context, index int) (string, error),
	then func()) {
	goalsDrop(app, nav, w, goalsDropProps{
		pick: w.T("Remove which criterion?"), ask: w.T("Remove this criterion?"), every: w.T("Every criterion"),
		about: w.T("The judge stops checking it. The goal itself stays."), items: goal.GetSubgoals(), drop: drop, then: then,
	})
}

// goalsGate asks for a check the goal must pass, starting with command and freeze, and adds it to the goal of session.
func goalsGate(app *core.App, nav kit.Nav, w *lang.Language, session, command string, freeze []string, then func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Add a check"), Action: w.T("Add"), Close: close,
			About: w.T("A check is a shell command the goal must pass before it counts as met. It runs in the session folder after every reply, without asking."),
			Fields: []kit.Field{
				{Key: "command", Label: w.T("Command"), Hint: "make test", Value: command, Needed: true},
				{Key: "freeze", Label: w.T("Paths that must not change"), Kind: kit.FieldLong, Value: strings.Join(freeze, "\n"),
					Help: w.T("Files or folders inside the session folder, one per line. A later change to any of them fails the check.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				var paths []string
				for _, line := range strings.Split(values["freeze"], "\n") {
					if path := strings.TrimSpace(line); path != "" {
						paths = append(paths, path)
					}
				}
				told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.AddGateResponse, error) {
					return agentv1connect.NewAgentServiceClient(conn).AddGate(ctx, &agentv1.AddGateRequest{SessionId: session,
						Command: strings.TrimSpace(values["command"]), Freeze: paths, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				goalsSaid(app, told.GetSaid())
				then()
				return nil
			}})
	})
}

// goalsUngate asks which check of goal to remove, or all of them, and removes it.
func goalsUngate(app *core.App, nav kit.Nav, w *lang.Language, goal *agentv1.Goal, then func()) {
	session := goal.GetSessionId()
	commands := make([]string, 0, len(goal.GetGates()))
	for _, gate := range goal.GetGates() {
		commands = append(commands, gate.GetCommand())
	}
	goalsDrop(app, nav, w, goalsDropProps{
		pick: w.T("Remove which check?"), ask: w.T("Remove this check?"), every: w.T("Every check"),
		about: w.T("The goal no longer has to pass it. The goal itself stays."), items: commands, then: then,
		drop: func(ctx context.Context, index int) (string, error) {
			if index == 0 {
				told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.ClearGatesResponse, error) {
					return agentv1connect.NewAgentServiceClient(conn).ClearGates(ctx, &agentv1.ClearGatesRequest{SessionId: session})
				})
				return told.GetSaid(), err
			}
			told, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*agentv1.RemoveGateResponse, error) {
				return agentv1connect.NewAgentServiceClient(conn).RemoveGate(ctx, &agentv1.RemoveGateRequest{SessionId: session,
					Index: int32(index), RequestId: uuid.NewString()})
			})
			return told.GetSaid(), err
		},
	})
}

// goalsClear asks whether to clear goal and clears it with end.
func goalsClear(app *core.App, nav kit.Nav, w *lang.Language, goal *agentv1.Goal, end func(ctx context.Context) (string, error), then func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Clear this goal?"), Detail: kit.OneLine(goal.GetText()), Action: w.T("Clear"), Danger: true,
			About: w.T("The agent stops working toward it, and its criteria, checks and terms go with it."), Close: close,
			Run: func(ctx context.Context) error {
				said, err := end(ctx)
				if err != nil {
					return err
				}
				goalsSaid(app, said)
				then()
				return nil
			}})
	})
}

// goalsDropProps configure the removal of a criterion or a check.
type goalsDropProps struct {
	// pick asks which item to remove, ask asks again to be sure, every is the label for removing them all, and about says what a
	// removal does
	pick, ask, every, about string
	// items are the things to remove from, in order
	items []string
	// drop removes the item at index, counting from 1, or every item for 0
	drop func(ctx context.Context, index int) (string, error)
	// then hears that it was removed
	then func()
}

// goalsDrop asks which of the items to remove, or all of them, asks again to be sure, and removes it.
func goalsDrop(app *core.App, nav kit.Nav, w *lang.Language, p goalsDropProps) {
	options := make([]kit.Option, 0, len(p.items)+1)
	for n, item := range p.items {
		options = append(options, kit.Option{Value: strconv.Itoa(n + 1), Title: kit.OneLine(item), Badge: w.Number(n + 1)})
	}
	if len(p.items) > 1 {
		options = append(options, kit.Option{Value: "0", Title: p.every})
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: p.pick, Options: options, Close: close,
			Submit: func(_ context.Context, value string) error {
				index, _ := strconv.Atoi(value)
				detail := p.every
				if index > 0 && index <= len(p.items) {
					detail = kit.OneLine(p.items[index-1])
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: p.ask, Detail: detail, About: p.about, Action: w.T("Remove"), Danger: true, Close: close,
						Run: func(ctx context.Context) error {
							said, err := p.drop(ctx, index)
							if err != nil {
								return err
							}
							goalsSaid(app, said)
							p.then()
							return nil
						}})
				})
				return nil
			}})
	})
}

// goalsWaitFor asks which process the shown session's goal waits for and why, and lets the goal rest until the process ends.
func goalsWaitFor(nav kit.Nav, session string) {
	nav.Ask(func(close func()) m.Node { return goalsWait(goalsWaitProps{session: session, close: close}) })
}

// goalsWaitProps configure the choice of the process a goal waits for.
type goalsWaitProps struct {
	// session is the shown session, the one with the waiting goal
	session string
	// close closes the dialog
	close func()
}

// goalsWait lists the session's running processes to pick from, or takes the number of another process, then asks why the goal
// waits.
var goalsWait = m.Component(func(c *m.Ctx, p goalsWaitProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*terminalv1.Process, error) {
		told, err := terminalv1connect.NewProcessServiceClient(conn).List(ctx, &terminalv1.ListRequest{SessionId: p.session})
		return told.GetProcesses(), err
	}, nil, p.session)
	options := make([]kit.Option, 0, len(listed.Value))
	for _, proc := range listed.Value {
		if proc.GetStatus() == "running" && proc.GetPid() > 0 {
			pid := strconv.Itoa(int(proc.GetPid()))
			options = append(options, kit.Option{Value: pid, Title: kit.OneLine(proc.GetCommand()), About: kit.Tilde(proc.GetCwd()),
				Badge: w.T("process %s", pid)})
		}
	}
	return kit.Pick(kit.PickProps{Title: w.T("Wait for which process?"), Options: options, Custom: true, Close: p.close,
		Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem,
		Submit: func(_ context.Context, value string) error {
			pid, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil || pid <= 0 {
				return errors.New(w.T("Pick a process, or type the number of one, such as 4182."))
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Prompt(kit.PromptProps{Title: w.T("Why the goal waits"), Action: w.T("Wait"), Close: close,
					About: w.T("The goal rests until process %d ends, and then the agent picks it up again.", pid),
					Hint:  w.T("The build has to finish first"),
					Submit: func(ctx context.Context, reason string) error {
						said, err := agentsCommand(ctx, app, strings.TrimSpace("/goal wait "+strconv.Itoa(pid)+" "+kit.OneLine(reason)))
						if err == nil {
							goalsSaid(app, said)
						}
						return err
					}})
			})
			return nil
		}})
})
