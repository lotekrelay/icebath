package agents

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// savedAt is the state behind the list of saved subagents.
type savedAt struct {
	every    *state.Store[bool]    // Whether the list includes every session in the profile
	limit    *state.Store[int]     // Maximum number of replies to list, or zero for all
	baseline *state.Store[treeRef] // The saved subagents marked for comparison
}

// newSavedAt returns the list's initial state, which includes all saved replies from the session.
func newSavedAt() *savedAt {
	return &savedAt{every: state.NewStore(false), limit: state.NewStore(0), baseline: state.NewStore(treeRef{})}
}

// treeRef identifies one reply's saved subagents by their file's path, or by the reply's position counted back from the last,
// which is 1.
type treeRef struct {
	place int
	path  string
}

// text returns the reference in the server's format.
func (r treeRef) text() string {
	if r.path != "" {
		return r.path
	}
	return strconv.Itoa(r.place)
}

// savedTree is a row in the list of saved subagents.
type savedTree struct {
	*agentv1.SpawnTree
	place int // Position in the list, starting at 1
	count int // Number of subagents
}

// savedProps are the props for saved.
type savedProps struct {
	at      *subagentsAt
	session kit.Session
	mark    int64
}

// saved lists the subagents from earlier replies. The server saves them when a reply ends.
var saved = component.New(func(c *state.Ctx, props savedProps) element.Node {
	env, s, at := kit.Use(c), props.session, props.at
	every, limit := state.Use(c, at.saved.every), state.Use(c, at.saved.limit)
	baseline := state.Use(c, at.saved.baseline)
	listed := kit.UseQuery(c, func(ctx context.Context) ([]savedTree, error) {
		r, err := service(env).Trees(ctx, &agentv1.TreesRequest{SessionId: s.ID, Profile: s.Profile, Every: every, Limit: int32(limit)})
		if err != nil {
			return nil, err
		}
		out := make([]savedTree, len(r.GetTrees()))
		for i, t := range r.GetTrees() {
			out[i] = savedTree{SpawnTree: t, place: i + 1}
			if i < len(r.GetCounts()) {
				out[i].count = int(r.GetCounts()[i])
			}
		}
		return out, nil
	}, s.ID, s.Profile, every, limit, props.mark)
	key := func(t savedTree) string { return t.GetPath() }
	selected := useRow(c, at.row(tabSaved), keysOf(listed.Value, key))
	open := func(t savedTree) {
		env.Push(treeTitle(t.SpawnTree), treePage(treeProps{session: s, ref: treeRef{path: t.GetPath()}}))
	}
	about := kit.T("The server saves a reply's subagents when the reply ends. To compare two replies, choose \"Mark to compare\" on one row and \"Compare with marked\" on another.")
	if baseline != (treeRef{}) {
		about = kit.T("One reply is marked. Choose \"Compare with marked\" on another row.")
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Show every session"), Key: "a", Hidden: every, Do: func() { at.saved.every.Set(true) }},
		{Label: kit.T("Show this session only"), Key: "a", Hidden: !every, Do: func() { at.saved.every.Set(false) }},
		{Label: kit.T("Limit the list"), Key: "n", Do: func() { askLimit(env, at.saved.limit) }},
		{Label: kit.T("Compare by number"), Key: "v", Do: func() { askCompare(env, s) }},
		loadAction(env, s),
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, kit.Load(listed, func(all []savedTree) element.Node {
		columns := []kit.Column[savedTree]{
			{Title: "#", Width: 5, Align: style.End, Text: func(t savedTree) string { return kit.Number(t.place) }},
			{Title: kit.T("Task"), Width: style.Fr(1), Text: func(t savedTree) string {
				if baseline.path == t.GetPath() {
					return kit.T("(marked) %s", treeTitle(t.SpawnTree))
				}
				return treeTitle(t.SpawnTree)
			}},
			{Title: kit.T("Subagents"), Width: 10, Align: style.End, Text: func(t savedTree) string { return kit.Number(t.count) }},
			{Title: kit.T("Took"), Width: 14, Text: func(t savedTree) string { return kit.Or(treeTook(t.SpawnTree), "-") }},
			{Title: kit.T("Ended"), Width: 14, Text: func(t savedTree) string { return short(t.GetFinished()) }},
		}
		return focused(kit.Table(kit.TableProps[savedTree]{
			Label: kit.T("Saved subagents"), Items: all, Key: key, Selected: selected, Filter: len(all) > 8, Columns: columns, OnOpen: open,
			NoSort: true, Empty: kit.T("No subagents are saved yet. They are saved when their reply ends."),
			Actions: func(t savedTree) []kit.Action {
				ref := treeRef{path: t.GetPath()}
				return []kit.Action{
					{Label: kit.T("View"), Key: "w", Do: func() { open(t) }},
					{Label: kit.T("Mark to compare"), Key: "b", Hidden: baseline == ref, Do: func() { at.saved.baseline.Set(ref) }},
					{Label: kit.T("Remove the mark"), Key: "b", Hidden: baseline != ref, Do: func() { at.saved.baseline.Set(treeRef{}) }},
					{Label: kit.T("Compare with marked"), Key: "c", Primary: true, Hidden: baseline == (treeRef{}) || baseline == ref, Do: func() {
						env.Push(kit.T("Reply comparison"), comparePage(compareProps{session: s, baseline: baseline.text(), candidate: ref.text()}))
					}},
				}
			},
		}))
	}))
})

