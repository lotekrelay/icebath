package memory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Journey tabs.
const (
	tabTimeline = "timeline"
	tabTree     = "tree"
	tabList     = "list"
)

// Journey node kinds.
const (
	kindSkill = "skill"
	kindNote  = "memory"
)

// typing is how long a search waits after the last keystroke.
const typing = 250 * time.Millisecond

// journeyPlace is the part of the view that a /journey argument opens.
type journeyPlace struct {
	tab   string
	kind  string // Kind of node to show. Empty means every kind.
	query string // Words to search for
	node  string // Node to show, given as an ID, the start of an ID, or a skill's name
}

// parseJourney reads the /journey argument.
func parseJourney(arg string) journeyPlace {
	verb, rest := verbOf(arg)
	switch verb {
	case "list", "ls":
		return journeyPlace{tab: tabList}
	case "skills":
		return journeyPlace{tab: tabList, kind: kindSkill}
	case "notes":
		return journeyPlace{tab: tabList, kind: kindNote}
	case "find", "search":
		return journeyPlace{tab: tabList, query: strings.Trim(rest, `"`)}
	case "show", "view", "edit", "delete", "remove", "rm":
		// The rest of the argument is the new text or the word that confirmed a removal.
		name, _ := wordOf(rest)
		return journeyPlace{tab: tabTimeline, node: name}
	}
	return journeyPlace{tab: tabTimeline}
}

// resolve finds the node that matches a word, using the same rules as /journey.
func resolve(nodes []*memoryv1.Node, word string) *memoryv1.Node {
	for _, id := range []string{word, kindSkill + ":" + word} {
		for _, n := range nodes {
			if n.GetId() == id {
				return n
			}
		}
	}
	var found []*memoryv1.Node
	for _, n := range nodes {
		if strings.HasPrefix(n.GetId(), word) || strings.EqualFold(n.GetName(), word) {
			found = append(found, n)
		}
	}
	if len(found) == 1 {
		return found[0]
	}
	return nil
}

// journeyView shows the journey, or a node's page if the argument asks for a node.
var journeyView = component.New(func(c *state.Ctx, at journeyPlace) element.Node {
	place, goTo := state.UseState(c, at)
	if place.node != "" {
		return nodePage(nodeProps{ref: place.node, changed: func() {}, leave: func() { goTo(journeyPlace{tab: tabTimeline}) }, inside: true}).Key("node")
	}
	return journeyTabs(place).Key("journey")
})

// wanted is the journey's filter.
type wanted struct {
	kind, words string
}

// journeyTabs shows the agent's skills and notes as a timeline, a tree and a list.
var journeyTabs = component.New(func(c *state.Ctx, at journeyPlace) element.Node {
	env := kit.Use(c)
	narrowed := state.UseMemo(c, func() *state.Store[wanted] {
		return state.NewStore(wanted{kind: at.kind, words: at.query})
	}, state.OnMount)
	want := state.Use(c, narrowed)
	learned := kit.UseQuery(c, func(ctx context.Context) (*memoryv1.JourneyResponse, error) {
		now := narrowed.Get()
		return notes(env).Journey(ctx, &memoryv1.JourneyRequest{Kind: now.kind, Query: strings.TrimSpace(now.words)})
	})
	useReload(c, learned.Reload, want.kind, state.UseDebounce(c, want.words, typing), kit.UseSession(c).Busy)
	field := state.UseRef(c, component.TextHandle{})

	search := kit.Action{Label: kit.T("Search"), Key: "s", Do: func() { field.Current.Focus() }}
	reload := kit.Action{Label: kit.T("Reload"), Key: "r", Do: learned.Reload}
	return kit.Body(kit.BodyProps{
		About:   kit.T("The skills the agent wrote or used and the notes it saved, over time."),
		Actions: []kit.Action{search, reload},
	},
		kit.Load(learned, func(r *memoryv1.JourneyResponse) element.Node {
			props := learnedProps{journey: r, narrowed: want != wanted{}, reload: learned.Reload}
			return stack(
				component.Row(component.Props{Gap: 2, FlexShrink: style.Off, AlignItems: style.Center},
					component.Input(component.InputProps{TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{Label: kit.T("Words"), Style: style.Style{Width: 34}},
							Value: state.Bind(want.words, func(next string) {
								narrowed.Update(func(now wanted) wanted { now.words = next; return now })
							}),
						},
						Ref: field, Placeholder: kit.T("Words in a skill or a note"),
					}}),
					component.RadioGroup(component.RadioGroupProps[string]{
						Field: component.Field[string]{
							Props: component.Props{Label: kit.T("Show"), Style: style.Style{FlexDirection: style.Row}},
							Value: state.Bind(want.kind, func(next string) {
								narrowed.Update(func(now wanted) wanted { now.kind = next; return now })
							}),
						},
						Choices: component.Choices[string]{Options: kindChoices(r.GetNodeKinds())},
					}),
				),
				kit.Quiet(summary(r)),
				kit.Tabs(at.tab,
					kit.Tab{ID: tabTimeline, Label: kit.T("Timeline"), Badge: badge(len(r.GetEvents())), Content: timelineTab(props)},
					kit.Tab{ID: tabTree, Label: kit.T("Tree"), Content: treeTab(props)},
					kit.Tab{ID: tabList, Label: kit.T("List"), Badge: badge(len(r.GetNodes())), Content: listTab(props)},
				),
			)
		}),
	)
})

