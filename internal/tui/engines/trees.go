package engines

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type treesState struct {
	Rev     uint64
	Loaded  bool
	Busy    bool
	Err     string
	Trees   []*agentv1.SpawnTree
	Counts  []int32
	Tree    *agentv1.SpawnTree
	Compare *agentv1.CompareTreesResponse
}

// TreesDialogProps configures the saved spawn trees dialog.
type TreesDialogProps struct {
	Runtime  *rt.Runtime
	Embedded bool
	OnClose  func()
}

// TreesDialog lists the saved subagent trees of the open session or the whole profile, opens one, and compares two.
var TreesDialog = component.New(func(c *state.Ctx, p TreesDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(treesState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)

	sid := p.Runtime.ActiveSessionID()
	initScope := "session"
	if sid == "" {
		initScope = "all"
	}
	scope, setScope := state.UseState(c, initScope)
	baseline, setBaseline := state.UseState[*agentv1.SpawnTree](c, nil)

	update := func(fn func(*treesState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	// The server reads the profile from a session, so any session of the profile can list all trees.
	anchor := sid
	if anchor == "" && len(shell.Sessions) > 0 {
		anchor = shell.Sessions[0].GetId()
	}
	state.UseEffect(c, func() state.Cleanup {
		setBaseline(nil)
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Agent == nil || anchor == "" {
			update(func(s *treesState) { *s = treesState{Rev: s.Rev, Loaded: true} })
			return nil
		}
		update(func(s *treesState) { *s = treesState{Rev: s.Rev} })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Agent.Trees(bg, &agentv1.TreesRequest{SessionId: anchor, Profile: shell.Profile, Every: scope == "all"})
			if bg.Err() == context.Canceled {
				return
			}
			update(func(s *treesState) {
				s.Loaded = true
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
				s.Trees = resp.GetTrees()
				s.Counts = resp.GetCounts()
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shell.Profile, scope, anchor))

	// call runs one request and stores its response, showing any error in the dialog.
	call := func(fn func(context.Context, *rt.Services) (func(*treesState), error)) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Agent == nil || snap.Busy {
			return
		}
		update(func(s *treesState) { s.Busy, s.Err = true, "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			apply, err := fn(bg, svcs)
			update(func(s *treesState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				apply(s)
			})
		}()
	}
	openTree := func(tree *agentv1.SpawnTree) {
		call(func(ctx context.Context, svcs *rt.Services) (func(*treesState), error) {
			resp, err := svcs.Agent.LoadTree(ctx, &agentv1.LoadTreeRequest{Path: tree.GetPath(), Profile: shell.Profile})
			return func(s *treesState) { s.Tree = resp.GetTree() }, err
		})
	}
	compareTo := func(tree *agentv1.SpawnTree) {
		base := baseline
		sessionForCompare := cmp.Or(anchor, base.GetSessionId(), tree.GetSessionId())
		call(func(ctx context.Context, svcs *rt.Services) (func(*treesState), error) {
			resp, err := svcs.Agent.CompareTrees(ctx, &agentv1.CompareTreesRequest{
				SessionId: sessionForCompare,
				Profile:   shell.Profile,
				Baseline:  base.GetPath(),
				Candidate: tree.GetPath(),
			})
			return func(s *treesState) { s.Compare = resp }, err
		})
	}
	back := func() {
		setBaseline(nil)
		update(func(s *treesState) { s.Tree, s.Compare, s.Err = nil, nil, "" })
	}
	sessionTitle := func(id string) string {
		for _, s := range shell.Sessions {
			if s.GetId() == id && s.GetTitle() != "" {
				return s.GetTitle()
			}
		}
		return id
	}

	title, subtitle := "Spawn trees", "Saved subagent runs"
	var subHeader element.Node
	var body []element.Node
	var actions []element.Node
	viewKey := "list-" + scope

	switch {
	case snap.Compare != nil:
		viewKey = "compare"
		title, subtitle = "Compare spawn trees", ""
		body = append(body, renderTreeCompare(t, snap.Compare)...)
		actions = append(actions, kit.SecondaryBtn("trees-back", "Back", style.ToneAuto, back))

	case snap.Tree != nil:
		viewKey = "tree-" + snap.Tree.GetPath()
		title, subtitle = treeTitle(snap.Tree), sessionTitle(snap.Tree.GetSessionId())
		body = append(body, renderSpawnTree(t, snap.Tree)...)
		actions = append(actions, kit.SecondaryBtn("trees-back", "Back", style.ToneAuto, back))

	default:
		if sid != "" {
			subHeader = kit.SegmentedBar("trees-scope", []kit.SegmentOption{
				{Label: "This session", Value: "session"},
				{Label: "All sessions", Value: "all"},
			}, scope, func(v string) {
				setBaseline(nil)
				setScope(v)
			})
		}
		if baseline != nil {
			body = append(body, kit.TintBar(t, style.Primary, 2,
				component.Text("Pick a tree to compare with "+treeTitle(baseline), style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				kit.PlainBtn("trees-compare-cancel", "Cancel", t.FGSecondary, true, func() { setBaseline(nil) }),
			))
		}
		var rows []element.Node
		for i, tr := range snap.Trees {
			tree := tr
			meta := ""
			if i < len(snap.Counts) {
				meta = countLabel(int(snap.Counts[i]), "subagent")
			}
			desc := treeTime(tree.GetFinished())
			if scope == "all" {
				desc = sessionTitle(tree.GetSessionId()) + " · " + desc
			}
			var right []element.Node
			switch {
			case baseline == nil:
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("tree-open-%d", i), "Open", style.ToneAuto, func() { openTree(tree) }))
				if len(snap.Trees) > 1 {
					right = append(right, kit.SecondaryBtn(fmt.Sprintf("tree-compare-%d", i), "Compare", style.ToneAuto, func() { setBaseline(tree) }))
				}
			case baseline.GetPath() == tree.GetPath():
				right = append(right, component.Text("Baseline", style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapNone}))
			default:
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("tree-compare-%d", i), "Compare", style.Primary, func() { compareTo(tree) }))
			}
			rows = append(rows, kit.ListRow(t, treeTitle(tree), meta, desc, right...))
		}
		switch {
		case !snap.Loaded:
			body = append(body, kit.LoadingRow(t, "Loading spawn trees..."))
		case len(rows) > 0:
			body = append(body, kit.GroupCard(t, "", "", nil, rows...))
		case snap.Err == "":
			body = append(body, kit.EmptyState(t, "No spawn trees", "Spawn trees are saved automatically after a reply runs subagents.", nil))
		}
		actions = append(actions, kit.SecondaryBtn("trees-done", "Close", style.ToneAuto, p.OnClose))
	}

	if snap.Busy {
		body = append(body, kit.LoadingRow(t, "Loading..."))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if p.Embedded {
		var inlineHead []element.Node
		if subHeader != nil {
			inlineHead = append(inlineHead, subHeader)
		}
		if snap.Tree != nil || snap.Compare != nil {
			inlineHead = append(inlineHead, kit.SectionHead(t, title, subtitle, actions...))
		}
		all := append(inlineHead, body...)
		return kit.KeyedScrollBody("trees-inline-"+viewKey, false, all...)
	}
	dlgHeight := sessionDialogHeight(vp)
	if vp.H >= kit.RoomyFrom {
		dlgHeight = style.Cells(min(vp.H-8, 30))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "trees-dialog",
		Title:     title,
		Subtitle:  subtitle,
		SubHeader: subHeader,
		MaxWidth:  84,
		Height:    dlgHeight,
		OnClose:   p.OnClose,
		Actions:   actions,
	}, kit.KeyedScrollBody("trees-"+viewKey, false, body...))
})

