package log

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
)

// kind says what a row of the log is.
type kind uint8

const (
	headRow    kind = iota // When the conversation started and what came before it.
	askedRow               // A message of the person that started a turn.
	sentRow                // A message on its way to the server.
	steerRow               // A message the agent read while it worked.
	heardRow               // A message of somebody else in a group chat.
	eventRow               // A message icebath put in by itself, such as a subagent's result.
	cardRow                // A card an extension stored in the session.
	postRow                // A message an extension shows in the session.
	noticeRow              // What the session told between its messages.
	summaryRow             // The summary that took the place of older messages.
	workRow                // The one line a finished turn's work folds to.
	thoughtRow             // What the model reasoned.
	saidRow                // What the agent said on the way.
	callRow                // A tool call with its result.
	agentRow               // A subagent.
	answerRow              // The answer.
	sideRow                // The answer of a side question or the result of a background task.
	closeRow               // What a turn without work took.
	tasksRow               // The to-do list as it stands.
	mixtureRow             // The step of a mixture of agents.
	liveRow                // What goes on right now.
	moreRow                // Loads another page of an earlier part.
)

// wholeKey ends the key under which a row that shows all of its content is flipped.
const wholeKey = "/whole"

// row is one line of the log, or a few that belong together. Rows with equal fields look the same, so only what changed is drawn again.
type row struct {
	key  string
	turn string // The key of the turn it belongs to.
	kind kind

	open   bool // Its content shows.
	whole  bool // All of its content shows, however long.
	folds  bool // It can be opened and folded.
	first  bool // A blank line stands above it.
	live   bool // It still changes: a draft, or a call that runs.
	marked bool // A search led here.
	dir    string

	message  *sessionsv1.Message // What it shows, and for a call the message that made it.
	result   *sessionsv1.Message
	call     *sessionsv1.ToolCall
	risk     *agentv1.ToolRisk
	progress *agentv1.Progress
	noted    *agentv1.Notice
	stopped  *agentv1.TurnStopped
	posted   *icebath.Posted
	agent    *agentv1.Subagent
	side     *agentv1.SideResult
	tasks    *agentv1.Todos
	mixture  *agentv1.Mixture
	sending  thread.Sending

	text  string // The words it shows, when they are not in one of the above.
	depth int
	count int // What text counts: words, tokens or messages.
	since time.Time
}

// turn is what one message of the person set off: the question, the work and the answer.
type turn struct {
	key      string
	from, to int // The entries [from, to).
	answer   int // The entry with the answer, -1 while there is none.
	ended    *agentv1.TurnBoundary
}

// view is everything the rows are made from.
type view struct {
	entries  []icebath.Entry
	busy     bool
	draft    string
	thinking string
	latest   func(entry, call int) bool
	risk     func(id string) *agentv1.ToolRisk
	progress map[string]*agentv1.Progress
	agents   []*agentv1.Subagent
	sides    []*agentv1.SideResult
	tasks    *agentv1.Todos
	mixture  *agentv1.Mixture
	activity string
	asking   bool // It waits for the person.
	output   int64
	out      []thread.Sending
	started  time.Time
	dir      string
	older    bool // Messages from before a summary can be read.

	flips  map[string]bool // The rows and turns the person opened or folded.
	held   map[string]bool // The turns that stay open because the person was reading further up as they ended.
	marked int64           // The message a search led to.
}

// book makes the rows and keeps those of turns that did not change.
type book struct {
	view  view
	pages map[string]page
	sides map[string]string // The turn each side answer came in.
	said  map[*agentv1.SideResult]bool
}

// page is the rows of a finished turn, with what they were made from.
type page struct {
	turn    turn
	entries []icebath.Entry
	flips   map[string]bool
	open    bool
	marked  bool
	rows    []*row
}

// begins reports whether a message starts a turn: one the person wrote, or one icebath put in to have the agent go on.
func begins(m *sessionsv1.Message) bool {
	return m.GetRole() == sessionsv1.Role_ROLE_USER && (m.GetDisplay() == "" || m.GetOnce() != "") && !m.GetObserved() && !m.GetSummary() && !hidden(m)
}

func hidden(m *sessionsv1.Message) bool {
	return m.GetRemoved() || m.GetModelOnly() || m.GetDisplay() == "hidden"
}

