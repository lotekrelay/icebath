package memory

import (
	"cmp"
	"context"
	"slices"
	"strings"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// step is something the agent learned, with all that happened to it, or something that happened to a skill that is gone.
type step struct {
	node   *memoryv1.Node
	events []*memoryv1.JourneyEvent
}

func (s step) key() string {
	if s.node != nil {
		return s.node.GetId()
	}
	return "gone:" + s.events[0].GetName()
}

func (s step) when() *timestamppb.Timestamp {
	if s.node != nil {
		return s.node.GetWhen()
	}
	return s.events[len(s.events)-1].GetAt()
}

// steps puts the events of the journey to what they are about, the newest first.
func steps(j *memoryv1.JourneyResponse) []step {
	of := map[string][]*memoryv1.JourneyEvent{}
	gone := map[string][]*memoryv1.JourneyEvent{}
	for _, e := range j.GetEvents() {
		if e.GetNode() != "" {
			of[e.GetNode()] = append(of[e.GetNode()], e)
		} else {
			gone[e.GetName()] = append(gone[e.GetName()], e)
		}
	}
	var all []step
	for _, n := range j.GetNodes() {
		all = append(all, step{n, of[n.GetId()]})
	}
	for _, events := range gone {
		all = append(all, step{events: events})
	}
	slices.SortStableFunc(all, func(a, b step) int {
		return cmp.Or(b.when().AsTime().Compare(a.when().AsTime()), strings.Compare(a.key(), b.key()))
	})
	return all
}

// rewriting is a node and its new text.
type rewriting struct{ id, text string }

// learned is what the agent learned over time: its notes and the skills it wrote or used.
var learned = component.View(func(c *state.Ctx) element.Node {
	words, tell := link.Words(c), kit.UseTell(c)
	kind, only := state.UseState(c, "")
	edited, edit := state.UseState(c, "")
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*memoryv1.JourneyResponse, error) {
		return memoryv1connect.NewMemoryServiceClient(conn).Journey(ctx, &memoryv1.JourneyRequest{Kind: kind})
	}, kind).On(c, "skills", link.TopicSessions)
	state.UseInterval(c, readEvery, now.Reload)
	rewrite := link.Do(c, link.Act[rewriting]{Name: "Change what was learned", Inline: true, Done: func(_ rewriting, out link.Outcome) { now.Reload(); tell("Change what was learned", out) },
		Call: func(ctx context.Context, conn link.Conn, r rewriting) (link.Outcome, error) {
			done, err := memoryv1connect.NewMemoryServiceClient(conn).EditNode(ctx, &memoryv1.EditNodeRequest{Id: r.id, Text: r.text})
			return link.Did(kit.Plain(done.GetMessage())), err
		}})
	remove := link.Do(c, link.Act[string]{Name: "Remove what was learned", Done: func(string, link.Outcome) { now.Reload() },
		Ask: func(id string) *link.Question {
			if name, skill := strings.CutPrefix(id, "skill:"); skill {
				return &link.Question{Title: "Archive the skill " + kit.Plain(name) + "?", Text: "The agent no longer sees it. You can restore it under Skills, in Upkeep.", Yes: "Archive", Danger: true}
			}
			return &link.Question{Title: "Forget this note?", Text: "It is deleted from the agent's notes and cannot be brought back.", Yes: "Forget it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			done, err := memoryv1connect.NewMemoryServiceClient(conn).DeleteNode(ctx, &memoryv1.DeleteNodeRequest{Id: id})
			return link.Did(kit.Plain(done.GetMessage())), err
		}})

	j, _ := now.Value()
	next, showing := nextKind(j.GetNodeKinds(), kind)
	turn := ui.Can("Show "+strings.ToLower(next.title), "v", func() { only(next.kind) })
	ui.UseCommands(c, turn)
	var shown element.Node
	if edited != "" {
		shown = change(changeProps{id: edited, shut: func() { edit("") }, send: rewrite.Submit})
	}
	return element.Fragment(ui.Page([]element.Node{ui.Buttons(false, turn), ui.Quiet(showing), count(words, len(j.GetNodes()))},
		ui.Show(now, func(j *memoryv1.JourneyResponse) element.Node {
			titles := map[string]string{}
			for _, h := range j.GetHappenings() {
				titles[h.GetKind()] = h.GetTitle()
			}
			return ui.Browse(ui.Browser[step]{Label: "Journey", Items: steps(j), Key: step.key,
				Group: func(s step) string { return words.Day(s.when().AsTime().Local()) },
				Row:   stepRow,
				Text: func(s step) string {
					return s.node.GetDetail() + " " + s.node.GetCategory() + " " + strings.Join(s.node.GetRelated(), " ")
				},
				Detail: func(s step) element.Node { return stepDetail(stepProps{s, titles}).Key(s.key()) },
				Commands: func(s step) []ui.Command {
					if s.node == nil {
						return nil
					}
					last := "Forget"
					if s.node.GetKind() == "skill" {
						last = "Archive"
					}
					return []ui.Command{ui.Can("Change", "e", func() { edit(s.node.GetId()) }), ui.Do(last, "x", remove, s.node.GetId())}
				},
				Empty: ui.Empty("Nothing learned yet", "Notes and skills the agent writes appear here with when it learned them.", turn)})
		})), shown)
})

