package memory

import (
	"context"
	"strings"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// approvalKey is the setting that makes the agent ask before it changes its notes.
const approvalKey = "memory.write_approval"

// waitingTab shows the note changes that are waiting for approval in a table.
var waitingTab = component.New(func(c *state.Ctx, props memoryProps) element.Node {
	env := kit.Use(c)
	pending := props.state.GetPending()
	var ids strings.Builder
	for _, w := range pending {
		ids.WriteString(w.GetId() + " ")
	}
	// The server records when the user last looked at the changes, so that its health check does not report them as overlooked.
	state.UseEffect(c, func() state.Cleanup {
		if len(pending) > 0 {
			env.Go(kit.T("Read the note changes"), func(ctx context.Context) error {
				_, err := notes(env).State(ctx, &memoryv1.StateRequest{Looked: true})
				return err
			})
		}
		return nil
	}, state.On(ids.String()))
	selected := ""
	for _, w := range pending {
		if w.GetId() == props.at.ref {
			selected = props.at.ref
		}
	}

	standing := kit.Banner(style.Neutral, kit.T("The agent changes its notes without asking."))
	toggle := kit.Action{Label: kit.T("Ask before changes"), Key: "p", Run: func(ctx context.Context) error {
		return setApproval(ctx, env, true, props.reload)
	}}
	if props.state.GetApproval() {
		standing = kit.Banner(style.Primary, kit.T("The agent asks before it changes its notes. If nobody is there to answer, the change waits here."))
		toggle = kit.Action{Label: kit.T("Stop asking"), Key: "p", Tone: style.Warning,
			Confirm: kit.T("Let the agent change its notes without asking? Changes that are already waiting stay here until you approve or reject them."),
			Run:     func(ctx context.Context) error { return setApproval(ctx, env, false, props.reload) }}
	}
	many := len(pending) > 1
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Note changes"), Actions: []kit.Action{
		{Label: kit.T("Approve all"), Key: "Y", Hidden: !many,
			Confirm: kit.N(len(pending), "Approve the %d waiting change?", "Approve all %d waiting changes?", len(pending)),
			Run:     func(ctx context.Context) error { return answerAll(ctx, env, pending, true, props.reload) }},
		{Label: kit.T("Reject all"), Key: "N", Tone: style.Danger, Hidden: !many,
			Confirm: kit.N(len(pending), "Reject the %d waiting change? The notes do not change.",
				"Reject all %d waiting changes? The notes do not change.", len(pending)),
			Run: func(ctx context.Context) error { return answerAll(ctx, env, pending, false, props.reload) }},
		toggle,
	}},
		standing,
		kit.Table(kit.TableProps[*memoryv1.Staged]{
			Label: kit.T("Note changes"), Items: pending, Key: (*memoryv1.Staged).GetId, Selected: state.Default(selected),
			Empty: kit.T("No note changes are waiting for approval."),
			Columns: []kit.Column[*memoryv1.Staged]{
				{Title: kit.T("File"), Width: 14, Text: func(w *memoryv1.Staged) string { return titleOf(props.state, w.GetTarget()) }},
				{Title: kit.T("Change"), Width: style.Fr(1), Text: changeText},
				{Title: kit.T("From"), Width: 12, Text: func(w *memoryv1.Staged) string { return originText(w.GetOrigin()) }},
				{Title: kit.T("Since"), Width: 17, Quiet: true, Text: func(w *memoryv1.Staged) string { return short(w.GetCreated()) }},
			},
			OnOpen: func(w *memoryv1.Staged) {
				env.Push(kit.T("Note change"), changePage(changeProps{staged: w, title: titleOf(props.state, w.GetTarget()), reload: props.reload}))
			},
			Actions: func(w *memoryv1.Staged) []kit.Action { return stagedActions(env, w, props.reload) },
		}),
	)
})

// titleOf returns a note file's title.
func titleOf(r *memoryv1.StateResponse, target string) string {
	for _, t := range r.GetTargets() {
		if t.GetName() == target {
			return t.GetTitle()
		}
	}
	return target
}

// originText describes who requested a change.
func originText(origin string) string {
	if strings.Contains(origin, "review") {
		return kit.T("A review")
	}
	return kit.T("The agent")
}