// turnsOf splits the entries into turns. What comes before the first message of the person is a turn of its own.
func turnsOf(entries []icebath.Entry) []turn {
	var all []turn
	for i, e := range entries {
		if i == 0 || begins(e.Message) {
			key := "start"
			if begins(e.Message) {
				key = cmp.Or(e.Message.GetUid(), strconv.FormatInt(e.Message.GetId(), 10)+"#"+strconv.Itoa(i))
			}
			all = append(all, turn{key: key, from: i, answer: -1})
		}
		t := &all[len(all)-1]
		t.to = i + 1
		if e.Turn != nil {
			t.ended = e.Turn
		}
		switch m := e.Message; {
		case m.GetRole() != sessionsv1.Role_ROLE_ASSISTANT || hidden(m):
		case len(m.GetToolCalls()) > 0:
			t.answer = -1
		case strings.TrimSpace(m.GetText()) != "" && !(t.answer >= 0 && m.GetSpent() == nil && entries[t.answer].Message.GetSpent() != nil):
			t.answer = i // What came in beside the reply, such as the result of a background task, cost no model call of it.
		}
	}
	return all
}

// rows returns the rows of v.
func (b *book) rows(v view) []*row {
	b.view = v
	pages, last := make(map[string]page, len(b.pages)), len(v.entries)
	all := []*row{b.head()}
	turns := turnsOf(v.entries)
	b.placeSides(turns)
	for i, t := range turns {
		running := v.busy && i == len(turns)-1
		agents := b.agentsOf(t, i == len(turns)-1)
		if running || agents != nil {
			all = append(all, b.turn(t, running, agents)...)
			continue
		}
		p, open := b.pages[t.key], b.isOpen(t, false)
		marked := t.holds(v.entries, v.marked)
		if p.rows == nil || p.turn != t || p.open != open || !maps.Equal(p.flips, v.flips) || p.marked != marked || !same(p.entries, v.entries[t.from:t.to]) {
			p = page{turn: t, entries: v.entries[t.from:t.to], flips: v.flips, open: open, marked: marked, rows: b.turn(t, false, nil)}
		}
		pages[t.key] = p
		all = append(all, p.rows...)
	}
	b.pages = pages
	if v.busy && last == 0 {
		all = append(all, b.liveEdge(turn{key: "start"})...)
	}
	for _, s := range v.out {
		if !s.Quiet {
			all = append(all, &row{key: "out/" + s.Key, kind: sentRow, first: true, sending: s, text: s.Words()})
		}
	}
	return all
}

// same reports whether two stretches hold the same entries.
func same(a, b []icebath.Entry) bool {
	return slices.EqualFunc(a, b, func(x, y icebath.Entry) bool {
		return x.Message == y.Message && x.Notice == y.Notice && x.Posted == y.Posted && x.Turn == y.Turn && slices.Equal(x.Results, y.Results)
	})
}

func (t turn) holds(entries []icebath.Entry, id int64) bool {
	return id != 0 && slices.ContainsFunc(entries[t.from:t.to], func(e icebath.Entry) bool { return e.Message.GetId() == id })
}

func (b *book) head() *row {
	at := b.view.started
	if at.IsZero() {
		for _, e := range b.view.entries {
			if stamp := e.Message.GetTime(); stamp != nil {
				at = stamp.AsTime()
				break
			}
		}
	}
	return &row{key: "head", kind: headRow, since: at, folds: b.view.older, text: b.view.dir}
}

// isOpen reports whether the work of a turn shows: while it runs, when the person opened it, and as long as folding it would move what the
// person reads.
func (b *book) isOpen(t turn, running bool) bool {
	return (running || b.view.held[t.key] || t.holds(b.view.entries, b.view.marked)) != b.view.flips[t.key]
}