type changeProps struct {
	id   string
	shut func()
	send func(context.Context, rewriting) error
}

// change edits the whole text of something learned, once it is read.
var change = component.New(func(c *state.Ctx, p changeProps) element.Node {
	whole := useNode(c, p.id)
	first := state.UseRef[*memoryv1.NodeResponse](c, nil) // What is typed stays when the text is read again.
	if r, ok := whole.Value(); ok && first.Current == nil {
		first.Current = r
	}
	if first.Current == nil {
		return kit.Reading("Change what was learned", p.shut, ui.Show(whole, func(*memoryv1.NodeResponse) element.Node { return nil }))
	}
	return kit.Ask(kit.AskProps[string]{Title: "Change what was learned", Yes: "Save", Start: first.Current.GetText(), Shut: p.shut,
		Send:   func(ctx context.Context, now string) error { return p.send(ctx, rewriting{p.id, now}) },
		Fields: func(v state.Binding[string]) element.Node { return text("Text", v) }})
})

// count says how much was learned, once something was.
func count(words *lang.Language, n int) element.Node {
	if n == 0 {
		return nil
	}
	return ui.Quiet(words.N(n, "%s thing learned", "%s things learned", words.Number(n)))
}

type kindOf struct{ kind, title string }

// nextKind returns what the list shows after this, and how it is called now.
func nextKind(kinds []*memoryv1.NodeKind, now string) (next kindOf, showing string) {
	all := []kindOf{{"", "Everything"}}
	for _, k := range kinds {
		all = append(all, kindOf{k.GetKind(), k.GetTitle()})
	}
	at := max(slices.IndexFunc(all, func(k kindOf) bool { return k.kind == now }), 0)
	return all[(at+1)%len(all)], all[at].title
}

func stepRow(s step) ui.Row {
	if s.node == nil {
		last := s.events[len(s.events)-1]
		return ui.Row{State: ui.Off, Name: kit.Plain(last.GetName()), About: kit.Plain(last.GetWhat()), Status: "Gone"}
	}
	r := ui.Row{Name: brief(s.node.GetName()), Status: s.node.GetKindTitle()}
	if s.node.GetKind() == "skill" {
		r.About = kit.Plain(s.node.GetDetail())
		switch s.node.GetState() {
		case "stale":
			r.State = ui.Attention
		case "archived":
			r.State = ui.Off
		}
	}
	return r
}

type stepProps struct {
	step
	titles map[string]string // What the server calls each kind of event.
}

func timeline(words *lang.Language, p stepProps) element.Node {
	var facts kit.Facts
	for _, e := range slices.Backward(p.events) {
		facts.Add(cmp.Or(p.titles[e.GetKind()], e.GetKind()), kit.At(words, e.GetAt()), e.GetWhat())
	}
	if len(facts) == 0 {
		return nil
	}
	return kit.Section("What happened", ui.Sheet(facts...))
}

// stepDetail shows the whole text of something learned, and all that happened to it.
var stepDetail = component.New(func(c *state.Ctx, p stepProps) element.Node {
	words := link.Words(c)
	if p.node == nil {
		return timeline(words, p)
	}
	return learnedDetail(p)
})

var learnedDetail = component.New(func(c *state.Ctx, p stepProps) element.Node {
	words, l := link.Words(c), state.Use(c, link.Current)
	n := p.node
	node := useNode(c, n.GetId())
	var facts kit.Facts
	if n.GetKind() == "skill" {
		facts.Add("Category", n.GetCategory())
		facts.Add("Standing", n.GetState())
		if n.GetUses() > 0 {
			facts.Add("Used", words.N(int(n.GetUses()), "%s time", "%s times", words.Number(n.GetUses())))
		}
		if n.GetPinned() {
			facts.Add("Pinned", "Yes", "Unpin it under Skills, in Upkeep, before you archive it.")
		}
	}
	facts.Add("Goes with", strings.Join(n.GetRelated(), ", "))
	if n.GetKind() == "skill" {
		facts.Add("Where", n.GetPath())
	}
	text := ui.Show(node, func(r *memoryv1.NodeResponse) element.Node {
		if r.GetSkill() {
			return component.Markdown(component.MarkdownProps{Content: kit.Plain(r.GetText()), WrapCode: true, OnLinkClick: l.Follow})
		}
		return whole(r.GetText())
	})
	if r, ok := node.Value(); ok && !r.GetSkill() && whole(r.GetText()) == nil {
		text = nil // The title shows all of it.
	}
	var sheet element.Node
	if len(facts) > 0 {
		sheet = ui.Sheet(facts...)
	}
	return kit.Stack(text, sheet, timeline(words, p))
})

func useNode(c *state.Ctx, id string) link.Data[*memoryv1.NodeResponse] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (*memoryv1.NodeResponse, error) {
		return memoryv1connect.NewMemoryServiceClient(conn).Node(ctx, &memoryv1.NodeRequest{Id: id})
	}, id).On(c, "skills")
}
