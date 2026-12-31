package fleet

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// kept is a saved tree with how many subagents it has.
type kept struct {
	*agentv1.SpawnTree
	count int32
}

type earlierProps struct {
	working int  // How many subagents work now.
	every   bool // Those of every conversation, not of this one alone.
	all     func(every bool)
}

// earlier lists the subagents of earlier replies, which the server saves once the last of a reply ended.
var earlier = component.New(func(c *state.Ctx, p earlierProps) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	every, all := p.every, p.all
	first, mark := state.UseState(c, "") // The tree that waits for another to compare it with.
	selected, choose := state.UseState(c, "")
	trees := link.Load(c, func(ctx context.Context, conn link.Conn) ([]kept, error) {
		got, err := agentv1connect.NewAgentServiceClient(conn).Trees(ctx, &agentv1.TreesRequest{SessionId: chat.ID, Profile: chat.Profile, Every: every})
		found := make([]kept, len(got.GetTrees()))
		for i, tree := range got.GetTrees() {
			found[i].SpawnTree = tree
			if i < len(got.GetCounts()) {
				found[i].count = got.GetCounts()[i]
			}
		}
		return found, err
	}, chat.ID, chat.Profile, every)
	useReread(c, trees, p.working)

	found, _ := trees.Value()
	// The first one that the filter leaves is under the cursor while the chosen one is filtered away.
	query, look := state.UseState(c, "")
	at := slices.IndexFunc(found, func(k kept) bool { return k.GetPath() == selected && holds(title(k.SpawnTree), query) })
	if at < 0 {
		at = slices.IndexFunc(found, func(k kept) bool { return holds(title(k.SpawnTree), query) })
	}
	key := ""
	if at >= 0 {
		key = found[at].GetPath()
	}
	usePin(c, selected, key, query == "", choose)
	label := "Every conversation"
	if every {
		label = "This conversation alone"
	}
	commands := []ui.Command{}
	open := func(path string) { chat.Show(thread.Agents, address{saved: path}.String()) }
	if at >= 0 {
		on := found[at]
		against := ui.Can("Compare", "c", func() { mark(on.GetPath()) })
		switch first {
		case "":
		case on.GetPath():
			against = ui.Can("Do not compare", "c", func() { mark("") })
		default:
			against = ui.Can("Compare with the marked one", "c", func() {
				mark("")
				chat.Show(thread.Agents, address{saved: first, with: on.GetPath()}.String())
			})
		}
		commands = append(commands, against)
		if on.GetSessionId() != chat.ID {
			commands = append(commands, ui.Can("Open that conversation", "o", func() { chat.Open(chat.Profile, on.GetSessionId()) }))
		}
	}
	commands = append(commands, ui.Can(label, "e", func() { all(!every) }))
	ui.UseCommands(c, commands...)
	return ui.Show(trees, func(found []kept) element.Node {
		if len(found) == 0 && !every {
			return ui.Empty("No earlier subagents", "Once a reply ends, the subagents it started are kept here, with what each did and used.",
				ui.Can(label, "e", func() { all(true) }))
		}
		if len(found) == 0 {
			return ui.Empty("No earlier subagents", "No reply of any conversation in this profile started subagents.", ui.Can(label, "e", func() { all(false) }))
		}
		var hint element.Node
		if first != "" {
			hint = ui.Status(ui.Attention, "One is marked. Go to another and press c to compare them.")
		}
		buttons := commands
		if key != "" {
			buttons = append([]ui.Command{ui.Can("Open", "enter", func() { open(key) })}, commands...)
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), hint,
			replies(repliesProps{found, first, chat.ID, state.Bind(key, choose), state.Bind(query, look), open, words}),
			component.Col(component.Props{FlexShrink: style.Off}, ui.Buttons(false, buttons...)))
	})
})

type repliesProps struct {
	found    []kept
	marked   string
	here     string
	selected state.Binding[string]
	query    state.Binding[string]
	open     func(path string)
	words    *lang.Language
}

