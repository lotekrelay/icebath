package fleet

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// agent is a subagent of a fan-out, with what the server says about it beside its events.
type agent struct {
	*agentv1.Subagent
	live  *agentv1.LiveSubagent    // It works or waits for its turn.
	waits *agentv1.WaitingSubagent // It stopped and goes on by itself later.
	lost  *agentv1.FailedDelegation
	below []*agent
}

// gather puts the subagents of a conversation together: the fan-out its stream tells, and what the server lists beside it. The fan-out
// of an older reply can be missing there while its subagents still work, and a background task that failed may never have been in it.
func gather(fanout []*agentv1.Subagent, listed *agentv1.SubagentsResponse) []*agent {
	var all []*agent
	at := map[string]*agent{}
	add := func(s *agentv1.Subagent) *agent {
		if known := at[s.GetId()]; known != nil {
			return known
		}
		a := &agent{Subagent: s}
		all, at[s.GetId()] = append(all, a), a
		return a
	}
	for _, s := range fanout {
		add(s)
	}
	for _, s := range listed.GetCurrent().GetSubagents() {
		add(s)
	}
	for _, l := range listed.GetSubagents() {
		add(&agentv1.Subagent{Id: l.GetId(), ParentId: l.GetParentId(), Depth: l.GetDepth(), Goal: l.GetGoal(), DelegationId: l.GetDelegationId(),
			Model: l.GetModel(), Started: l.GetStarted(), Status: l.GetStatus(), ToolCount: l.GetToolCount(), Tool: l.GetLastTool(),
			TaskIndex: l.GetTaskIndex(), TaskCount: l.GetTaskCount()}).live = l
	}
	for _, w := range listed.GetWaiting() {
		add(&agentv1.Subagent{Id: w.GetId(), Goal: w.GetGoal(), Model: w.GetModel(), Status: waiting}).waits = w
	}
	for _, f := range listed.GetFailed() {
		i := slices.IndexFunc(all, func(a *agent) bool {
			return a.GetDelegationId() == f.GetDelegationId() && a.GetTaskIndex() == f.GetTaskIndex()
		})
		if i < 0 {
			s := &agentv1.Subagent{Id: fmt.Sprintf("%s:%d", f.GetDelegationId(), f.GetTaskIndex()), DelegationId: f.GetDelegationId(),
				TaskIndex: f.GetTaskIndex(), Goal: f.GetGoal(), Status: f.GetStatus(), Started: f.GetDispatched()}
			from, began := moment(f.GetDispatched())
			if to, over := moment(f.GetCompleted()); began && over {
				s.DurationSeconds = to.Sub(from).Seconds()
			}
			add(s).lost = f
			continue
		}
		all[i].lost = f
	}
	return all
}

// grown returns the subagents that nobody in all started, with the others under the one that started them: those that work first, then
// the newest delegation, each in the order of its tasks.
func grown(all []*agent) []*agent {
	at := map[string]*agent{}
	for _, a := range all {
		at[a.GetId()], a.below = a, nil
	}
	var roots []*agent
	for _, a := range all {
		if parent := at[a.GetParentId()]; parent != nil && parent != a {
			parent.below = append(parent.below, a)
		} else {
			roots = append(roots, a)
		}
	}
	// The tasks of a delegation start one after another, and it is as old as the first of them.
	began := map[string]int64{}
	for _, a := range all {
		at, known := a.began()
		if was, has := began[a.GetDelegationId()]; known && (!has || at.Unix() < was) {
			began[a.GetDelegationId()] = at.Unix()
		}
	}
	order := func(x, y *agent) int {
		return cmp.Or(cmp.Compare(rank(x), rank(y)), -cmp.Compare(began[x.GetDelegationId()], began[y.GetDelegationId()]),
			cmp.Compare(x.GetDelegationId(), y.GetDelegationId()), cmp.Compare(x.GetTaskIndex(), y.GetTaskIndex()))
	}
	slices.SortStableFunc(roots, order)
	for _, a := range all {
		slices.SortStableFunc(a.below, order)
	}
	return roots
}

func rank(a *agent) int {
	switch {
	case slices.ContainsFunc(a.below, (*agent).working), a.working():
		return 0
	case a.waits != nil:
		return 1
	}
	return 2
}

// waiting is the status of a stopped subagent that goes on by itself later.
const waiting = "waiting_to_resume"

// text returns what the filter finds it by.
func (a *agent) text() string {
	_, word := a.mark()
	return strings.Join([]string{a.name(), word, a.GetModel(), a.doing()}, " ")
}

// holds reports whether it holds every word of the query.
func (a *agent) holds(query string) bool {
	return holds(a.text(), query)
}