// askLimit asks how many saved replies to list.
func askLimit(env *kit.Env, limit *state.Store[int]) {
	value := ""
	if n := limit.Get(); n > 0 {
		value = strconv.Itoa(n)
	}
	env.Prompt(kit.Prompt{
		Title: kit.T("How many replies to list"), Label: kit.T("At most"), Value: value, Optional: true, Yes: kit.T("Show"),
		Hint: kit.T("The newest replies are listed. If you leave it empty, all replies are listed."),
		Submit: func(_ context.Context, typed string) error {
			n, err := strconv.Atoi(strings.TrimSpace(typed))
			if strings.TrimSpace(typed) != "" && (err != nil || n < 1) {
				return errors.New(kit.T("Enter a whole number above zero."))
			}
			limit.Set(n)
			return nil
		},
	})
}

// askCompare asks which two of the session's replies to compare.
func askCompare(env *kit.Env, s kit.Session) {
	hint := kit.T("A reply's position counted back from the last, which is 1, or the path to a saved file on the server's computer.")
	env.Ask(kit.T("Compare two replies"), kit.FormProps{
		Message: &agentv1.CompareTreesRequest{SessionId: s.ID, Profile: s.Profile, Baseline: "2", Candidate: "1"},
		Only:    []string{"baseline", "candidate"}, Yes: kit.T("Compare"),
		Labels: map[string]string{"baseline": kit.T("Compare"), "candidate": kit.T("With")},
		Hints:  map[string]string{"baseline": hint, "candidate": hint},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*agentv1.CompareTreesRequest)
			// The page repeats this request. Making it here first keeps the form open if a reply does not exist.
			if _, err := service(env).CompareTrees(ctx, request); err != nil {
				return err
			}
			env.Push(kit.T("Reply comparison"), comparePage(compareProps{
				session: s, baseline: request.GetBaseline(), candidate: request.GetCandidate(),
			}))
			return nil
		},
	})
}

// loadAction asks for a saved file's path and shows the subagents in the file.
func loadAction(env *kit.Env, s kit.Session) kit.Action {
	return kit.Action{Label: kit.T("Open a file"), Key: "l", Do: func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Open saved subagents"), Label: kit.T("Path"), Yes: kit.T("Open"),
			Hint: kit.T("The path to a saved file on the server's computer. You can copy the path from a saved reply's page."),
			Submit: func(ctx context.Context, path string) error {
				path = strings.TrimSpace(path)
				r, err := service(env).LoadTree(ctx, &agentv1.LoadTreeRequest{Path: path, Profile: s.Profile})
				if err != nil {
					return err
				}
				env.Push(treeTitle(r.GetTree()), treePage(treeProps{session: s, ref: treeRef{path: path}}))
				return nil
			},
		})
	}}
}