// replies is the list of saved trees, the newest first.
var replies = component.New(func(c *state.Ctx, p repliesProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	props := component.ListProps[kept]{Render: func(e component.Entry[kept]) element.Node {
		about := []string{counted(p.words, e.Item.count, "%s subagent", "%s subagents")}
		if d := lasted(e.Item.SpawnTree); d > 0 {
			about = append(about, span(p.words, d))
		}
		if e.Item.GetSessionId() != p.here {
			about = append(about, "another conversation")
		}
		var chosen element.Node
		if e.Key == p.marked {
			chosen = component.Col(component.Props{FlexShrink: style.Off}, ui.Status(ui.Attention, "marked"))
		}
		return component.Col(component.Props{Style: ui.Fill},
			component.Row(component.Props{Gap: 2}, component.Text(title(e.Item.SpawnTree), ui.Line, ui.Fill), chosen,
				ui.Quiet(p.words.Ago(time.Since(e.Item.GetFinished().AsTime())), ui.Line, style.Style{FlexShrink: style.Off})),
			ui.Quiet(strings.Join(about, ", "), ui.Line))
	}}
	props.Ref, props.Label, props.Items, props.Selected, props.Style, props.ScrollMargin = list, "Earlier replies", p.found, p.selected, ui.Fill, 1
	props.ItemKey = func(k kept) string { return k.GetPath() }
	props.ItemText = func(k kept) string { return title(k.SpawnTree) }
	props.Filter = component.Filter{Show: len(p.found) >= filterFrom, Placeholder: "Filter earlier replies", Query: p.query}
	props.OnActivate = func(e component.Entry[kept]) { p.open(e.Key) }
	return component.List(props)
})

func title(tree *agentv1.SpawnTree) string { return cmp.Or(flat(tree.GetLabel()), "Subagents") }

// lasted returns how long the subagents of a saved tree took from the first start to the end of the last, 0 when that is not known.
func lasted(tree *agentv1.SpawnTree) time.Duration {
	from, began := moment(tree.GetStarted())
	to, over := moment(tree.GetFinished())
	if !began || !over {
		return 0
	}
	return to.Sub(from)
}

type savedProps struct {
	at address
	shape
}

// saved shows the subagents of an earlier reply as the tree they were.
var saved = component.New(func(c *state.Ctx, p savedProps) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	tree := link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.SpawnTree, error) {
		agent, path := agentv1connect.NewAgentServiceClient(conn), p.at.saved
		if place, err := strconv.Atoi(path); err == nil {
			got, err := agent.Trees(ctx, &agentv1.TreesRequest{SessionId: chat.ID, Profile: chat.Profile, Limit: int32(place)})
			if err != nil {
				return nil, err
			}
			if place < 1 || place > len(got.GetTrees()) {
				return nil, errors.New("This conversation has no reply with subagents that far back.")
			}
			path = got.GetTrees()[place-1].GetPath()
		}
		got, err := agent.LoadTree(ctx, &agentv1.LoadTreeRequest{Path: path, Profile: chat.Profile})
		return got.GetTree(), err
	}, p.at.saved, chat.ID, chat.Profile)
	return ui.Show(tree, func(t *agentv1.SpawnTree) element.Node {
		all := gather(t.GetSubagents(), nil)
		var opened element.Node
		if i := slices.IndexFunc(all, func(a *agent) bool { return a.GetId() == p.at.id }); i >= 0 {
			opened = reader(readerProps{agent: all[i], session: t.GetSessionId()}).Key(p.at.id)
		}
		return component.Col(component.Props{Style: ui.Fill}, element.Activity(opened == nil, component.Col(ui.Filling(component.Props{Gap: 1}),
			component.Col(component.Props{FlexShrink: style.Off}, ui.Title(title(t), ui.Line),
				ui.Quiet("Ended "+words.Ago(time.Since(t.GetFinished().AsTime()))+". "+totals(words, all)+".", ui.Line)),
			grove(groveProps{shape: p.shape, all: all, session: t.GetSessionId(), address: func(id string) address { return address{saved: p.at.saved, id: id} }}))), opened)
	})
})

