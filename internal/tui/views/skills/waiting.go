package skills

import (
	"context"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// approvalKey is the setting that makes the agent ask before it changes a skill.
const approvalKey = "skills.write_approval"

// waitingEvery is how often the list checks for new changes, because the server does not signal them.
const waitingEvery = 10 * time.Second

// waitingTab lists the agent's proposed skill changes next to the selected change's details. The change with the ID in ref is
// selected first.
var waitingTab = component.New(func(c *state.Ctx, ref string) element.Node {
	env := kit.Use(c)
	listed := useAsk(c, func(ctx context.Context) (*skillsv1.WaitingResponse, error) {
		return service(env).Waiting(ctx, &skillsv1.WaitingRequest{Scope: scopeOf(env)})
	})
	state.UseInterval(c, waitingEvery, listed.Reload)
	known := state.UseRef(c, -1)
	state.UseEffect(c, func() state.Cleanup {
		// The number of changes also shows elsewhere, so the rest of the view refreshes when it is different.
		if listed.Value != nil {
			if n := len(listed.Value.GetWrites()); known.Current != n {
				if known.Current >= 0 {
					touch()
				}
				known.Current = n
			}
		}
		return nil
	}, state.On(listed.Value))
	writes, asks := listed.Value.GetWrites(), listed.Value.GetApproval()
	selected, current := useRow(c, writes, (*skillsv1.Waiting).GetId, ref)
	about, ask := "", kit.T("Ask me first")
	switch {
	case !listed.Loaded:
	case !asks:
		about = kit.T("The agent changes its skills without asking.")
	default:
		about, ask = kit.T("The agent asks before it changes a skill. Requests made while you were away wait here."), kit.T("Stop asking me")
	}
	answerAll := func(label, key string, approve bool, tone style.Tone, question string) kit.Action {
		return kit.Action{Label: label, Key: key, Tone: tone, Hidden: len(writes) < 2, Confirm: question, Run: func(ctx context.Context) error {
			for _, w := range writes {
				err := answer(ctx, env, w, approve)
				// An answer to a later change also covers earlier changes to the same skill, so this change may already be gone.
				if refusal, ok := icebath.RefusalOf(err); ok && refusal.Code == connect.CodeNotFound {
					continue
				}
				if err != nil {
					return err
				}
			}
			return nil
		}}
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: ask, Key: "w", Disabled: !listed.Loaded, Run: func(ctx context.Context) error {
			r, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(ctx, &configv1.SetRequest{
				Key: approvalKey, Value: strconv.FormatBool(!asks),
			})
			if err != nil {
				return err
			}
			touch()
			env.Notify(style.Success, kit.T("Saved"), r.GetNote())
			return nil
		}},
		answerAll(kit.T("Approve all"), "y", true, style.Primary, kit.T("Approve every change listed here?")),
		answerAll(kit.T("Reject all"), "n", false, style.Danger, kit.T("Reject every change listed here? They are lost.")),
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, kit.Load(listed, func(*skillsv1.WaitingResponse) element.Node {
		table := kit.Table(kit.TableProps[*skillsv1.Waiting]{
			Label: kit.T("Waiting changes"), Items: writes, Key: (*skillsv1.Waiting).GetId, Selected: selected,
			Empty: kit.T("No skill changes are waiting for an answer."),
			Columns: []kit.Column[*skillsv1.Waiting]{
				{Title: kit.T("Since"), Width: 14, Quiet: true, Text: func(w *skillsv1.Waiting) string { return kit.Short(local(w.GetCreated())) }},
				{Title: kit.T("Change"), Width: style.Fr(1), Text: (*skillsv1.Waiting).GetSummary},
			},
			OnOpen: func(w *skillsv1.Waiting) { env.Push(w.GetSummary(), waitingDetail(w)) },
			Actions: func(w *skillsv1.Waiting) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Approve"), Key: "a", Primary: true, Run: func(ctx context.Context) error { return answer(ctx, env, w, true) }},
					{Label: kit.T("Reject"), Key: "x", Tone: style.Danger, Confirm: kit.T("Reject this change? The agent's text for it is lost."),
						Run: func(ctx context.Context) error { return answer(ctx, env, w, false) }},
					{Label: kit.T("Edit"), Key: "e", Do: func() { revise(env, w) }},
					{Label: kit.T("Open chat"), Key: "o", Hidden: w.GetSession() == "", Do: func() { env.OpenSession(w.GetSession(), "") }},
				}
			},
		})
		if current == nil {
			return table
		}
		return kit.Split("skill-waiting", 0.4, table, component.Col(component.Props{Key: current.GetId(), Style: kit.Fill}, waitingDetail(current)))
	}))
})

// waitingDetail shows a change's effect on the skills and why it is waiting.
func waitingDetail(w *skillsv1.Waiting) element.Node {
	from := originWords(w.GetOrigin())
	if w.GetSource() != "" {
		from = kit.T("%s, in %s", from, w.GetSource())
	}
	var diff element.Node
	if w.GetDiff() != "" {
		diff = component.Selectable(component.SelectableProps{}, component.DiffView(component.DiffViewProps{Patch: w.GetDiff()}))
	}
	return scroll(component.Text(w.GetSummary()), kit.Facts(
		kit.Fact{Label: kit.T("Skills"), Value: strings.Join(w.GetSkills(), ", ")},
		kit.Fact{Label: kit.T("Requested by"), Value: from},
		kit.Fact{Label: kit.T("Reason"), Value: w.GetReason()},
		kit.Fact{Label: kit.T("Since"), Value: when(w.GetCreated())},
		kit.Fact{Label: kit.T("Edited by you"), Value: yes(w.GetRevised())},
	), diff)
}

// answer approves or rejects a change.
func answer(ctx context.Context, env *kit.Env, w *skillsv1.Waiting, approve bool) error {
	r, err := service(env).Answer(ctx, &skillsv1.AnswerRequest{Scope: scopeOf(env), Id: w.GetId(), Approve: approve, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	touch()
	env.Notify(style.Success, w.GetSummary(), r.GetMessage())
	return nil
}

// revise lets the user edit a change before approving it.
func revise(env *kit.Env, w *skillsv1.Waiting) {
	env.Ask(kit.T("Edit the change"), kit.FormProps{
		Message: &skillsv1.ReviseRequest{Scope: scopeOf(env), Id: w.GetId(), Operations: w.GetOperations()},
		Only:    []string{"operations"}, Lines: []string{"operations"}, Yes: kit.T("Save"),
		Labels: map[string]string{"operations": kit.T("Steps")},
		Hints:  map[string]string{"operations": kit.T("The steps that write the skill, as JSON. The change still needs your approval.")},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			_, err := service(env).Revise(ctx, m.(*skillsv1.ReviseRequest))
			if err == nil {
				touch()
				env.Done(kit.T("Change saved"))
			}
			return err
		},
	})
}