// treeTitle returns a title for a reply's subagents.
func treeTitle(t *agentv1.SpawnTree) string {
	return kit.Or(line(t.GetLabel()), kit.T("Subagents"))
}

// treeTook returns how long a reply's subagents took in total, or an empty string while that is unknown.
func treeTook(t *agentv1.SpawnTree) string {
	if t.GetStarted().GetSeconds() <= 0 || t.GetFinished().GetSeconds() <= 0 {
		return ""
	}
	return kit.Span(max(t.GetFinished().AsTime().Sub(t.GetStarted().AsTime()), 0).Round(time.Second))
}

// treeProps are the props for treePage.
type treeProps struct {
	session kit.Session
	ref     treeRef
	back    func() // Returns to the list when the page is shown in its place, otherwise nil
}

// treePage shows one reply's saved subagents.
var treePage = component.New(func(c *state.Ctx, props treeProps) element.Node {
	env, s := kit.Use(c), props.session
	selected := state.UseMemo(c, func() *state.Store[string] { return state.NewStore("") }, state.OnMount)
	loaded := kit.UseQuery(c, func(ctx context.Context) (*agentv1.SpawnTree, error) {
		path := props.ref.path
		if path == "" {
			if s.ID == "" {
				return nil, errors.New(kit.T("The chat has no session yet, so there are no earlier replies."))
			}
			r, err := service(env).Trees(ctx, &agentv1.TreesRequest{SessionId: s.ID, Profile: s.Profile})
			if err != nil {
				return nil, err
			}
			switch all := r.GetTrees(); {
			case len(all) == 0:
				return nil, errors.New(kit.T("No subagents are saved for this session yet. They are saved when their reply ends."))
			case props.ref.place < 1 || props.ref.place > len(all):
				return nil, errors.New(kit.T("Pick a reply from 1 to %d, where 1 is the last.", len(all)))
			default:
				path = all[props.ref.place-1].GetPath()
			}
		}
		r, err := service(env).LoadTree(ctx, &agentv1.LoadTreeRequest{Path: path, Profile: s.Profile})
		return r.GetTree(), err
	}, s.ID, s.Profile, props.ref)
	tree := loaded.Value
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("All earlier replies"), Key: "b", Hidden: props.back == nil, Do: props.back},
		{Label: kit.T("Copy the path"), Key: "y", Disabled: tree.GetPath() == "", Do: func() { env.Copy(tree.GetPath()) }},
	}}, kit.Load(loaded, func(t *agentv1.SpawnTree) element.Node {
		return column(treeSummary(t),
			focused(fan(fanProps{selected: selected, session: kit.Session{ID: kit.Or(t.GetSessionId(), s.ID), Profile: s.Profile}, tree: t})))
	}))
})

// branch is a subagent with its depth in the tree.
type branch struct {
	*agentv1.Subagent
	level int
}

// branches returns a reply's subagents in tree order, each below its parent.
func branches(all []*agentv1.Subagent) []branch {
	known := map[string]bool{}
	for _, a := range all {
		known[a.GetId()] = true
	}
	below := map[string][]*agentv1.Subagent{}
	for _, a := range all {
		parent := a.GetParentId()
		if !known[parent] || parent == a.GetId() {
			parent = ""
		}
		below[parent] = append(below[parent], a)
	}
	var out []branch
	seen := map[*agentv1.Subagent]bool{}
	var walk func(parent string, level int)
	walk = func(parent string, level int) {
		for _, a := range below[parent] {
			if seen[a] {
				continue
			}
			seen[a] = true
			out = append(out, branch{Subagent: a, level: level})
			if a.GetId() != "" {
				walk(a.GetId(), level+1)
			}
		}
	}
	walk("", 0)
	// Subagents that list each other as parents are not reachable from the top of the tree, so they are added at the end.
	for _, a := range all {
		if !seen[a] {
			out = append(out, branch{Subagent: a})
		}
	}
	return out
}

