package memory

import (
	"context"

	"github.com/google/uuid"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// nodeProps are the props of nodePage.
type nodeProps struct {
	ref     string // Node ID, or another reference that resolve accepts
	changed func() // Called after the node changes
	leave   func() // Leaves the page
	inside  bool   // The page replaces the journey, so it needs a button that opens the journey
}

// nodeRead is a node with its full text.
type nodeRead struct {
	node  *memoryv1.Node   // Nil if the journey does not have the node
	text  string           // Full text
	skill bool             // The text is a skill's document
	all   []*memoryv1.Node // Every node on the journey
}

// nodePage shows a skill's or a note's full text and its linked skills. It is a function because it opens other node pages, and a
// variable cannot refer to itself in its own initializer.
func nodePage(props nodeProps) *element.Element {
	return element.New(renderNode, props)
}

// renderNode draws a nodePage.
func renderNode(c *state.Ctx, props nodeProps) element.Node {
	env := kit.Use(c)
	// A note's ID depends on its text, so editing the note changes the ID.
	ref := state.UseMemo(c, func() *state.Store[string] { return state.NewStore(props.ref) }, state.OnMount)
	read := kit.UseQuery(c, func(ctx context.Context) (*nodeRead, error) {
		r, err := notes(env).Journey(ctx, &memoryv1.JourneyRequest{})
		if err != nil {
			return nil, err
		}
		node := resolve(r.GetNodes(), ref.Get())
		if node == nil {
			return &nodeRead{all: r.GetNodes()}, nil
		}
		whole, err := notes(env).Node(ctx, &memoryv1.NodeRequest{Id: node.GetId()})
		if err != nil {
			return nil, err
		}
		return &nodeRead{node: node, text: whole.GetText(), skill: whole.GetSkill(), all: r.GetNodes()}, nil
	})
	back := kit.Action{Label: kit.T("The whole journey"), Key: "b", Hidden: !props.inside, Do: props.leave}
	return kit.Load(read, func(r *nodeRead) element.Node {
		n := r.node
		if n == nil {
			return kit.Body(kit.BodyProps{Actions: []kit.Action{back}},
				kit.Quiet(kit.T("Nothing on the journey matches \"%s\".", ref.Get())))
		}
		actions := append([]kit.Action{back}, nodeActions(env, n, func(id string) {
			props.changed()
			if id == "" {
				props.leave()
				return
			}
			ref.Set(id)
			read.Reload()
		})...)
		uses, file := "", kit.T("Note")
		if r.skill {
			uses, file = kit.N(n.GetUses(), "%d time", "%d times", n.GetUses()), kit.T("Skill")
		}
		return kit.Body(kit.BodyProps{About: aboutNode(n), Group: file, Actions: actions},
			kit.Facts(
				kit.Fact{Label: kit.T("Kind"), Value: n.GetKindTitle()},
				kit.Fact{Label: kit.T("Category"), Value: categoryOf(n)},
				kit.Fact{Label: kit.T("State"), Value: stateText(n)},
				kit.Fact{Label: kit.T("Learned"), Value: when(n.GetWhen())},
				kit.Fact{Label: kit.T("Used"), Value: uses},
				kit.Fact{Label: kit.T("File"), Value: n.GetPath()},
				kit.Fact{Label: kit.T("Linked skills"), Node: links(env, r, props.changed)},
			),
			scroll(document(r.text)),
		)
	})
}

// aboutNode returns a skill's description. It returns an empty string if the node is a note, because the page
// already shows the note's text.
func aboutNode(n *memoryv1.Node) string {
	if n.GetKind() == kindSkill {
		return line(n.GetDetail())
	}
	return ""
}

// categoryOf returns a skill's category. It returns an empty string if the node is a note, because a note's
// category is its file, which its kind already shows.
func categoryOf(n *memoryv1.Node) string {
	if n.GetKind() == kindSkill {
		return kit.Humanize(n.GetCategory())
	}
	return ""
}

// links returns a button for each linked skill, or nil if there are no linked skills.
func links(env *kit.Env, r *nodeRead, changed func()) element.Node {
	var all []kit.Action
	for _, name := range r.node.GetRelated() {
		all = append(all, kit.Action{Label: name, Do: func() { openNode(env, name, kindSkill+":"+name, changed) }})
	}
	if len(all) == 0 {
		return nil
	}
	return kit.Buttons(all...)
}

// nodeActions returns a node's actions. After a change they call changed with the node's new ID, or with an empty string if the node
// was removed.
func nodeActions(env *kit.Env, n *memoryv1.Node, changed func(id string)) []kit.Action {
	remove := kit.Action{Label: kit.T("Remove"), Confirm: kit.T("Remove this note? The agent forgets it, and you cannot undo this.\n\n%s",
		clip(n.GetDetail(), 300))}
	if n.GetKind() == kindSkill {
		remove = kit.Action{Label: kit.T("Archive"), Confirm: kit.T("Archive the skill %s? The agent stops using it. "+
			"The skill curator can restore it.", n.GetName())}
	}
	remove.Key, remove.Tone = "d", style.Danger
	remove.Run = func(ctx context.Context) error {
		answer, err := notes(env).DeleteNode(ctx, &memoryv1.DeleteNodeRequest{Id: n.GetId(), RequestId: uuid.NewString()})
		if err == nil {
			told(env, n.GetName(), answer.GetMessage())
			changed("")
		}
		return err
	}
	return []kit.Action{{Label: kit.T("Edit"), Key: "e", Run: func(ctx context.Context) error { return editNode(ctx, env, n, changed) }}, remove}
}

// editNode opens a node's full text in an editor.
func editNode(ctx context.Context, env *kit.Env, n *memoryv1.Node, changed func(id string)) error {
	whole, err := notes(env).Node(ctx, &memoryv1.NodeRequest{Id: n.GetId()})
	if err != nil {
		return err
	}
	about := kit.T("Every new session reads this note.")
	if whole.GetSkill() {
		about = kit.T("This is the skill's document. Its name and description are between the dashed lines at the top.")
	}
	editText(env, kit.T("Edit %s", clip(n.GetName(), 40)), textProps{label: kit.T("Text"), about: about, text: whole.GetText(),
		save: func(ctx context.Context, text string) error {
			answer, err := notes(env).EditNode(ctx, &memoryv1.EditNodeRequest{Id: n.GetId(), Text: text, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			told(env, n.GetName(), answer.GetMessage())
			changed(editedID(ctx, env, n, text))
			return nil
		}})
	return nil
}

// editedID returns a node's ID after an edit. A skill keeps its ID, and a note is looked up by its new text.
func editedID(ctx context.Context, env *kit.Env, n *memoryv1.Node, text string) string {
	if n.GetKind() == kindSkill {
		return n.GetId()
	}
	r, err := notes(env).Journey(ctx, &memoryv1.JourneyRequest{Kind: kindNote})
	if err != nil {
		return n.GetId()
	}
	for _, other := range r.GetNodes() {
		if other.GetCategory() == n.GetCategory() && line(other.GetDetail()) == line(text) {
			return other.GetId()
		}
	}
	return n.GetId()
}