// turn returns the rows of one turn.
func (b *book) turn(t turn, running bool, agents map[string][]*row) []*row {
	v := &b.view
	open := b.isOpen(t, running)
	var before, work, after []*row // What asked for it, how it went, and what came of it.
	steps := 0
	var failures []*row
	add := func(r *row, i int, part string) *row {
		r.key, r.turn, r.dir = t.key+"/"+strconv.Itoa(i-t.from)+part, t.key, v.dir
		if r.message != nil && r.message.GetId() == v.marked && v.marked != 0 || r.result.GetId() == v.marked && v.marked != 0 {
			r.marked = true
		}
		return r
	}
	opened := func(r *row, usual bool) *row {
		r.folds, r.open, r.whole = true, usual != v.flips[r.key], v.flips[r.key+wholeKey]
		return r
	}
	for i := t.from; i < t.to; i++ {
		e := v.entries[i]
		m := e.Message
		switch {
		case e.Posted != nil:
			after = append(after, add(&row{kind: postRow, first: true, posted: e.Posted, text: e.Posted.Text}, i, ""))
		case m == nil:
			r := add(&row{kind: noticeRow, noted: e.Noted, stopped: e.Stopped, text: e.Notice}, i, "")
			if side := b.sideFor(e.Notice); side != nil {
				r.kind, r.side, r.first, r.text = sideRow, side, true, side.GetText()
			}
			switch passing := passing(e.Noted); {
			case passing && read(v.entries[i:t.to], e.Noted.GetSteered()):
			case b.repeated(i):
			case passing && open:
				work = append(work, r)
			case passing:
			case t.answer < 0 || i < t.answer:
				r.first = !begins(v.entries[t.from].Message) // It stands by itself before the first question.
				work = append(work, r)
				if !open {
					failures = append(failures, r)
				}
			default:
				r.first = true
				after = append(after, r)
			}
		case hidden(m):
		case m.GetSummary():
			after = append(after, opened(add(&row{kind: summaryRow, first: true, message: m, text: m.GetText(), count: int(m.GetCompactedMessages())}, i, ""), false))
		case m.GetRole() == sessionsv1.Role_ROLE_USER:
			r := add(&row{kind: askedRow, first: true, message: m, text: words(m)}, i, "")
			switch {
			case m.GetDisplay() == "steer":
				r.kind, r.first = steerRow, false
				work = append(work, r)
				if !open {
					failures = append(failures, r)
				}
			case m.GetDisplay() == "extension_card":
				r.kind = cardRow
				after = append(after, r)
			case m.GetObserved():
				r.kind, r.first = heardRow, i > 0 && !v.entries[i-1].Message.GetObserved()
				after = append(after, r)
			case m.GetOnce() != "":
				r.kind = eventRow
				before = append(before, opened(r, false))
			case m.GetDisplay() != "":
				r.kind = eventRow
				after = append(after, opened(r, false))
			default:
				if lines(r.text, 88) > longQuestion {
					opened(r, false)
				}
				before = append(before, r)
			}
		case m.GetRole() == sessionsv1.Role_ROLE_ASSISTANT:
			if thought := cmp.Or(m.GetShownReasoning(), m.GetReasoning()); strings.TrimSpace(thought) != "" {
				steps++
				work = append(work, opened(add(&row{kind: thoughtRow, message: m, text: strings.TrimSpace(thought), count: len(strings.Fields(thought))}, i, "r"), false))
			}
			for k, line := range m.GetCommentary() {
				work = append(work, add(&row{kind: saidRow, message: m, text: line}, i, "m"+strconv.Itoa(k)))
			}
			if text := strings.TrimSpace(m.GetText()); text != "" {
				switch {
				case t.answer >= 0 && i > t.answer:
					after = append(after, add(&row{kind: sideRow, first: true, message: m, side: b.sideFor(text), text: text}, i, ""))
				case i == t.answer:
					after = append(after, add(&row{kind: answerRow, first: true, message: m, text: text}, i, ""))
				default:
					work = append(work, add(&row{kind: saidRow, message: m, text: text}, i, ""))
				}
			}
			for k, call := range m.GetToolCalls() {
				steps++
				r := add(&row{kind: callRow, message: m, call: call, text: call.GetName()}, i, "c"+strconv.Itoa(k))
				if at := e.Results[k]; at >= 0 {
					r.result = v.entries[at].Message
					r.marked = r.marked || v.marked != 0 && r.result.GetId() == v.marked
				} else {
					r.live = running
				}
				r.risk, r.progress = v.risk(call.GetId()), v.progress[call.GetId()]
				failed := r.result.GetFailed()
				replaced := r.result != nil && !failed && label(call).GetLatestOnly() && !v.latest(i, k)
				if replaced && !r.marked {
					continue
				}
				if running && label(call).GetCarriesTasks() && !failed && v.tasks != nil {
					opened(r, false) // The list itself stands at the live edge.
				} else {
					opened(r, failed || r.marked || shows(r))
				}
				children := agents[call.GetId()]
				work = append(append(work, r), children...)
				if !open {
					if failed {
						failures = append(failures, r)
					}
					failures = append(failures, children...)
				}
			}
		case !e.Answered: // A result whose call is not in the transcript.
			steps++
			work = append(work, opened(add(&row{kind: callRow, result: m, text: m.GetToolName()}, i, ""), m.GetFailed()))
		}
	}
	work = append(work, agents[""]...)
	if !open {
		failures = append(failures, agents[""]...)
	}

	all := before
	switch summary := t.ended.GetSummary(); {
	case running:
		all = append(all, work...)
	case steps > 0:
		line := &row{key: t.key + "/work", turn: t.key, kind: workRow, folds: true, open: open, text: cmp.Or(summary, b.counted(t))}
		all = append(all, line)
		if open {
			all = append(all, work...)
		} else {
			all = append(all, failures...)
		}
	default:
		all = append(all, work...)
		if summary = cmp.Or(summary, b.counted(t)); summary != "" && t.answer >= 0 {
			at := slices.IndexFunc(after, func(r *row) bool { return r.kind == answerRow })
			after = slices.Insert(after, at+1, &row{key: t.key + "/close", turn: t.key, kind: closeRow, text: summary})
		}
	}
	all = append(all, after...)
	if running {
		all = append(all, b.liveEdge(t)...)
	}
	for _, side := range v.sides {
		if b.sides[side.GetTaskId()] == t.key && !b.said[side] {
			all = append(all, &row{key: t.key + "/side/" + side.GetTaskId(), turn: t.key, kind: sideRow, first: true, side: side, text: side.GetText()})
		}
	}
	return all
}