// treeSummary sums up a reply's subagents in a few lines.
func treeSummary(t *agentv1.SpawnTree) element.Node {
	var tools int64
	var tokens int64
	var cost float64
	deep := 0
	states := map[string]int{}
	var order []string
	for _, a := range branches(t.GetSubagents()) {
		tools += int64(a.GetToolCount())
		tokens += a.GetInputTokens() + a.GetOutputTokens()
		cost += a.GetCost()
		deep = max(deep, a.level+1)
		said, _ := statusOf(a.GetStatus())
		if states[said] == 0 {
			order = append(order, said)
		}
		states[said]++
	}
	for i, said := range order {
		order[i] = said + " " + kit.Number(states[said])
	}
	n := len(t.GetSubagents())
	numbers := parts(kit.N(n, "%d subagent", "%d subagents", n), kit.N(deep, "%d level", "%d levels", deep),
		kit.N(tools, "%d tool call", "%d tool calls", tools), kit.N(tokens, "%s token", "%s tokens", kit.Number(tokens)), money(cost), treeTook(t))
	return kit.Facts(
		kit.Fact{Label: kit.T("Total"), Value: strings.Join(numbers, ", ")},
		kit.Fact{Label: kit.T("Outcomes"), Value: strings.Join(order, ", ")},
		kit.Fact{Label: kit.T("Ended"), Value: when(t.GetFinished())},
		kit.Fact{Label: kit.T("Saved file"), Value: t.GetPath()},
	)
}

// fanProps are the props for fan.
type fanProps struct {
	selected *state.Store[string]
	session  kit.Session
	tree     *agentv1.SpawnTree
	live     bool // The subagents belong to the latest reply and can still change
	quiet    bool // Leaves out the row actions and their keys, for tables shown side by side
}

// fan is a table for a reply's subagents, each below its parent.
var fan = component.New(func(c *state.Ctx, props fanProps) element.Node {
	env := kit.Use(c)
	all := branches(props.tree.GetSubagents())
	key := func(b branch) string {
		return kit.Or(b.GetId(), b.GetDelegationId()+":"+strconv.Itoa(int(b.GetTaskIndex())))
	}
	selected := useRow(c, props.selected, keysOf(all, key))
	open := func(b branch) {
		page := subagentProps{session: props.session, id: key(b)}
		if !props.live {
			page.saved = b.Subagent
		}
		env.Push(kit.Or(line(b.GetGoal()), kit.T("Subagent")), subagentPage(page))
	}
	return component.Responsive(component.Props{Key: "fan", Style: kit.Fill}, func(size style.Size) element.Node {
		columns := []kit.Column[branch]{
			{Title: kit.T("Goal"), Width: style.Fr(3), Text: func(b branch) string {
				return strings.Repeat("  ", b.level) + kit.Or(line(b.GetGoal()), kit.T("Subagent"))
			}},
			{Title: kit.T("State"), Width: 17, Text: func(b branch) string { said, _ := statusOf(b.GetStatus()); return said },
				Tone: func(b branch) style.Tone { _, tone := statusOf(b.GetStatus()); return tone }},
		}
		if size.W >= 60 {
			columns = append(columns,
				kit.Column[branch]{Title: kit.T("Tools"), Width: 6, Align: style.End, Text: func(b branch) string { return kit.Number(b.GetToolCount()) }},
				kit.Column[branch]{Title: kit.T("Tokens"), Width: 10, Align: style.End, Text: func(b branch) string {
					return kit.Number(b.GetInputTokens() + b.GetOutputTokens())
				}},
				kit.Column[branch]{Title: kit.T("Worked for"), Width: 14, Text: func(b branch) string { return kit.Or(took(b.Subagent), "-") }},
			)
		}
		if size.W >= 100 {
			columns = append(columns, kit.Column[branch]{Title: kit.T("Model"), Width: style.Fr(1), Quiet: true,
				Text: func(b branch) string { return b.GetModel() }})
		}
		table := kit.TableProps[branch]{
			Label: kit.T("Subagents"), Items: all, Key: key, Selected: selected, NoSort: true, Columns: columns, OnOpen: open,
			Empty: kit.T("This reply has no subagents."),
		}
		if !props.quiet {
			table.Actions = func(b branch) []kit.Action {
				return []kit.Action{
					{Label: kit.T("View"), Key: "w", Do: func() { open(b) }},
					{Label: kit.T("Steer"), Key: "s", Hidden: !props.live || b.GetStatus() != "running",
						Do: func() { steer(env, props.session, b.GetId(), b.GetGoal()) }},
					hide(stopAction(env, props.session, b.GetId(), b.GetGoal(), nil),
						!props.live || !slices.Contains([]string{"running", "queued"}, b.GetStatus())),
				}
			}
		}
		return kit.Table(table)
	})
})