// kindChoices returns a choice for each kind of node, after a first choice that shows everything.
func kindChoices(kinds []*memoryv1.NodeKind) []component.Choice[string] {
	all := []component.Choice[string]{{Item: component.Item{ID: "all", Label: kit.T("Everything")}, Value: ""}}
	for _, k := range kinds {
		all = append(all, component.Choice[string]{Item: component.Item{ID: k.GetKind(), Label: k.GetTitle()}, Value: k.GetKind()})
	}
	return all
}

// summary returns the number of skills, notes and links, the dates they span, and how often each kind of event happened.
func summary(r *memoryv1.JourneyResponse) string {
	skills, saved := 0, 0
	var first, last time.Time
	for _, n := range r.GetNodes() {
		if n.GetKind() == kindSkill {
			skills++
		} else {
			saved++
		}
		if n.GetWhen() == nil {
			continue
		}
		at := n.GetWhen().AsTime()
		if first.IsZero() || at.Before(first) {
			first = at
		}
		if at.After(last) {
			last = at
		}
	}
	parts := []string{
		kit.N(skills, "%d skill", "%d skills", skills),
		kit.N(saved, "%d note", "%d notes", saved),
		kit.N(r.GetEdges(), "%d link", "%d links", r.GetEdges()),
	}
	said := strings.Join(parts, ", ")
	if !first.IsZero() {
		said = kit.T("%s, from %s to %s", said, kit.Short(first), kit.Short(last))
	}
	happened := map[string]int{}
	for _, e := range r.GetEvents() {
		happened[e.GetKind()]++
	}
	var counts []string
	for _, h := range r.GetHappenings() {
		if n := happened[h.GetKind()]; n > 0 {
			counts = append(counts, fmt.Sprintf("%s: %s", h.GetTitle(), kit.Number(n)))
		}
	}
	if len(counts) > 0 {
		said += "\n" + strings.Join(counts, ", ")
	}
	return said
}

// learnedProps are the journey tabs' props.
type learnedProps struct {
	journey  *memoryv1.JourneyResponse
	narrowed bool // A search or a filter is active
	reload   func()
}

// nothing returns the text for an empty tab.
func (p learnedProps) nothing() string {
	if p.narrowed {
		return kit.T("Nothing on the journey matches your search or filter.")
	}
	return kit.T("The agent has not learned anything yet. Its notes and the skills it writes show here.")
}

// openNode opens a node's page.
func openNode(env *kit.Env, title, id string, changed func()) {
	env.Push(title, nodePage(nodeProps{ref: id, changed: changed, leave: func() { env.Back() }}))
}