// passing reports whether a notice only acknowledges what the person did, which is over once the turn is.
func passing(n *agentv1.Notice) bool {
	switch n.GetKind() {
	case agentv1.NoticeKind_NOTICE_KIND_QUEUED, agentv1.NoticeKind_NOTICE_KIND_STOPPING, agentv1.NoticeKind_NOTICE_KIND_STEERED, agentv1.NoticeKind_NOTICE_KIND_REDIRECTED:
		return true
	}
	return false
}

// repeated reports whether a notice only says what a message icebath put in beside it says.
func (b *book) repeated(at int) bool {
	all := b.view.entries
	text := strings.TrimSpace(all[at].Notice)
	return text != "" && slices.ContainsFunc(all[max(at-3, 0):min(at+4, len(all))], func(e icebath.Entry) bool {
		return e.Message.GetOnce() != "" && strings.HasPrefix(words(e.Message), text)
	})
}

// read reports whether the agent read a steering message, which then shows as a message.
func read(entries []icebath.Entry, steered string) bool {
	return steered != "" && slices.ContainsFunc(entries, func(e icebath.Entry) bool {
		return e.Message.GetDisplay() == "steer" && strings.TrimSpace(e.Message.GetText()) == strings.TrimSpace(steered)
	})
}

// liveEdge returns the rows of what goes on right now.
func (b *book) liveEdge(t turn) []*row {
	v := &b.view
	var all []*row
	add := func(r *row, part string) {
		r.turn, r.dir, r.live = t.key, v.dir, true
		r.key = cmp.Or(r.key, t.key+"/"+part)
		all = append(all, r)
	}
	// The draft has the key its message will have, so nothing jumps as the message takes its place.
	at := strconv.Itoa(len(v.entries) - t.from)
	if thought := strings.TrimSpace(v.thinking); thought != "" {
		key := t.key + "/" + at + "r"
		add(&row{key: key, kind: thoughtRow, text: thought, count: len(strings.Fields(thought)), folds: true, open: !v.flips[key]}, "")
	}
	if text := strings.TrimSpace(v.draft); text != "" {
		add(&row{key: t.key + "/" + at, kind: answerRow, first: true, text: text}, "")
	}
	if v.mixture != nil {
		add(&row{kind: mixtureRow, mixture: v.mixture}, "mixture")
	}
	if doing := v.tasks != nil && slices.ContainsFunc(v.tasks.GetTodos(), func(t *agentv1.Todo) bool { return t.GetStatus() == "in_progress" || t.GetStatus() == "pending" }); doing {
		key := t.key + "/tasks"
		add(&row{key: key, kind: tasksRow, first: true, tasks: v.tasks, folds: true, open: !v.flips[key]}, "")
	}
	since := time.Time{}
	if t.from < len(v.entries) {
		if stamp := v.entries[t.from].Message.GetTime(); stamp != nil {
			since = stamp.AsTime()
		}
	}
	doing := v.activity
	if v.asking {
		doing = ""
	}
	add(&row{kind: liveRow, first: v.draft != "", text: doing, since: since, count: int(v.output), marked: v.asking}, "live")
	return all
}