// changeText describes a note change in a single line.
func changeText(w *memoryv1.Staged) string {
	parts := make([]string, len(w.GetChanges()))
	for i, ch := range w.GetChanges() {
		switch {
		case ch.GetBefore() == "":
			parts[i] = kit.T("Add: %s", line(ch.GetAfter()))
		case ch.GetAfter() == "":
			parts[i] = kit.T("Remove: %s", line(ch.GetBefore()))
		default:
			parts[i] = kit.T("Change to: %s", line(ch.GetAfter()))
		}
	}
	return strings.Join(parts, " | ")
}

// changeProps are the props of changePage.
type changeProps struct {
	staged *memoryv1.Staged
	title  string // The note file's title
	reload func()
}

// changePage shows a note change in full.
var changePage = component.New(func(c *state.Ctx, props changeProps) element.Node {
	env := kit.Use(c)
	changes := make([]element.Node, 0, len(props.staged.GetChanges()))
	for _, ch := range props.staged.GetChanges() {
		title := kit.T("Changes a note")
		switch {
		case ch.GetBefore() == "":
			title = kit.T("Adds a note")
		case ch.GetAfter() == "":
			title = kit.T("Removes a note")
		}
		changes = append(changes, kit.Section(title, component.DiffView(component.DiffViewProps{
			Old: ch.GetBefore(), New: ch.GetAfter(), WordDiff: true, NoGutter: true,
		})))
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Note change"), Actions: stagedActions(env, props.staged, func() {
		props.reload()
		env.Back()
	})},
		kit.Facts(
			kit.Fact{Label: kit.T("Kept in"), Value: props.title},
			kit.Fact{Label: kit.T("From"), Value: originText(props.staged.GetOrigin())},
			kit.Fact{Label: kit.T("Waiting since"), Value: when(props.staged.GetCreated())},
			kit.Fact{Label: kit.T("ID"), Value: props.staged.GetId()},
		),
		scroll(changes...),
	)
})

// stagedActions returns the actions that approve or reject a pending change. They call done afterwards.
func stagedActions(env *kit.Env, w *memoryv1.Staged, done func()) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Approve"), Key: "y", Tone: style.Success, Run: func(ctx context.Context) error {
			said, err := answer(ctx, env, w.GetId(), true)
			if err == nil {
				told(env, kit.T("Note change"), said)
				done()
			}
			return err
		}},
		{Label: kit.T("Reject"), Key: "n", Tone: style.Danger, Run: func(ctx context.Context) error {
			said, err := answer(ctx, env, w.GetId(), false)
			if err == nil {
				told(env, kit.T("Note change"), said)
				done()
			}
			return err
		}},
	}
}

// answer approves or rejects a pending change and returns the server's message.
func answer(ctx context.Context, env *kit.Env, id string, yes bool) (string, error) {
	request := &memoryv1.PendingRequest{Id: id, RequestId: uuid.NewString()}
	if yes {
		r, err := notes(env).Approve(ctx, request)
		return r.GetMessage(), err
	}
	r, err := notes(env).Reject(ctx, request)
	return r.GetMessage(), err
}

// answerAll approves or rejects every pending change, oldest first, and shows the changes that the server refused.
func answerAll(ctx context.Context, env *kit.Env, pending []*memoryv1.Staged, yes bool, done func()) error {
	var refused []element.Node
	taken := 0
	for _, w := range pending {
		if _, err := answer(ctx, env, w.GetId(), yes); err != nil {
			refused = append(refused, component.Col(component.Props{},
				component.Text(changeText(w)), kit.Toned(kit.Said(err), style.Danger)))
			continue
		}
		taken++
	}
	done()
	if taken > 0 {
		said := kit.N(taken, "%d change was rejected.", "%d changes were rejected.", taken)
		if yes {
			said = kit.N(taken, "%d change was approved.", "%d changes were approved.", taken)
		}
		told(env, kit.T("Note changes"), said)
	}
	if len(refused) > 0 {
		env.Show(kit.T("These changes are still waiting"), component.Col(component.Props{Gap: 1}, refused...))
	}
	return nil
}

// setApproval sets whether the agent asks before it changes its notes.
func setApproval(ctx context.Context, env *kit.Env, on bool, done func()) error {
	value, said := "false", kit.T("The agent changes its notes without asking.")
	if on {
		value, said = "true", kit.T("The agent asks before it changes its notes.")
	}
	answer, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(ctx, &configv1.SetRequest{Key: approvalKey, Value: value})
	if err == nil {
		told(env, said, answer.GetNote())
		done()
	}
	return err
}