// timelineTab shows the journey's events in a table, newest first.
var timelineTab = component.New(func(c *state.Ctx, props learnedProps) element.Node {
	env := kit.Use(c)
	titles := map[string]string{}
	for _, h := range props.journey.GetHappenings() {
		titles[h.GetKind()] = h.GetTitle()
	}
	events := slices.Clone(props.journey.GetEvents())
	slices.Reverse(events)
	return fitting(func(wide bool) element.Node {
		return kit.Table(kit.TableProps[*memoryv1.JourneyEvent]{
			Label: kit.T("Timeline"), Items: events, Empty: props.nothing(),
			Columns: columns(wide, []kit.Column[*memoryv1.JourneyEvent]{
				{Title: kit.T("When"), Width: 17, Quiet: true, Text: func(e *memoryv1.JourneyEvent) string { return short(e.GetAt()) }},
				{Title: kit.T("Event"), Width: 18, Text: func(e *memoryv1.JourneyEvent) string { return kit.Or(titles[e.GetKind()], e.GetKind()) },
					Tone: func(e *memoryv1.JourneyEvent) style.Tone { return eventTone(e.GetKind()) }},
				{Title: kit.T("Skill or note"), Width: style.Fr(3), Text: (*memoryv1.JourneyEvent).GetName},
				{Title: kit.T("Details"), Width: style.Fr(2), Quiet: true, Text: (*memoryv1.JourneyEvent).GetWhat},
			}, kit.T("Details")),
			NoSort: true,
			OnOpen: func(e *memoryv1.JourneyEvent) {
				if e.GetNode() == "" {
					env.Notify(style.Neutral, e.GetName(), kit.T("This skill is not on the journey anymore."))
					return
				}
				openNode(env, e.GetName(), e.GetNode(), props.reload)
			},
		})
	})
})

// eventTone returns the color for a kind of event.
func eventTone(kind string) style.Tone {
	switch kind {
	case "remembered":
		return style.Secondary
	case "learned":
		return style.Success
	case "changed":
		return style.Warning
	}
	return style.Neutral
}

// listTab shows the nodes in a table.
var listTab = component.New(func(c *state.Ctx, props learnedProps) element.Node {
	env := kit.Use(c)
	return fitting(func(wide bool) element.Node {
		return kit.Table(kit.TableProps[*memoryv1.Node]{
			Label: kit.T("Skills and notes"), Items: props.journey.GetNodes(), Key: (*memoryv1.Node).GetId, Empty: props.nothing(),
			Columns: columns(wide, []kit.Column[*memoryv1.Node]{
				{Title: kit.T("Kind"), Width: 14, Text: (*memoryv1.Node).GetKindTitle},
				{Title: kit.T("Name"), Width: style.Fr(1), Text: (*memoryv1.Node).GetName},
				{Title: kit.T("State"), Width: 12, Quiet: true, Text: stateText},
				{Title: kit.T("Uses"), Width: 6, Align: style.End, Text: func(n *memoryv1.Node) string {
					if n.GetKind() != kindSkill {
						return ""
					}
					return kit.Number(n.GetUses())
				}},
				{Title: kit.T("Learned"), Width: 17, Quiet: true, Text: func(n *memoryv1.Node) string { return short(n.GetWhen()) }},
			}, kit.T("State")),
			OnOpen:  func(n *memoryv1.Node) { openNode(env, n.GetName(), n.GetId(), props.reload) },
			Actions: func(n *memoryv1.Node) []kit.Action { return nodeActions(env, n, func(string) { props.reload() }) },
		})
	})
})

// stateText returns a skill's state. Notes do not have a state, so the text is empty.
func stateText(n *memoryv1.Node) string {
	said := ""
	switch n.GetState() {
	case "":
	case "active":
		said = kit.T("Active")
	case "stale":
		said = kit.T("Not used")
	case "archived":
		said = kit.T("Archived")
	default:
		said = kit.Humanize(n.GetState())
	}
	if n.GetPinned() {
		return kit.T("Pinned")
	}
	return said
}