// agentsOf returns the rows of the subagents that belong to a turn, by the call that started them, and nil when it has none. They show
// while one of them works and as long as the turn does.
func (b *book) agentsOf(t turn, last bool) map[string][]*row {
	v := &b.view
	if len(v.agents) == 0 {
		return nil
	}
	callOf := func(a *agentv1.Subagent) (string, bool) {
		for i := t.from; i < t.to; i++ {
			e := v.entries[i]
			for k, call := range e.Message.GetToolCalls() {
				if call.GetId() == a.GetDelegationId() {
					return call.GetId(), true
				}
				if at := e.Results[k]; at >= 0 && a.GetDelegationId() != "" && v.entries[at].Message.GetResult().GetDelegation().GetDelegationId() == a.GetDelegationId() {
					return call.GetId(), true
				}
			}
		}
		return "", false
	}
	known := map[string]*agentv1.Subagent{}
	for _, a := range v.agents {
		known[a.GetId()] = a
	}
	root := func(a *agentv1.Subagent) *agentv1.Subagent {
		for range len(v.agents) {
			parent := known[a.GetParentId()]
			if parent == nil {
				break
			}
			a = parent
		}
		return a
	}
	homes, busy := map[string]string{}, false
	for _, a := range v.agents {
		if root(a) != a {
			continue
		}
		home, found := callOf(a)
		if !found {
			if elsewhere := b.started(a); !last || elsewhere {
				continue
			}
			home = b.delegating(t)
		}
		homes[a.GetId()] = home
	}
	rows := map[string][]*row{}
	var walk func(a *agentv1.Subagent, home string, depth int)
	walk = func(a *agentv1.Subagent, home string, depth int) {
		busy = busy || !over(a)
		rows[home] = append(rows[home], &row{key: t.key + "/agent/" + a.GetId(), turn: t.key, kind: agentRow, agent: a, depth: depth, live: !over(a)})
		if over(a) && !slices.ContainsFunc(v.agents, func(c *agentv1.Subagent) bool { return c.GetParentId() == a.GetId() && !over(c) }) {
			return // The children of one that ended fold into it.
		}
		for _, child := range v.agents {
			if child.GetParentId() == a.GetId() && child != a {
				walk(child, home, depth+1)
			}
		}
	}
	for _, a := range v.agents {
		if home, here := homes[a.GetId()]; here {
			walk(a, home, 0)
		}
	}
	if len(rows) == 0 || !busy && !(last && v.busy) && !b.isOpen(t, false) {
		return nil
	}
	return rows
}

// started reports whether a call anywhere in the transcript started a subagent.
func (b *book) started(a *agentv1.Subagent) bool {
	for _, e := range b.view.entries {
		for k, call := range e.Message.GetToolCalls() {
			if a.GetDelegationId() == call.GetId() {
				return true
			}
			if at := e.Results[k]; at >= 0 && a.GetDelegationId() != "" && b.view.entries[at].Message.GetResult().GetDelegation().GetDelegationId() == a.GetDelegationId() {
				return true
			}
		}
	}
	return false
}

// delegating returns the ID of the newest call of a turn that hands work to subagents and has no result, empty when there is none.
func (b *book) delegating(t turn) string {
	for i := t.to - 1; i >= t.from; i-- {
		e := b.view.entries[i]
		for k, call := range e.Message.GetToolCalls() {
			if label(call).GetViewKind() == toolsv1.ToolViewKind_TOOL_VIEW_KIND_DELEGATION && e.Results[k] < 0 {
				return call.GetId()
			}
		}
	}
	return ""
}

// over reports whether a subagent ended.
func over(a *agentv1.Subagent) bool {
	switch a.GetStatus() {
	case "", "queued", "running", "waiting_to_resume":
		return false
	}
	return true
}