// holds reports whether text holds every word of the query.
func holds(text, query string) bool {
	text = strings.ToLower(text)
	return !slices.ContainsFunc(strings.Fields(strings.ToLower(query)), func(word string) bool { return !strings.Contains(text, word) })
}

// matching returns the subagents the tree shows for a query: those that hold it, with those that started them.
func matching(all []*agent, query string) []*agent {
	at, kept := map[string]*agent{}, map[*agent]bool{}
	for _, a := range all {
		at[a.GetId()] = a
	}
	for _, a := range all {
		if a.holds(query) {
			for ; a != nil && !kept[a]; a = at[a.GetParentId()] {
				kept[a] = true
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(all), func(a *agent) bool { return !kept[a] })
}

// status returns the status the server gave last.
func (a *agent) status() string {
	if a.waits != nil {
		return waiting
	}
	return a.GetStatus()
}

// working reports whether it runs or waits for its turn.
func (a *agent) working() bool { return a.status() == "running" || a.status() == "queued" }

// mark returns the look and the word of the status.
func (a *agent) mark() (ui.State, string) {
	switch status := a.status(); status {
	case "running":
		return ui.Working, "running"
	case "queued":
		return ui.Off, "queued"
	case "completed":
		return ui.Good, "done"
	case "failed", "error":
		return ui.Failed, "failed"
	case "timeout":
		return ui.Failed, "ran out of time"
	case "interrupted":
		return ui.Attention, "stopped"
	case waiting:
		return ui.Attention, "waits to go on"
	default:
		return ui.Plain, strings.ReplaceAll(status, "_", " ")
	}
}

// name returns what it works on, on one line.
func (a *agent) name() string { return cmp.Or(flat(a.GetGoal()), "Subagent") }

// doing says what it does now, or how it ended.
func (a *agent) doing() string {
	switch {
	case a.waits != nil:
		return capital(flat(a.waits.GetNote()))
	case a.working() && a.GetKind() == "thinking":
		return flat(cmp.Or(a.GetText(), "Thinking"))
	case a.working() && a.GetKind() == "progress" && a.GetText() != "":
		return flat(a.GetText())
	case a.working():
		return flat(strings.TrimSpace(cmp.Or(a.GetTool(), a.live.GetLastTool()) + " " + a.GetPreview()))
	}
	// The sentence starts with what the row says already.
	_, why, _ := strings.Cut(a.GetFailureWords(), " because ")
	return flat(cmp.Or(capital(why), a.GetFailureWords(), a.lost.GetError(), a.report()))
}

// report returns what it reported at its end. One that was stopped before it said anything has the error that stopped it there.
func (a *agent) report() string {
	if a.status() == "interrupted" && a.GetSummary() == context.Canceled.Error() {
		return ""
	}
	return a.GetSummary()
}

func (a *agent) tokens() int64 { return a.GetInputTokens() + a.GetOutputTokens() }

// took returns how long it worked, up to now while it works.
func (a *agent) took() time.Duration {
	if at, known := a.began(); known && a.status() == "running" {
		return time.Since(at)
	}
	return time.Duration(a.GetDurationSeconds() * float64(time.Second))
}

// began returns when it started. The opening snapshot of a conversation can lack that, and the list of what works has it.
func (a *agent) began() (time.Time, bool) {
	if at, known := moment(a.GetStarted()); known {
		return at, true
	}
	return moment(a.live.GetStarted())
}

// moment returns when something happened, and false when the server does not say. A subagent that waited for its turn is saved with the
// zero time as its start.
func moment(at *timestamppb.Timestamp) (time.Time, bool) {
	return at.AsTime().Local(), at.GetSeconds() > 0
}

// counted writes a number with the words for one or for several, which hold it as %s.
func counted[T int | int32 | int64](words *lang.Language, n T, one, other string) string {
	return words.N(n, one, other, words.Number(n))
}

func tokens(words *lang.Language, n int64) string {
	return counted(words, n, "%s token", "%s tokens")
}

func money(usd float64) string {
	if usd < 0.01 {
		return "under $0.01"
	}
	return fmt.Sprintf("$%.2f", usd)
}

// span writes a duration in whole seconds, minutes or hours, whichever says enough.
func span(words *lang.Language, d time.Duration) string {
	unit := time.Second
	switch {
	case d >= 2*time.Hour:
		unit = time.Hour
	case d >= 2*time.Minute:
		unit = time.Minute
	}
	return words.Span(max(d.Round(unit), time.Second))
}

// capital starts text with a capital letter.
func capital(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return ""
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

// flat puts text on one line.
func flat(text string) string { return strings.Join(strings.Fields(text), " ") }

// totals sums a fan-out up in one line.
func totals(words *lang.Language, all []*agent) string {
	counts := map[string]int{}
	var order []string
	var used int64
	var cost float64
	for _, a := range all {
		_, word := a.mark()
		if counts[word] == 0 {
			order = append(order, word)
		}
		counts[word]++
		used, cost = used+a.tokens(), cost+a.GetCost()
	}
	parts := make([]string, 0, len(order)+2)
	for _, word := range order {
		parts = append(parts, fmt.Sprintf("%d %s", counts[word], word))
	}
	if used > 0 {
		parts = append(parts, tokens(words, used))
	}
	if cost > 0 {
		parts = append(parts, money(cost))
	}
	return strings.Join(parts, ", ")
}

type forestProps struct {
	label    string
	all      []*agent
	query    state.Binding[string]
	roomy    bool // A row has room for everything on one line.
	list     *state.RefObject[component.ListHandle]
	selected state.Binding[string]
	open     func(*agent)
}

// filterFrom is how many subagents make a tree worth a filter.
const filterFrom = 8

// forest is the tree of a fan-out. Everything is unfolded until the person folds it. Enter opens a subagent, and the arrows fold.
var forest = component.New(func(c *state.Ctx, p forestProps) element.Node {
	words := link.Words(c)
	folded, fold := state.UseState(c, []string(nil))
	ui.UseArrival(c, func() ui.Target { return p.list.Current })
	var open []string
	for _, a := range p.all {
		if len(a.below) > 0 && !slices.Contains(folded, a.GetId()) {
			open = append(open, a.GetId())
		}
	}
	props := component.TreeProps[*agent]{Children: func(a *agent) []*agent { return a.below }, Branches: style.FrameRounded,
		Expanded: state.Bind(open, func(next []string) {
			var closed []string
			for _, a := range p.all {
				if len(a.below) > 0 && !slices.Contains(next, a.GetId()) {
					closed = append(closed, a.GetId())
				}
			}
			fold(closed)
		}),
		Render: func(e component.Entry[*agent]) element.Node { return branch(words, e.Item, p.roomy) }}
	props.Label, props.Ref, props.Items, props.Selected, props.ScrollMargin = p.label, p.list, roots(p.all), p.selected, 1
	props.ItemKey = func(a *agent) string { return a.GetId() }
	props.ItemText = (*agent).text
	props.Filter = component.Filter{Show: len(p.all) >= filterFrom, Placeholder: "Filter subagents", Query: p.query}
	props.OnActivate = func(e component.Entry[*agent]) {
		fold(folded) // Enter opens the subagent, so what it folded unfolds.
		p.open(e.Item)
	}
	props.Style = ui.Fill
	return component.Tree(props)
})

// roots returns the subagents at the top of a tree that is grown already.
func roots(all []*agent) []*agent {
	under := map[*agent]bool{}
	for _, a := range all {
		for _, b := range a.below {
			under[b] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(all), func(a *agent) bool { return under[a] })
}

// branch draws a subagent: what it works on and how it stands, and what it does and used beside or under that.
func branch(words *lang.Language, a *agent, roomy bool) element.Node {
	at, word := a.mark()
	name := component.Text(a.name(), ui.Line, style.Style{FlexGrow: 3, FlexBasis: style.Zero, MinWidth: style.Zero})
	cell := func(text string, width int) element.Node {
		return ui.Quiet(text, ui.Line, style.Style{Width: style.Cells(width), FlexShrink: style.Off, TextAlign: style.End})
	}
	used, took, cost := "", "", ""
	if a.tokens() > 0 {
		used = tokens(words, a.tokens())
	}
	if a.took() > 0 {
		took = span(words, a.took())
	}
	if a.GetCost() > 0 {
		cost = money(a.GetCost())
	}
	if roomy {
		return component.Row(ui.Filling(component.Props{Gap: 1}), ui.Mark(at), name, ui.Quiet(word, ui.Line, style.Style{Width: 14, FlexShrink: style.Off}),
			ui.Quiet(a.doing(), ui.Line, style.Style{Width: 24, FlexShrink: style.Off}), cell(used, 14), cell(took, 11), cell(cost, 11))
	}
	return component.Col(component.Props{Style: ui.Fill},
		component.Row(component.Props{Gap: 1}, ui.Mark(at), name, ui.Quiet(word, ui.Line, style.Style{FlexShrink: style.Off})),
		component.Row(component.Props{Gap: 1, Padding: style.Edges{Left: 2}},
			ui.Quiet(a.doing(), ui.Line, ui.Fill), ui.Quiet(strings.TrimSpace(cost+"  "+used), ui.Line, style.Style{FlexShrink: style.Off}), cell(took, 11)))
}
