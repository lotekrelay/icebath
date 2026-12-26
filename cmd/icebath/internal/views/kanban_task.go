package views

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
)

// kanbanPrimary is how many of a task's actions come before the board's own in the footer: the ones used most.
const kanbanPrimary = 8

// kanbanPane is the data for drawing a task's detail.
type kanbanPane struct {
	// row is the board's row for the task, and whole the task in full, nil until it is read
	row   *kanbanv1.Row
	whole *kanbanv1.TaskResponse
	// problem says why the task could not be read in full
	problem string
	// history are the task's latest events, oldest first
	history []*kanbanv1.Event
	// follows are the chats and sessions that follow the task, and homes the chat apps' home channels
	follows []*kanbanv1.Subscription
	homes   []*kanbanv1.HomeChannel
	// entries are the swarm blackboard, when the task is the root of a swarm
	entries []*kanbanv1.BlackboardEntry
	// reload reads the follows, the home channels and the blackboard again after a change that no stream brings
	reload func()
}

// detail draws a task in full: what it is and how it is doing, what is wrong with it, what it waits on, and what was said and done on
// it. The caller draws the buttons for what the user can do with it.
func (k kanbanKit) detail(p kanbanPane) []m.Node {
	w, th := k.w, k.th
	row, whole := p.row, p.whole
	if whole.GetTask().GetId() != row.GetId() {
		whole = nil
	}
	if whole != nil {
		row = whole.GetTask()
	}
	id := row.GetId()
	status := k.label(row.GetStatus())
	about := []string{status}
	if row.GetStatus() == kanbanBlocked && row.GetBlockKind() != "" {
		about = append(about, k.blocked(row.GetBlockKind()))
	}
	about = append(about, cmp.Or(row.GetAssignee(), w.T("unassigned")))
	nodes := []m.Node{kit.Heading(th, kit.OneLine(cmp.Or(row.GetTitle(), id)), strings.Join(about, " · "))}
	switch {
	case whole == nil && p.problem != "":
		nodes = append(nodes, m.Text(p.problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case whole == nil:
		nodes = append(nodes, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	}

	for n, warning := range whole.GetWarnings() {
		tone := kanbanSeverity(warning.GetSeverity())
		rows := []m.Node{m.Text(kit.OneLine(warning.GetTitle()), m.NewStyle().Bold().FGColor(kit.Tone(th, tone)).WrapMode(m.WrapWord))}
		if detail := kit.Quiet(th, warning.GetDetail()); detail != nil {
			rows = append(rows, detail)
		}
		if remedies := k.remedies(row, warning, false); len(remedies) > 0 {
			rows = append(rows, kit.Buttons("kanban-fix-"+strconv.Itoa(n), remedies...))
		}
		nodes = append(nodes, m.Col(m.Props{Key: "warning:" + strconv.Itoa(n), Style: m.NewStyle().WPct(100)}, rows...))
	}

	nodes = append(nodes, kit.Facts(k.facts(row, whole)))
	nodes = append(nodes,
		kit.Part(th, w.T("Details"), kit.Prose(row.GetBody())),
		kit.Part(th, w.T("Result"), kit.Prose(row.GetResult())),
		kit.Part(th, w.T("Handoff summary"), kit.Prose(whole.GetLatestSummary())),
	)
	// A warning that quotes the last failure already shows it, so the failure shows separately only when no warning does.
	failure := strings.TrimSpace(row.GetLastError())
	quoted := slices.ContainsFunc(whole.GetWarnings(), func(warning *kanbanv1.Warning) bool { return strings.Contains(warning.GetDetail(), failure) })
	if failure != "" && !quoted {
		nodes = append(nodes, kit.Part(th, w.T("Last failure"), m.Text(kit.Clean(failure), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))))
	}
	nodes = append(nodes, kit.Part(th, w.As("task board", "Moves"), k.offered(row)))
	if whole != nil {
		nodes = append(nodes,
			kit.Part(th, w.T("Waits on"), k.relatives(whole.GetParents(), "parent", func(other *kanbanv1.Row) { k.unlink(other.GetId(), id) })),
			kit.Part(th, w.T("Holds up"), k.relatives(whole.GetChildren(), "child", func(other *kanbanv1.Row) { k.unlink(id, other.GetId()) })),
			kit.Part(th, w.T("Comments"), k.remarks(whole.GetComments())),
			kit.Part(th, w.T("Attempts"), k.tries(row, whole.GetRuns())),
			kit.Part(th, w.T("Attachments"), k.files(whole.GetAttachments(), p.reload)),
		)
	}
	if len(p.entries) > 0 {
		facts := make([]kit.Fact, 0, len(p.entries))
		for _, entry := range p.entries {
			value := entry.GetValue()
			if author := entry.GetAuthor(); author != "" {
				value = w.T("%s, by %s", value, author)
			}
			facts = append(facts, kit.Fact{Name: entry.GetKey(), Value: value, Code: true})
		}
		nodes = append(nodes, kit.Part(th, w.T("Blackboard"), kit.Facts(facts)))
	}
	nodes = append(nodes,
		kit.Part(th, w.T("Followed by"), k.followers(row, p.follows, p.reload)),
		kit.Part(th, w.T("Chat app home channels"), k.channels(row, p.homes, p.reload)),
		kit.Part(th, w.T("Activity"), k.activity(p.history)),
	)
	kept := nodes[:0]
	for _, node := range nodes {
		if node != nil {
			kept = append(kept, node)
		}
	}
	return kept
}

// facts returns a task as facts: who works on it and with which workspace, model and skills, its limits, and where it came from.
func (k kanbanKit) facts(row *kanbanv1.Row, whole *kanbanv1.TaskResponse) []kit.Fact {
	w := k.w
	goal := ""
	if row.GetGoal() {
		goal = w.T("On, with no limit of turns")
		if turns := row.GetGoalTurns(); turns > 0 {
			goal = w.N(turns, "On, at most %d turn", "On, at most %d turns", turns)
		}
	}
	longest := ""
	if seconds := row.GetMaxRuntimeSeconds(); seconds > 0 {
		longest = kit.Took(time.Duration(seconds) * time.Second)
	}
	// Failures show once there is one, and the limit that blocks the task says where it comes from.
	failures := ""
	if n := row.GetFailures(); n > 0 {
		failures = w.T("%d in a row", n)
	}
	limit := ""
	if n := whole.GetRetries(); n > 0 {
		switch whole.GetRetriesFrom() {
		case "task":
			limit = w.N(n, "%d failure in a row, its own limit", "%d failures in a row, its own limit", n)
		case "setting":
			limit = w.N(n, "%d failure in a row, from the Failure limit setting", "%d failures in a row, from the Failure limit setting", n)
		case "default":
			limit = w.N(n, "%d failure in a row, by default", "%d failures in a row, by default", n)
		default:
			limit = w.N(n, "%d failure in a row", "%d failures in a row", n)
		}
	}
	worker, busy := "", core.ToneInfo
	if run := row.GetRun(); run != 0 {
		worker = w.T("Attempt %d", run)
		if row.GetLane() == kanbanReview {
			worker = w.T("Attempt %d, a review", run)
		}
	}
	if row.GetLive() {
		where := w.T("Works on another icebath server")
		if row.GetHere() {
			where = w.T("Works on this server")
		}
		worker, busy = where, core.ToneGood
		if run := row.GetRun(); run != 0 {
			worker = w.T("%s, attempt %d", where, run)
		}
	}
	priority := ""
	if row.GetPriority() != 0 {
		priority = w.Number(row.GetPriority())
	}
	// The heading says the column and the assignee, so the facts leave both out.
	return []kit.Fact{
		{Name: w.T("Priority"), Value: priority},
		{Name: w.T("Waits until"), Value: kanbanAt(w, row.GetUntil())},
		{Name: w.T("Worker"), Value: worker, Tone: busy},
		{Name: w.T("Last heartbeat"), Value: kanbanAgo(w, row.GetHeartbeat())},
		{Name: w.T("Failures"), Value: failures, Tone: core.ToneWarn},
		{Name: w.T("Blocks after"), Value: limit},
		{Name: w.T("Project"), Value: row.GetProject()},
		{Name: w.T("Tenant"), Value: row.GetTenant()},
		{Name: w.T("Workspace"), Value: row.GetWorkspace(), Code: true},
		{Name: w.T("Branch"), Value: row.GetBranch(), Code: true},
		{Name: w.T("May also edit"), Value: strings.Join(row.GetWritable(), ", "), Code: true},
		{Name: w.T("Model"), Value: strings.TrimSpace(row.GetProvider() + " " + row.GetModel())},
		{Name: w.T("Reasoning"), Value: row.GetEffort()},
		{Name: w.T("Skills"), Value: strings.Join(row.GetSkills(), ", ")},
		{Name: w.T("Done means"), Value: row.GetContract()},
		{Name: w.T("Goal loop"), Value: goal},
		{Name: w.T("Longest attempt"), Value: longest},
		{Name: w.T("Swarm"), Value: kanbanRole(w, row.GetRole())},
		{Name: w.T("Created"), Value: kanbanAt(w, row.GetCreated())},
		{Name: w.T("Created by"), Value: row.GetCreatedBy()},
		{Name: w.T("Started"), Value: kanbanAt(w, row.GetStarted())},
		{Name: w.T("Completed"), Value: kanbanAt(w, row.GetCompleted())},
		{Name: w.T("From session"), Value: row.GetSession(), Code: true},
		{Name: w.As("identifier", "Key"), Value: row.GetKey(), Code: true},
		{Name: w.T("ID"), Value: row.GetId(), Code: true},
	}
}

// offered draws the moves open to a task, each with the column it goes to and what it means.
func (k kanbanKit) offered(row *kanbanv1.Row) m.Node {
	moves := k.moves(row)
	if len(moves) == 0 {
		return nil
	}
	th := k.th
	rows := make([]m.Node, 0, len(moves))
	for n, move := range moves {
		rows = append(rows, m.Row(m.Props{Key: move.GetVerb(), Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
			m.Button(m.ButtonProps{ID: "kanban-move-" + strconv.Itoa(n), Label: kit.OneLine(cmp.Or(move.GetTitle(), move.GetVerb())), Variant: m.ButtonFlat,
				Compact: true,
				OnClick: func() { k.move(row, move) }}),
			m.RichText(m.Props{Style: m.NewStyle().Flex(1).MinW(0).WrapMode(m.WrapWord)},
				m.S(k.label(move.GetTo()), m.NewStyle().FGColor(th.FG)), m.S("  "+kit.OneLine(move.GetAbout()), m.NewStyle().FGColor(th.FGSecondary))),
		))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// relatives draws the tasks a task waits on or holds up: each opens when the user picks it, and loses the dependency with its button.
func (k kanbanKit) relatives(rows []*kanbanv1.Row, side string, unlink func(*kanbanv1.Row)) m.Node {
	if len(rows) == 0 {
		return nil
	}
	w, th := k.w, k.th
	nodes := make([]m.Node, 0, len(rows))
	for _, other := range rows {
		id := other.GetId()
		nodes = append(nodes, m.Row(m.Props{Key: id, Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
			kit.Dot(th, kanbanTone(other)),
			m.Box(m.Props{Style: m.NewStyle().H(1).Flex(1).MinW(0).CursorShape(m.MouseShapePointer), OnClick: func(*m.MouseEvent) { k.show(id) }},
				m.RichText(m.Props{Style: kit.Line().WPct(100)}, m.S(kit.OneLine(cmp.Or(other.GetTitle(), id)), m.NewStyle().FGColor(th.FG)),
					m.S("  "+k.label(other.GetStatus()), m.NewStyle().FGColor(th.FGSecondary)))),
			m.Button(m.ButtonProps{ID: "kanban-unlink-" + side + "-" + id, Label: w.T("unlink"), Variant: m.ButtonFlat, Compact: true,
				OnClick: func() { unlink(other) }}),
		))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, nodes...)
}

// remarks draws the comments on a task, oldest first, each with its author and time.
func (k kanbanKit) remarks(comments []*kanbanv1.Comment) m.Node {
	if len(comments) == 0 {
		return nil
	}
	th := k.th
	nodes := make([]m.Node, 0, len(comments))
	for _, comment := range comments {
		rows := []m.Node{m.RichText(m.Props{Style: kit.Line().WPct(100)}, m.S(kit.OneLine(comment.GetAuthor()), m.NewStyle().Bold().FGColor(th.FG)),
			m.S("  "+kanbanAgo(k.w, comment.GetAt()), m.NewStyle().FGColor(kit.Faint(th))))}
		if body := kit.Prose(comment.GetBody()); body != nil {
			rows = append(rows, body)
		}
		nodes = append(nodes, m.Col(m.Props{Key: strconv.FormatInt(comment.GetId(), 10), Style: m.NewStyle().WPct(100)}, rows...))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
}

// tries draws the attempts at a task, newest first: who made each, how it ended, and how long it took. Picking one shows it in full.
func (k kanbanKit) tries(row *kanbanv1.Row, runs []*kanbanv1.Run) m.Node {
	if len(runs) == 0 {
		return nil
	}
	w, th := k.w, k.th
	nodes := make([]m.Node, 0, len(runs))
	for _, run := range slices.Backward(runs) {
		open := kanbanTime(run.GetEnded()).IsZero()
		var mark m.Node = kit.Dot(th, core.ToneInfo)
		switch {
		case open:
			mark = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Style: m.NewStyle().W(1).Fixed()})
		case run.GetError() != "":
			mark = kit.Dot(th, core.ToneError)
		}
		outcome := kanbanOutcome(run.GetOutcome())
		if open {
			outcome = w.T("running")
		}
		parts := []string{run.GetProfile(), outcome, kanbanLasted(run.GetStarted(), run.GetEnded()), kanbanAgo(w, run.GetStarted())}
		note := kit.OneLine(cmp.Or(run.GetError(), run.GetSummary()))
		lines := []m.Node{m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)}, mark,
			m.RichText(m.Props{Style: kit.Line().Flex(1).MinW(0)}, m.S(w.T("Attempt %d", run.GetId()), m.NewStyle().FGColor(th.FG)),
				m.S("  "+strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " · "),
					m.NewStyle().FGColor(th.FGSecondary))))}
		if note != "" {
			ink := th.FGSecondary
			if run.GetError() != "" {
				ink = th.Error
			}
			lines = append(lines, m.Text(note, kit.Line().WPct(100).FGColor(ink).PadTRBL(0, 0, 0, 2)))
		}
		nodes = append(nodes, m.Col(m.Props{Key: strconv.FormatInt(run.GetId(), 10), Style: m.NewStyle().WPct(100).CursorShape(m.MouseShapePointer),
			OnClick: func(*m.MouseEvent) { k.attempt(run.GetId(), row) }}, lines...))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, nodes...)
}

// files draws the files attached to a task. Picking one offers what can be done with it.
func (k kanbanKit) files(attachments []*kanbanv1.Attachment, reload func()) m.Node {
	if len(attachments) == 0 {
		return nil
	}
	w, th := k.w, k.th
	nodes := make([]m.Node, 0, len(attachments))
	for _, file := range attachments {
		parts := []string{w.Size(float64(file.GetSize())), file.GetBy(), kanbanAgo(w, file.GetAt())}
		nodes = append(nodes, m.Row(m.Props{Key: strconv.FormatInt(file.GetId(), 10), Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1).
			CursorShape(m.MouseShapePointer), OnClick: func(*m.MouseEvent) { k.file(file, reload) }},
			m.RichText(m.Props{Style: kit.Line().WPct(100)}, m.S(kit.OneLine(file.GetName()), m.NewStyle().FGColor(th.FG)),
				m.S("  "+strings.Join(slices.DeleteFunc(parts, func(part string) bool { return part == "" }), " · "),
					m.NewStyle().FGColor(th.FGSecondary)))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, nodes...)
}

// followers draws the chats and sessions that follow a task. Picking one stops it from following.
func (k kanbanKit) followers(row *kanbanv1.Row, follows []*kanbanv1.Subscription, reload func()) m.Node {
	if len(follows) == 0 {
		return nil
	}
	th := k.th
	nodes := make([]m.Node, 0, len(follows))
	for n, sub := range follows {
		note := sub.GetMode()
		ink := th.FGSecondary
		if failures := sub.GetFailures(); failures > 0 {
			note, ink = k.w.N(failures, "%s, failed %d time in a row", "%s, failed %d times in a row", note, failures), th.Warning
		}
		nodes = append(nodes, m.Row(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100).H(1).Fixed().CursorShape(m.MouseShapePointer),
			OnClick: func(*m.MouseEvent) { k.unfollow(row, sub, reload) }},
			m.RichText(m.Props{Style: kit.Line().WPct(100)}, m.S(k.follower(sub), m.NewStyle().FGColor(th.FG)), m.S("  "+note, m.NewStyle().FGColor(ink)))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, nodes...)
}

// follower returns the name of the chat or the session where a subscription delivers.
func (k kanbanKit) follower(sub *kanbanv1.Subscription) string {
	if sub.GetApp() == "session" {
		if sub.GetChat() == k.session && k.session != "" {
			return k.w.T("This session")
		}
		return k.w.T("Session %s", sub.GetChat())
	}
	where := strings.TrimSpace(sub.GetApp() + " " + sub.GetChat())
	if thread := sub.GetThread(); thread != "" {
		where = k.w.T("%s, thread %s", where, thread)
	}
	return kit.OneLine(where)
}

// channels draws every chat app's home channel and whether the task tells it. Picking one turns that on or off.
func (k kanbanKit) channels(row *kanbanv1.Row, homes []*kanbanv1.HomeChannel, reload func()) m.Node {
	if len(homes) == 0 {
		return nil
	}
	w, th := k.w, k.th
	nodes := make([]m.Node, 0, len(homes))
	for _, home := range homes {
		state, ink := w.T("off"), th.FGSecondary
		if home.GetSubscribed() {
			state, ink = w.T("on"), th.Success
		}
		nodes = append(nodes, m.Row(m.Props{Key: home.GetApp() + ":" + home.GetTarget(), Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(2).
			CursorShape(m.MouseShapePointer), OnClick: func(*m.MouseEvent) { k.home(row, home, reload) }},
			m.RichText(m.Props{Style: kit.Line().Flex(1).MinW(0)}, m.S(kit.OneLine(cmp.Or(home.GetAppTitle(), home.GetApp())), m.NewStyle().FGColor(th.FG)),
				m.S("  "+kit.OneLine(home.GetName()), m.NewStyle().FGColor(th.FGSecondary))),
			m.Text(state, kit.Line().FGColor(ink))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, nodes...)
}

// activity draws a task's latest events, newest first: when, what happened, and the event's details.
func (k kanbanKit) activity(events []*kanbanv1.Event) m.Node {
	if len(events) == 0 {
		return nil
	}
	w, th := k.w, k.th
	nodes := make([]m.Node, 0, len(events))
	for _, event := range slices.Backward(events) {
		title, _ := k.event(event.GetKind())
		nodes = append(nodes, m.RichText(m.Props{Key: strconv.FormatInt(event.GetId(), 10), Style: kit.Line().WPct(100)},
			m.S(kanbanAgo(w, event.GetAt())+"  ", m.NewStyle().FGColor(kit.Faint(th))), m.S(title, m.NewStyle().FGColor(th.FG)),
			m.S("  "+kanbanGist(w, event.GetPayload()), m.NewStyle().FGColor(th.FGSecondary))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, nodes...)
}

// remedies returns the fixes a diagnostic suggests as actions, the suggested one as the main one. keyed gives them the keys 1 to 9.
func (k kanbanKit) remedies(row *kanbanv1.Row, warning *kanbanv1.Warning, keyed bool) []kit.Action {
	acts := make([]kit.Action, 0, len(warning.GetActions()))
	for n, remedy := range warning.GetActions() {
		key := ""
		if keyed && n < 9 {
			key = strconv.Itoa(n + 1)
		}
		acts = append(acts, kit.Action{Key: key, Title: kit.OneLine(cmp.Or(remedy.GetLabel(), remedy.GetSlash(), remedy.GetCommand(), remedy.GetKind())),
			Main: remedy.GetSuggested(), Run: func() { k.remedy(row, remedy) }})
	}
	return acts
}

// remedy applies a fix that a diagnostic suggests: a slash command, one of the typed changes, or /kanban words.
func (k kanbanKit) remedy(row *kanbanv1.Row, remedy *kanbanv1.Action) {
	switch {
	case remedy.GetSlash() != "":
		k.nav.Command(remedy.GetSlash())
	case remedy.GetKind() == "reclaim":
		k.reclaim(row)
	case remedy.GetKind() == "reassign":
		k.assign(row)
	case remedy.GetKind() == "comment":
		k.comment(row)
	case remedy.GetKind() == "workspace":
		k.workspace(row, remedy.GetWorkspace())
	case remedy.GetCommand() != "":
		k.words(remedy.GetCommand())
	}
}

// acts returns what a user can do with a task, the most used first. open opens its detail, and reload refreshes what the detail
// shows that no stream brings.
func (k kanbanKit) acts(row *kanbanv1.Row, open, reload func()) []kit.Action {
	w := k.w
	id, status := row.GetId(), row.GetStatus()
	moves := k.moves(row)
	working := row.GetRun() != 0 || status == kanbanRunning
	none := w.T("This task has no move to take right now.")
	never := w.T("No worker has worked on this task yet.")
	started := !kanbanTime(row.GetStarted()).IsZero()
	acts := []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Run: open}}
	left := kanbanStep(k.columns(), row, moves, -1)
	right := kanbanStep(k.columns(), row, moves, 1)
	removal := w.T("archive")
	if status == kanbanArchived {
		removal = w.T("delete")
	}
	claim, claimOff := w.T("claim"), ""
	switch {
	case row.GetRun() != 0:
		claim = w.T("heartbeat")
	case status != kanbanReady && status != kanbanReview:
		claimOff = w.T("Only a ready task or a task in review can be claimed by hand.")
	}
	// The actions used most get a button and a hint. The rest are quiet: their keys still run them, and the list of everything shows them.
	return append(acts,
		kit.Action{Key: "m", Title: w.T("move"), Off: off(len(moves) == 0, none), Run: func() { k.pickMove(row, moves) }},
		kit.Action{Key: "a", Title: w.T("assign"), Run: func() { k.assign(row) }},
		kit.Action{Key: "e", Title: w.T("edit"), Run: func() { k.withTask(id, k.edit) }},
		kit.Action{Key: "C", Title: w.T("comment"), Run: func() { k.comment(row) }},
		kit.Action{Key: "d", Title: removal, Danger: true, Run: func() { k.remove(row) }},
		kit.Action{Key: "o", Title: w.T("log"), Off: off(!started, never), Run: func() { k.log(id, row.GetTitle()) }},
		kit.Action{Key: "x", Title: w.T("stop"), Danger: true, Off: off(!working, w.T("No worker runs this task.")), Run: func() { k.reclaim(row) }},
		kit.Action{Key: "l", Title: w.T("dependencies"), Quiet: true, Run: func() { k.withTask(id, k.links) }},
		kit.Action{Key: "f", Title: w.As("chat", "follow"), Quiet: true, Run: func() { k.follow(row, reload) }},
		kit.Action{Key: "A", Title: w.T("attach a file"), Quiet: true, Run: func() { k.attach(row, reload) }},
		kit.Action{Key: "M", Title: w.T("model"), Quiet: true, Run: func() { k.model(row) }},
		kit.Action{Key: "W", Title: w.T("workspace"), Quiet: true, Run: func() { k.workspace(row, "") }},
		kit.Action{Key: "h", Title: claim, Quiet: true, Off: claimOff, Run: func() { k.claim(row) }},
		kit.Action{Key: "S", Title: w.T("split"), Quiet: true, Off: off(status != kanbanTriage, w.T("Only a task in triage can be split.")),
			Run: func() { k.split(row) }},
		kit.Action{Key: "E", Title: w.T("estimate"), Quiet: true, Run: func() { k.estimate(row) }},
		kit.Action{Key: "v", Title: w.T("worker context"), Quiet: true, Run: func() { k.context(row) }},
		kit.Action{Key: "T", Title: w.T("attempts"), Quiet: true, Off: off(!started, never), Run: func() { k.attempts(row) }},
		kit.Action{Key: "P", Title: w.T("post on the blackboard"), Quiet: true, Off: off(row.GetRole() != kanbanRoot, w.T("Only a swarm's root task has a blackboard.")),
			Run: func() { k.post(row, reload) }},
		kit.Action{Key: "r", Title: w.T("rename"), Quiet: true, Run: func() { k.rename(row) }},
		kit.Action{Key: "c", Title: w.T("copy ID"), Quiet: true, Run: func() { k.copy(id) }},
		kit.Action{Key: "shift+left", Title: w.T("move left"), Quiet: true, Off: off(left == nil, w.T("No move takes this task to a column on its left.")),
			Run: func() { k.move(row, left) }},
		kit.Action{Key: "shift+right", Title: w.T("move right"), Quiet: true, Off: off(right == nil, w.T("No move takes this task to a column on its right.")),
			Run: func() { k.move(row, right) }},
	)
}