// renderSpawnTree lists the subagents of a tree with each one indented below the one that started it.
func renderSpawnTree(t style.Theme, tree *agentv1.SpawnTree) []element.Node {
	known := map[string]bool{}
	for _, a := range tree.GetSubagents() {
		known[a.GetId()] = true
	}
	children := map[string][]*agentv1.Subagent{}
	var tokens int64
	tools := 0
	for _, a := range tree.GetSubagents() {
		parent := a.GetParentId()
		if !known[parent] {
			parent = ""
		}
		children[parent] = append(children[parent], a)
		tokens += a.GetInputTokens() + a.GetOutputTokens()
		tools += int(a.GetToolCount())
	}

	var rows []element.Node
	seen := map[string]bool{}
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		for _, a := range children[parent] {
			if seen[a.GetId()] {
				continue
			}
			seen[a.GetId()] = true
			dot, status := t.FGDisabled, a.GetStatus()
			switch status {
			case "completed":
				dot = t.Success
			case "failed", "error", "timeout":
				dot = t.Danger
			case "interrupted":
				dot = t.Warning
			case "waiting_to_resume":
				dot, status = t.Warning, "waiting to resume"
			}
			meta := []string{status}
			if d := kit.FormatDurationShort(time.Duration(a.GetDurationSeconds() * float64(time.Second))); d != "" {
				meta = append(meta, d)
			}
			if n := int(a.GetToolCount()); n > 0 {
				meta = append(meta, countLabel(n, "tool call"))
			}
			if a.GetModel() != "" {
				meta = append(meta, a.GetModel())
			}
			if a.GetCost() > 0 {
				meta = append(meta, fmt.Sprintf("$%.2f", a.GetCost()))
			}
			goal := strings.TrimSpace(a.GetGoal())
			if goal == "" {
				goal = "Subagent"
			}
			desc := strings.TrimSpace(a.GetSummary())
			if a.GetFailureWords() != "" {
				desc = a.GetFailureWords()
			}
			rows = append(rows, component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: style.Cells(2 * min(depth, 6))}, FlexShrink: style.Off},
				kit.DotListRow(t, dot, goal, strings.Join(meta, " · "), desc),
			))
			if a.GetId() != "" {
				walk(a.GetId(), depth+1)
			}
		}
	}
	walk("", 0)

	totals := []string{countLabel(len(tree.GetSubagents()), "subagent"), countLabel(tools, "tool call"), formatTokenCount(tokens) + " tokens"}
	if tree.GetStarted() != nil && tree.GetFinished() != nil {
		if d := kit.FormatDurationShort(tree.GetFinished().AsTime().Sub(tree.GetStarted().AsTime())); d != "" {
			totals = append(totals, d)
		}
	}
	totals = append(totals, treeTime(tree.GetFinished()))
	out := []element.Node{component.Text(strings.Join(totals, " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})}
	if len(rows) > 0 {
		out = append(out, kit.Hairline(t, 1))
		var separated []element.Node
		for i, r := range rows {
			if i > 0 {
				separated = append(separated, kit.Hairline(t, 1))
			}
			separated = append(separated, r)
		}
		out = append(out, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, separated...))
	}
	return out
}

// renderTreeCompare shows two trees measure by measure in aligned columns.
func renderTreeCompare(t style.Theme, cmp *agentv1.CompareTreesResponse) []element.Node {
	row := func(name, base, cand, change string, fg style.Color) element.Node {
		cell := func(s string) element.Node {
			return component.Text(s, style.Style{FG: fg, Width: style.Cells(11), TextAlign: style.End, TextWrap: style.WrapNone, FlexShrink: style.Off})
		}
		return component.Row(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
			component.Text(name, style.Style{FG: fg, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}),
			cell(base), cell(cand), cell(change),
		)
	}
	timed := func(tree *agentv1.SpawnTree) bool { return tree.GetStarted() != nil && tree.GetFinished() != nil }
	number := func(n float64) string { return strings.TrimSuffix(strconv.FormatFloat(n, 'f', 1, 64), ".0") }

	rows := []element.Node{
		row("", "Baseline", "Compared", "Change", t.FGSecondary),
		kit.Hairline(t, 1),
	}
	for _, m := range cmp.GetMetrics() {
		var base, cand, change string
		if m.GetName() == "tokens" {
			base = formatTokenCount(int64(math.Round(m.GetBaseline())))
			cand = formatTokenCount(int64(math.Round(m.GetCandidate())))
			delta := int64(math.Round(m.GetChange()))
			switch {
			case delta > 0:
				change = "+" + formatTokenCount(delta)
			case delta < 0:
				change = "-" + formatTokenCount(-delta)
			default:
				change = "0"
			}
		} else {
			base, cand, change = number(m.GetBaseline()), number(m.GetCandidate()), number(m.GetChange())
			if m.GetChange() > 0 {
				change = "+" + change
			}
		}
		if m.GetName() == "seconds" {
			if !timed(cmp.GetBaseline()) {
				base, change = "unknown", ""
			}
			if !timed(cmp.GetCandidate()) {
				cand, change = "unknown", ""
			}
		}
		rows = append(rows, row(m.GetTitle(), base, cand, change, t.FG))
	}
	return []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			kit.ListRow(t, "Baseline", treeTitle(cmp.GetBaseline())+" · "+treeTime(cmp.GetBaseline().GetFinished()), ""),
			kit.ListRow(t, "Compared", treeTitle(cmp.GetCandidate())+" · "+treeTime(cmp.GetCandidate().GetFinished()), ""),
		),
		kit.Hairline(t, 1),
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...),
	}
}

// treeTitle returns the label of a tree on one line.
func treeTitle(tree *agentv1.SpawnTree) string {
	r := []rune(strings.Join(strings.Fields(tree.GetLabel()), " "))
	if len(r) == 0 {
		return "Subagents"
	}
	if len(r) > 90 {
		return strings.TrimSpace(string(r[:89])) + "…"
	}
	return string(r)
}

func treeTime(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return "unknown time"
	}
	return ts.AsTime().Local().Format("Jan 2 15:04")
}

func countLabel(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
