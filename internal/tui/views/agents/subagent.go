package agents

import (
	"context"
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

// subagentProps are the props for subagentPage.
type subagentProps struct {
	session kit.Session
	id      string
	saved   *agentv1.Subagent // The saved subagent. Nil means that the subagent belongs to the latest reply.
}

// transcriptEvery is how often a running subagent's transcript is read again.
const transcriptEvery = time.Second

// subagentPage shows one subagent, with its live transcript and its result.
var subagentPage = component.New(func(c *state.Ctx, props subagentProps) element.Node {
	env, s := kit.Use(c), props.session
	followed := s
	if props.saved != nil {
		// A saved subagent does not change.
		followed = kit.Session{}
	}
	beat := usePulse(c, followed)
	listed := useSubagents(c, followed, beat.agents)
	known, live := find(listed.Value, props.id)
	if props.saved != nil {
		known = props.saved
	}
	status := known.GetStatus()
	tail := kit.UseStream(c, func(ctx context.Context, emit func(*agentv1.TailResponse)) error {
		if s.ID == "" {
			return nil
		}
		for {
			r, err := service(env).Tail(ctx, &agentv1.TailRequest{SessionId: s.ID, Profile: s.Profile, SubagentId: props.id})
			if err != nil {
				return err
			}
			emit(r)
			if !r.GetRunning() {
				return nil
			}
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(transcriptEvery):
			}
		}
	}, s.ID, props.id, status)
	at := state.UseMemo(c, func() *state.Store[string] {
		if props.saved != nil {
			return state.NewStore("result")
		}
		return state.NewStore("transcript")
	}, state.OnMount)
	runs := live != nil || tail.Value.GetRunning()
	child := tail.Value.GetChildSessionId()
	stop := stopAction(env, s, props.id, known.GetGoal(), listed.Reload)
	stop.Hidden = !runs
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Steer"), Key: "s", Hidden: !runs, Disabled: live != nil && !live.GetSteering(),
			Do: func() { steer(env, s, props.id, known.GetGoal()) }},
		stop,
		{Label: kit.T("Open the session"), Key: "o", Hidden: child == "", Do: func() { env.OpenSession(child, s.Profile) }},
		{Label: kit.T("Reload"), Key: "r", Do: func() {
			listed.Reload()
			tail.Reload()
		}},
	}},
		subagentHead(known),
		tabs(tabsProps{at: at, all: []kit.Tab{
			{ID: "transcript", Label: kit.T("Transcript"), Content: transcript(tail)},
			{ID: "result", Label: kit.T("Result"), Content: subagentResult(known)},
			{ID: "about", Label: kit.T("Details"), Content: subagentAbout(known)},
		}}),
	)
})

// find returns a subagent from the latest reply, and its live state while it runs.
func find(r *agentv1.SubagentsResponse, id string) (*agentv1.Subagent, *agentv1.LiveSubagent) {
	var live *agentv1.LiveSubagent
	for _, a := range r.GetSubagents() {
		if a.GetId() == id {
			live = a
		}
	}
	for _, a := range r.GetCurrent().GetSubagents() {
		if a.GetId() != id {
			continue
		}
		if a.GetStarted().GetSeconds() <= 0 && live != nil {
			a = proto.CloneOf(a)
			a.Started = live.GetStarted()
		}
		return a, live
	}
	if live == nil {
		return nil, nil
	}
	// A subagent from an earlier reply can still be running, but the latest reply does not include it.
	return &agentv1.Subagent{
		Id: live.GetId(), ParentId: live.GetParentId(), Goal: live.GetGoal(), Model: live.GetModel(), Status: live.GetStatus(),
		Started: live.GetStarted(), ToolCount: live.GetToolCount(), Tool: live.GetLastTool(), Transcript: live.GetTranscript(),
		DelegationId: live.GetDelegationId(), Depth: live.GetDepth(), TaskIndex: live.GetTaskIndex(), TaskCount: live.GetTaskCount(),
		SessionId: live.GetSessionId(),
	}, live
}

// subagentHead shows a subagent's goal and progress.
func subagentHead(a *agentv1.Subagent) element.Node {
	if a == nil {
		return kit.Quiet(kit.T("Only the transcript is available for this subagent."))
	}
	said, tone := statusOf(a.GetStatus())
	return component.Col(component.Props{FlexShrink: style.Off},
		component.Text(line(a.GetGoal()), style.Style{TextWrap: style.WrapTruncate}),
		component.Row(component.Props{Gap: 1}, kit.Badge(said, tone), kit.Quiet(strings.Join(parts(
			took(a), kit.N(a.GetToolCount(), "%d tool call", "%d tool calls", a.GetToolCount()), tokensSaid(a), a.GetModel(),
		), ", "))),
	)
}