// hide returns the action with its Hidden field set to hidden.
func hide(a kit.Action, hidden bool) kit.Action {
	a.Hidden = hidden
	return a
}

// compareProps are the props for comparePage. The two replies are given in the server's format.
type compareProps struct {
	session             kit.Session
	baseline, candidate string
}

// comparePage shows two replies' subagents and their differences.
var comparePage = component.New(func(c *state.Ctx, props compareProps) element.Node {
	env, s := kit.Use(c), props.session
	first := state.UseMemo(c, func() *state.Store[string] { return state.NewStore("") }, state.OnMount)
	second := state.UseMemo(c, func() *state.Store[string] { return state.NewStore("") }, state.OnMount)
	compared := kit.UseQuery(c, func(ctx context.Context) (*agentv1.CompareTreesResponse, error) {
		return service(env).CompareTrees(ctx, &agentv1.CompareTreesRequest{
			SessionId: s.ID, Profile: s.Profile, Baseline: props.baseline, Candidate: props.candidate,
		})
	}, s.ID, props.baseline, props.candidate)
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Show as text"), Key: "t", Disabled: !compared.Loaded, Do: func() {
			env.Show(kit.T("Reply comparison"), component.Text(compared.Value.GetText()))
		}},
		{Label: kit.T("Copy as text"), Key: "y", Disabled: !compared.Loaded, Do: func() { env.Copy(compared.Value.GetText()) }},
	}}, kit.Load(compared, func(r *agentv1.CompareTreesResponse) element.Node {
		side := func(title string, t *agentv1.SpawnTree, selected *state.Store[string]) element.Node {
			return kit.Panel(title, fan(fanProps{
				selected: selected, session: kit.Session{ID: kit.Or(t.GetSessionId(), s.ID), Profile: s.Profile}, tree: t, quiet: true,
			}))
		}
		return column(
			kit.Table(kit.TableProps[*agentv1.TreeMetric]{
				Label: kit.T("Measures"), Items: r.GetMetrics(), Key: (*agentv1.TreeMetric).GetName, Rows: 6, NoSort: true,
				Columns: []kit.Column[*agentv1.TreeMetric]{
					{Title: kit.T("Measure"), Width: style.Fr(1), Text: (*agentv1.TreeMetric).GetTitle},
					{Title: kit.T("First"), Width: 14, Align: style.End, Text: func(m *agentv1.TreeMetric) string { return measured(m, m.GetBaseline(), r) }},
					{Title: kit.T("Second"), Width: 14, Align: style.End, Text: func(m *agentv1.TreeMetric) string { return measured(m, m.GetCandidate(), r) }},
					{Title: kit.T("Change"), Width: 14, Align: style.End, Text: func(m *agentv1.TreeMetric) string {
						said := measured(m, m.GetChange(), r)
						if m.GetChange() > 0 && said != "-" {
							return "+" + said
						}
						return said
					}},
				},
			}),
			kit.Split("compared", 0.5, side(kit.T("First: %s", treeTitle(r.GetBaseline())), r.GetBaseline(), first),
				side(kit.T("Second: %s", treeTitle(r.GetCandidate())), r.GetCandidate(), second)),
		)
	}))
})