// placeSides remembers the turn each side answer came in, since the stream does not say when it did.
func (b *book) placeSides(turns []turn) {
	if b.sides == nil {
		b.sides = map[string]string{}
	}
	b.said = map[*agentv1.SideResult]bool{}
	if len(turns) == 0 {
		return
	}
	known := map[string]bool{}
	for _, t := range turns {
		known[t.key] = true
	}
	for _, side := range b.view.sides {
		if id := side.GetTaskId(); !known[b.sides[id]] {
			b.sides[id] = turns[len(turns)-1].key
		}
		for _, e := range b.view.entries {
			if e.Message == nil && notes(side, e.Notice) || e.Message.GetRole() == sessionsv1.Role_ROLE_ASSISTANT && notes(side, e.Message.GetText()) {
				b.said[side] = true
			}
		}
	}
}

// sideFor returns the side answer a notice repeats, nil when it repeats none.
func (b *book) sideFor(notice string) *agentv1.SideResult {
	for _, side := range b.view.sides {
		if notes(side, notice) {
			return side
		}
	}
	return nil
}

func notes(side *agentv1.SideResult, notice string) bool {
	text := strings.TrimSpace(side.GetText())
	return text != "" && strings.Contains(notice, text) && strings.Contains(notice, strings.TrimSpace(side.GetQuestion()))
}

// counted sums a turn up from its labels, for one that ended before this window followed the conversation.
func (b *book) counted(t turn) string {
	var names []string
	counts := map[string]int{}
	thought, tokens, cost := false, int64(0), 0.0
	var from, to time.Time
	for _, e := range b.view.entries[t.from:t.to] {
		m := e.Message
		if stamp := m.GetTime(); stamp != nil {
			if to = stamp.AsTime(); from.IsZero() {
				from = to
			}
		}
		thought = thought || m.GetReasoning() != ""
		tokens += m.GetSpent().GetInput() + m.GetSpent().GetOutput()
		if spent := m.GetSpent(); spent.GetBilled() {
			cost += spent.GetActualCost()
		} else {
			cost += spent.GetEstimatedCost()
		}
		for _, call := range m.GetToolCalls() {
			name := cmp.Or(label(call).GetApp(), label(call).GetText(), call.GetName())
			if counts[name]++; counts[name] == 1 {
				names = append(names, name)
			}
		}
	}
	var parts []string
	if took := to.Sub(from); took >= time.Second {
		parts = append(parts, span(took))
	}
	for _, name := range names {
		if n := counts[name]; n > 1 {
			name += " ×" + strconv.Itoa(n)
		}
		parts = append(parts, name)
	}
	if len(names) == 0 && thought {
		parts = append(parts, "Reasoning")
	}
	if tokens > 0 {
		parts = append(parts, brief(tokens)+" tokens")
	}
	if cost >= 0.005 {
		parts = append(parts, "$"+strconv.FormatFloat(cost, 'f', 2, 64))
	}
	return strings.Join(parts, " · ")
}

// words returns what a client shows of a message.
func words(m *sessionsv1.Message) string {
	if m.GetDisplay() == "extension_card" {
		return strings.TrimSpace(m.GetText())
	}
	return strings.TrimSpace(cmp.Or(m.GetShown(), m.GetText()))
}

// label returns the first label of a call, which is never nil to read from.
func label(call *sessionsv1.ToolCall) *sessionsv1.ToolLabel {
	if all := call.GetLabels(); len(all) > 0 {
		return all[0]
	}
	return nil
}

// span writes a duration the way a row has room for.
func span(d time.Duration) string {
	switch {
	case d < 10*time.Second:
		return strconv.FormatFloat(d.Seconds(), 'f', 1, 64) + "s"
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m " + strconv.Itoa(int(d.Seconds())%60) + "s"
	}
	return strconv.Itoa(int(d.Hours())) + "h " + strconv.Itoa(int(d.Minutes())%60) + "m"
}

// seconds returns a number of seconds as a duration.
func seconds(n float64) time.Duration { return time.Duration(n * float64(time.Second)) }

// brief writes a count of tokens the way a row has room for.
func brief(n int64) string {
	switch {
	case n >= 1_000_000:
		return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	case n >= 1000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
	}
	return strconv.FormatInt(n, 10)
}