// branch is a tree item, which is a kind of node, a category or a node.
type branch struct {
	key   string
	title string
	count int
	node  *memoryv1.Node // Nil for a kind or a category
	below []branch
}

// branches sorts a journey's nodes into a tree, with skills grouped by category and notes grouped by file.
func branches(r *memoryv1.JourneyResponse) []branch {
	leaf := func(n *memoryv1.Node) branch { return branch{key: n.GetId(), title: n.GetName(), node: n} }
	var roots []branch
	skills := branch{key: "kind/" + kindSkill, title: kit.T("Skills")}
	for _, k := range r.GetNodeKinds() {
		if k.GetKind() == kindSkill {
			skills.title = k.GetTitle()
		}
	}
	for _, category := range r.GetCategories() {
		in := branch{key: "category/" + category.GetName(), title: category.GetTitle(), count: int(category.GetCount())}
		for _, n := range r.GetNodes() {
			if n.GetKind() == kindSkill && n.GetCategory() == category.GetName() {
				in.below = append(in.below, leaf(n))
			}
		}
		skills.below = append(skills.below, in)
		skills.count += len(in.below)
	}
	if skills.count > 0 {
		roots = append(roots, skills)
	}
	at := map[string]int{}
	for _, n := range r.GetNodes() {
		if n.GetKind() == kindSkill {
			continue
		}
		i, ok := at[n.GetCategory()]
		if !ok {
			i = len(roots)
			at[n.GetCategory()] = i
			roots = append(roots, branch{key: "file/" + n.GetCategory(), title: n.GetKindTitle()})
		}
		roots[i].below = append(roots[i].below, leaf(n))
		roots[i].count++
	}
	return roots
}

// treeTab shows the nodes in a tree, grouped by kind and category.
var treeTab = component.New(func(c *state.Ctx, props learnedProps) element.Node {
	env := kit.Use(c)
	roots := branches(props.journey)
	open := state.UseBinding(c, state.Default(func() []string {
		var all []string
		for _, b := range roots {
			all = append(all, b.key)
			for _, in := range b.below {
				if in.node == nil {
					all = append(all, in.key)
				}
			}
		}
		return all
	}()))
	selected, choose := state.UseState(c, "")
	var actions []kit.Action
	for _, n := range props.journey.GetNodes() {
		if n.GetId() == selected {
			actions = nodeActions(env, n, func(string) { props.reload() })
		}
	}
	kit.UseActions(c, kit.T("Skills and notes"), actions...)
	if len(roots) == 0 {
		return kit.Empty(props.nothing())
	}
	return stack(
		component.Tree(component.TreeProps[branch]{
			Collection: component.Collection[branch]{
				Props: component.Props{Label: kit.T("Skills and notes"), Style: kit.Fill}, Items: roots,
				ItemKey: func(b branch) string { return b.key }, ItemText: func(b branch) string { return b.title },
				Selected: state.Bind(selected, choose),
				OnActivate: func(e component.Entry[branch]) {
					if n := e.Item.node; n != nil {
						openNode(env, n.GetName(), n.GetId(), props.reload)
					}
				},
			},
			Children: func(b branch) []branch { return b.below },
			Leaf:     func(b branch) bool { return b.node != nil },
			Expanded: open,
			Branches: style.FrameRounded,
			Render: func(e component.Entry[branch]) element.Node {
				b := e.Item
				if b.node == nil {
					return component.Row(component.Props{Gap: 1}, kit.Strong(b.title), kit.Quiet(kit.Number(b.count)))
				}
				var pinned element.Node
				if b.node.GetPinned() {
					pinned = kit.Badge(kit.T("Pinned"), style.Primary)
				}
				return component.Row(component.Props{Gap: 1},
					component.Text(b.title, style.Style{TextWrap: style.WrapTruncate, MinWidth: style.Zero}), pinned, kit.Quiet(short(b.node.GetWhen())))
			},
		}),
		kit.Buttons(actions...),
	)
})