// parts returns the texts that are not empty.
func parts(all ...string) []string {
	var out []string
	for _, p := range all {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// took returns how long a subagent worked, or an empty string while that is unknown.
func took(a *agentv1.Subagent) string {
	if a.GetDurationSeconds() <= 0 {
		return ""
	}
	return kit.Span((time.Duration(a.GetDurationSeconds() * float64(time.Second))).Round(time.Second))
}

// tokensSaid returns how many tokens a subagent used, or an empty string while that is unknown.
func tokensSaid(a *agentv1.Subagent) string {
	n := a.GetInputTokens() + a.GetOutputTokens()
	if n == 0 {
		return ""
	}
	return kit.N(n, "%s token", "%s tokens", kit.Number(n))
}

// transcript shows what a subagent has written so far.
func transcript(tail kit.Query[*agentv1.TailResponse]) element.Node {
	return kit.Load(tail, func(r *agentv1.TailResponse) element.Node {
		if !r.GetAvailable() {
			return kit.Empty(kit.T("This subagent has no transcript. It has not started, or the file is gone."))
		}
		var cut element.Node
		if r.GetTruncated() {
			cut = kit.Quiet(kit.T("Only the end of the transcript is shown. Open the session to see all of it."))
		}
		return column(cut, focused(component.Stream(component.StreamProps{
			Props: component.Props{Label: kit.T("Transcript"), Style: kit.Fill}, Search: component.Filter{Show: true},
			Content: strings.Split(strings.TrimRight(strings.ReplaceAll(r.GetText(), "\t", "    "), "\n"), "\n"),
		})))
	})
}

// subagentResult shows a subagent's result: its report, any failure, the files it wrote and read, and its last tools.
func subagentResult(a *agentv1.Subagent) element.Node {
	var all []element.Node
	if words := kit.Or(a.GetFailureWords(), failureOf(a)); words != "" {
		all = append(all, kit.Banner(style.Danger, words))
	}
	switch {
	case a.GetSummary() != "":
		all = append(all, markdown(a.GetSummary()))
	case a.GetText() != "":
		all = append(all, markdown(a.GetText()))
	default:
		all = append(all, kit.Quiet(kit.T("It has not reported anything.")))
	}
	if files := a.GetFilesWritten(); len(files) > 0 {
		all = append(all, kit.Section(kit.T("Files written"), component.Text(strings.Join(files, "\n"))))
	}
	if files := a.GetFilesRead(); len(files) > 0 {
		all = append(all, kit.Section(kit.T("Files read"), component.Text(strings.Join(files, "\n"))))
	}
	if outputs := a.GetOutputTail(); len(outputs) > 0 {
		facts := make([]kit.Fact, len(outputs))
		for i, o := range outputs {
			facts[i] = kit.Fact{Label: kit.Or(o.GetTool(), kit.T("Tool")), Value: kit.Or(line(o.GetPreview()), "-")}
			if o.GetError() {
				facts[i].Tone = style.Danger
			}
		}
		all = append(all, kit.Section(kit.T("Last tools"), kit.Facts(facts...)))
	}
	return scroll(all...)
}

// failureOf explains why a subagent's model call failed, for subagents without an explanation from the server.
func failureOf(a *agentv1.Subagent) string {
	if a.GetFailureReason() == "" {
		return ""
	}
	return kit.T("A model call failed. The reason is \"%s\".", kit.Humanize(a.GetFailureReason()))
}

// subagentAbout shows a subagent's details.
func subagentAbout(a *agentv1.Subagent) element.Node {
	if a == nil {
		return kit.Empty(kit.T("No details are available for this subagent."))
	}
	role := kit.T("Works alone")
	if a.GetRole() == "orchestrator" {
		role = kit.T("Can start its own subagents")
	}
	task := ""
	if a.GetTaskCount() > 1 {
		task = kit.T("%d of %d", a.GetTaskIndex()+1, a.GetTaskCount())
	}
	return scroll(kit.Facts(
		kit.Fact{Label: kit.T("Goal"), Value: a.GetGoal()},
		kit.Fact{Label: kit.T("Role"), Value: role},
		kit.Fact{Label: kit.T("Model"), Value: a.GetModel()},
		kit.Fact{Label: kit.T("Task"), Value: task},
		kit.Fact{Label: kit.T("Activity"), Value: strings.TrimSpace(a.GetTool() + " " + line(a.GetPreview()))},
		kit.Fact{Label: kit.T("Started"), Value: when(a.GetStarted())},
		kit.Fact{Label: kit.T("Worked for"), Value: took(a)},
		kit.Fact{Label: kit.T("Tool calls"), Value: positive(a.GetToolCount())},
		kit.Fact{Label: kit.T("Model calls"), Value: positive(a.GetApiCalls())},
		kit.Fact{Label: kit.T("Tokens read"), Value: positive(a.GetInputTokens())},
		kit.Fact{Label: kit.T("Tokens written"), Value: positive(a.GetOutputTokens())},
		kit.Fact{Label: kit.T("Reasoning tokens"), Value: positive(a.GetReasoningTokens())},
		kit.Fact{Label: kit.T("Cost"), Value: money(a.GetCost())},
		kit.Fact{Label: kit.T("ID"), Value: a.GetId()},
		kit.Fact{Label: kit.T("Started by"), Value: a.GetParentId()},
		kit.Fact{Label: kit.T("Delegation"), Value: a.GetDelegationId()},
		kit.Fact{Label: kit.T("Transcript file"), Value: a.GetTranscript()},
	))
}