// compare shows two saved trees measure by measure.
var compare = component.New(func(c *state.Ctx, at address) element.Node {
	chat := state.Use(c, thread.Current)
	inside := state.UseRef(c, element.FragmentHandle{})
	both := link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.CompareTreesResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).CompareTrees(ctx, &agentv1.CompareTreesRequest{SessionId: chat.ID, Profile: chat.Profile,
			Baseline: at.saved, Candidate: at.with})
	}, chat.ID, chat.Profile, at.saved, at.with)
	ui.UseArrival(c, func() ui.Target { return inside.Current })
	open := func(path string) func() { return func() { chat.Show(thread.Agents, address{saved: path}.String()) } }
	commands := []ui.Command{ui.Can("Open first", "f", open(at.saved)), ui.Can("Open second", "s", open(at.with)),
		ui.Can("Swap", "w", func() { chat.Show(thread.Agents, address{saved: at.with, with: at.saved}.String()) })}
	ui.UseCommands(c, commands...)
	return component.Col(ui.Filling(component.Props{Gap: 1, Ref: useReturn(c)}), element.FragmentWithRef(inside, ui.Title("Two replies compared"),
		ui.Buttons(false, commands...), ui.Show(both, func(b *agentv1.CompareTreesResponse) element.Node { return measures(b) })))
})

// measures is the table of a comparison, under what the two replies were.
var measures = component.New(func(c *state.Ctx, b *agentv1.CompareTreesResponse) element.Node {
	words := link.Words(c)
	which := func(label string, t *agentv1.SpawnTree) ui.Fact {
		return ui.Fact{Label: label, Value: title(t), Notes: []string{words.When(t.GetFinished().AsTime().Local())}}
	}
	// A tree without a known start has no time to compare.
	value := func(m *agentv1.TreeMetric, took time.Duration, n float64) string {
		if m.GetName() == "seconds" && took == 0 {
			return "not known"
		}
		return words.Number(rounded(n))
	}
	timeless := lasted(b.GetBaseline()) == 0 || lasted(b.GetCandidate()) == 0
	number := func(of func(*agentv1.TreeMetric) string) func(component.Entry[*agentv1.TreeMetric]) element.Node {
		return func(e component.Entry[*agentv1.TreeMetric]) element.Node { return component.Text(of(e.Item), ui.Line) }
	}
	column := func(title string, of func(*agentv1.TreeMetric) string) component.Column[*agentv1.TreeMetric] {
		return component.Column[*agentv1.TreeMetric]{Title: title, Width: 11, Align: style.End, Cell: number(of)}
	}
	table := component.TableProps[*agentv1.TreeMetric]{Columns: []component.Column[*agentv1.TreeMetric]{
		{Title: "Measure", Cell: number((*agentv1.TreeMetric).GetTitle)},
		column("First", func(m *agentv1.TreeMetric) string { return value(m, lasted(b.GetBaseline()), m.GetBaseline()) }),
		column("Second", func(m *agentv1.TreeMetric) string { return value(m, lasted(b.GetCandidate()), m.GetCandidate()) }),
		column("Change", func(m *agentv1.TreeMetric) string {
			change := rounded(m.GetChange())
			switch {
			case m.GetName() == "seconds" && timeless:
				return ""
			case change > 0:
				return "+" + words.Number(change)
			case change == 0:
				return "same"
			}
			return words.Number(change)
		})}}
	table.Label, table.Items, table.MaxWidth, table.ItemKey = "Measures", b.GetMetrics(), 80, (*agentv1.TreeMetric).GetName
	table.MinHeight, table.FlexShrink = style.Cells(len(b.GetMetrics())+1), style.Off
	return component.ScrollView(component.ScrollViewProps{Label: "Comparison", Style: ui.Fill}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Table(table), ui.Sheet(which("First", b.GetBaseline()), which("Second", b.GetCandidate()))))
})

// rounded cuts a measure to one decimal.
func rounded(n float64) float64 {
	n, _ = strconv.ParseFloat(strconv.FormatFloat(n, 'f', 1, 64), 64)
	return n
}