// measured formats a metric's value. The time is unknown if either reply's file does not say when its first subagent started.
func measured(m *agentv1.TreeMetric, n float64, r *agentv1.CompareTreesResponse) string {
	if m.GetName() == "seconds" && (treeTook(r.GetBaseline()) == "" || treeTook(r.GetCandidate()) == "") {
		return "-"
	}
	return kit.Number(n)
}

// worktreesProps are the props for worktrees.
type worktreesProps struct {
	at      *desk
	session kit.Session
	mark    int64
}

// worktrees lists the Git worktrees used by the session and its subagents.
var worktrees = component.New(func(c *state.Ctx, props worktreesProps) element.Node {
	env, s := kit.Use(c), props.session
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.WorktreesResponse, error) {
		return service(env).Worktrees(ctx, &agentv1.WorktreesRequest{SessionId: s.ID, Profile: s.Profile})
	}, s.ID, s.Profile, props.mark)
	key := func(w *agentv1.SessionWorktree) string { return w.GetPath() + "\x00" + w.GetSubagentId() }
	selected := useRow(c, props.at.row(tabWorktrees), keysOf(listed.Value.GetWorktrees(), key))
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("A worktree is a separate Git checkout with its own folder. Work in it does not affect the main checkout."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: listed.Reload}},
	}, kit.Load(listed, func(r *agentv1.WorktreesResponse) element.Node {
		return focused(kit.Table(kit.TableProps[*agentv1.SessionWorktree]{
			Label: kit.T("Worktrees"), Items: r.GetWorktrees(), Key: key, Selected: selected,
			Empty:  kit.T("Neither the session nor its subagents are using a worktree."),
			OnOpen: func(w *agentv1.SessionWorktree) { env.Show(kit.T("Worktree"), worktreeFacts(w)) },
			Actions: func(w *agentv1.SessionWorktree) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Copy the path"), Key: "y", Do: func() { env.Copy(w.GetPath()) }},
					{Label: kit.T("Open the session"), Key: "o", Hidden: w.GetSubagentId() == "", Do: func() { env.OpenSession(w.GetSubagentId(), s.Profile) }},
				}
			},
			Columns: []kit.Column[*agentv1.SessionWorktree]{
				{Title: kit.T("Used by"), Width: style.Fr(1), Text: worktreeOwner},
				{Title: kit.T("Branch"), Width: style.Fr(1), Text: (*agentv1.SessionWorktree).GetBranch},
				{Title: kit.T("Folder"), Width: style.Fr(2), Quiet: true, Text: (*agentv1.SessionWorktree).GetPath},
			},
		}))
	}))
})

// worktreeOwner returns a label for the agent or subagent that uses a worktree.
func worktreeOwner(w *agentv1.SessionWorktree) string {
	if w.GetSubagentId() == "" {
		return kit.T("The agent")
	}
	return kit.Or(line(w.GetGoal()), kit.T("Subagent"))
}

// worktreeFacts shows everything known about a worktree.
func worktreeFacts(w *agentv1.SessionWorktree) element.Node {
	return kit.Facts(
		kit.Fact{Label: kit.T("Used by"), Value: worktreeOwner(w)},
		kit.Fact{Label: kit.T("Branch"), Value: w.GetBranch()},
		kit.Fact{Label: kit.T("Folder"), Value: w.GetPath()},
		kit.Fact{Label: kit.T("Repository"), Value: w.GetRepo()},
		kit.Fact{Label: kit.T("Subagent's session"), Value: w.GetSubagentId()},
	)
}
