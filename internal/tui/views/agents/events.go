package agents

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// events lists the session events that the server keeps for windows that reconnect.
var events = component.New(func(c *state.Ctx, props partProps) element.Node {
	env, s, at := kit.Use(c), props.session, props.at
	after := state.Use(c, at.after)
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.EventsResponse, error) {
		return service(env).Events(ctx, &agentv1.EventsRequest{SessionId: s.ID, Profile: s.Profile, After: after.GetAfter(), Epoch: after.GetEpoch()})
	}, s.ID, s.Profile, after, props.beat.turns)
	stats := kit.UseQuery(c, func(ctx context.Context) (*agentv1.EventStatsResponse, error) {
		return service(env).EventStats(ctx, &agentv1.EventStatsRequest{})
	}, props.beat.turns)
	key := func(e *agentv1.WatchResponse) string { return kit.Number(e.GetSequence()) }
	selected := useRow(c, at.row(tabEvents), keysOf(listed.Value.GetEvents(), key))
	narrowed := after.GetAfter() > 0 || after.GetEpoch() != ""
	return kit.Body(kit.BodyProps{
		Plain: true, About: kit.T("The server keeps recent events from a running session so that a window can catch up after losing its connection."),
		Actions: []kit.Action{
			{Label: kit.T("Start after a number"), Key: "n", Do: func() { askAfter(env, at.after, listed.Value.GetEpoch()) }},
			{Label: kit.T("Show all events"), Key: "w", Hidden: !narrowed, Do: func() { at.after.Set(&agentv1.EventsRequest{}) }},
			{Label: kit.T("Storage use"), Key: "k", Disabled: !stats.Loaded, Do: func() { env.Show(kit.T("Stored events"), statsFacts(stats.Value)) }},
			{Label: kit.T("Reload"), Key: "r", Do: func() {
				listed.Reload()
				stats.Reload()
			}},
		},
	}, kit.Load(listed, func(r *agentv1.EventsResponse) element.Node {
		var gap element.Node
		if r.GetTruncated() {
			gap = kit.Banner(style.Warning, kit.T("Some events after your number are gone, or the number belongs to a different numbering. A window would have to load the session again."))
		}
		return column(gap, eventsHead(r), focused(kit.Table(kit.TableProps[*agentv1.WatchResponse]{
			Label: kit.T("Events"), Items: r.GetEvents(), Key: key, Selected: selected, Filter: len(r.GetEvents()) > 8, NoSort: true,
			Empty:  kit.T("There are no stored events for this session. The server keeps them while the session runs."),
			OnOpen: func(e *agentv1.WatchResponse) { env.Push(kit.T("Event %s", key(e)), eventPage(e)) },
			Columns: []kit.Column[*agentv1.WatchResponse]{
				{Title: "#", Width: 7, Align: style.End, Text: key},
				{Title: kit.T("Event"), Width: 22, Text: eventKind},
				{Title: kit.T("Content"), Width: style.Fr(1), Quiet: true, Text: eventText},
			},
		})))
	}))
})

// eventsHead shows the event numbering and anything waiting for an answer.
func eventsHead(r *agentv1.EventsResponse) element.Node {
	now := kit.T("No reply is running")
	if r.GetBusy() {
		now = kit.T("A reply is running")
	}
	var waits []string
	if n := len(r.GetApprovals().GetPending()); n > 0 {
		waits = append(waits, kit.N(n, "%d approval", "%d approvals", n))
	}
	if n := len(r.GetQuestions().GetQuestions()); n > 0 {
		waits = append(waits, kit.N(n, "%d question", "%d questions", n))
	}
	newest := kit.T("None")
	if r.GetLatest() > 0 {
		newest = kit.Number(r.GetLatest())
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Newest event"), Value: newest},
		kit.Fact{Label: kit.T("Numbering"), Value: r.GetEpoch()},
		kit.Fact{Label: kit.T("Session"), Value: now},
		kit.Fact{Label: kit.T("Waiting for you in the chat"), Value: strings.Join(waits, ", "), Tone: style.Warning},
	)
}

// askAfter asks for an event number and limits the list to later events.
func askAfter(env *kit.Env, after *state.Store[*agentv1.EventsRequest], epoch string) {
	env.Ask(kit.T("Events after a number"), kit.FormProps{
		Message: after.Get(), Only: []string{"after", "epoch"}, Yes: kit.T("Show"),
		Labels: map[string]string{"after": kit.T("After number"), "epoch": kit.T("Numbering")},
		Hints: map[string]string{
			"after": kit.T("Only events with a higher number are listed."),
			"epoch": kit.T("The numbering your number came from, so that the server can check whether the number is still valid. The current numbering is %s. If you leave it empty, it is not checked.",
				kit.Or(epoch, kit.T("none"))),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			after.Set(m.(*agentv1.EventsRequest))
			return nil
		},
	})
}

// statsFacts shows how many events the server keeps across all sessions, and its limits.
func statsFacts(r *agentv1.EventStatsResponse) element.Node {
	return kit.Facts(
		kit.Fact{Label: kit.T("Sessions with events"), Value: kit.Number(r.GetSessions())},
		kit.Fact{Label: kit.T("Events"), Value: kit.Number(r.GetEvents())},
		kit.Fact{Label: kit.T("Space used"), Value: kit.T("%s of %s", kit.Size(float64(r.GetBytes())), kit.Size(float64(r.GetMaxBytesProcess())))},
		kit.Fact{Label: kit.T("Limit per session"), Value: kit.T("%s events or %s", kit.Number(r.GetMaxPerSession()), kit.Size(float64(r.GetMaxBytesPerSession())))},
	)
}

// eventPage shows an event in full.
var eventPage = component.New(func(c *state.Ctx, e *agentv1.WatchResponse) element.Node {
	env := kit.Use(c)
	return kit.Body(kit.BodyProps{Scroll: true, Actions: []kit.Action{
		{Label: kit.T("Copy as JSON"), Key: "y", Do: func() { env.Copy(kit.PrettyJSON(e)) }},
	}}, kit.Strong(eventKind(e)), kit.DetailOf(e))
})

// eventKind returns a label for an event's kind.
func eventKind(e *agentv1.WatchResponse) string {
	switch w := e.GetEvent().(type) {
	case *agentv1.WatchResponse_Message:
		switch w.Message.GetRole() {
		case sessionsv1.Role_ROLE_USER:
			return kit.T("Your message")
		case sessionsv1.Role_ROLE_TOOL:
			return kit.T("Tool result")
		}
		return kit.T("Agent message")
	case *agentv1.WatchResponse_Changed:
		return kit.T("Changed message")
	case *agentv1.WatchResponse_Delta:
		return kit.T("Part of the reply")
	case *agentv1.WatchResponse_Approvals:
		return kit.T("Approvals")
	case *agentv1.WatchResponse_Questions:
		return kit.T("Questions")
	case *agentv1.WatchResponse_Notice, *agentv1.WatchResponse_Noted:
		return kit.T("Notice")
	case *agentv1.WatchResponse_Busy:
		return kit.T("Reply status")
	case *agentv1.WatchResponse_Rewind:
		return kit.T("Messages undone")
	case *agentv1.WatchResponse_State:
		return kit.T("State")
	case *agentv1.WatchResponse_Turn:
		return kit.T("Turn ended")
	case *agentv1.WatchResponse_TurnStarted:
		return kit.T("Turn started")
	case *agentv1.WatchResponse_Control:
		return kit.T("Goal and automations")
	case *agentv1.WatchResponse_Todos:
		return kit.T("Task list")
	case *agentv1.WatchResponse_Side:
		return kit.T("Side answer")
	}
	r := e.ProtoReflect()
	if fd := r.WhichOneof(r.Descriptor().Oneofs().ByName("event")); fd != nil {
		return kit.Humanize(string(fd.Name()))
	}
	return "-"
}

// eventText summarizes an event in one line.
func eventText(e *agentv1.WatchResponse) string {
	switch w := e.GetEvent().(type) {
	case *agentv1.WatchResponse_Message:
		return messageText(w.Message)
	case *agentv1.WatchResponse_Changed:
		return messageText(w.Changed)
	case *agentv1.WatchResponse_Delta:
		return kit.Or(w.Delta.GetText(), w.Delta.GetReasoning())
	case *agentv1.WatchResponse_Approvals:
		if all := w.Approvals.GetPending(); len(all) > 0 {
			return all[0].GetCommand()
		}
		return kit.T("Nothing is waiting.")
	case *agentv1.WatchResponse_Questions:
		if all := w.Questions.GetQuestions(); len(all) > 0 {
			return all[0].GetText()
		}
		return kit.T("Nothing is waiting.")
	case *agentv1.WatchResponse_Notice:
		return w.Notice
	case *agentv1.WatchResponse_Noted:
		return w.Noted.GetText()
	case *agentv1.WatchResponse_Busy:
		if w.Busy {
			return kit.T("A reply is running.")
		}
		return kit.T("No reply is running.")
	case *agentv1.WatchResponse_Rewind:
		return kit.T("The first %s messages remain.", kit.Number(w.Rewind.GetMessages()))
	case *agentv1.WatchResponse_State:
		return strings.Join(parts(w.State.GetProviderTitle(), w.State.GetModel(), w.State.GetDirectory()), ", ")
	case *agentv1.WatchResponse_Title:
		return w.Title
	case *agentv1.WatchResponse_Activity:
		return kit.Or(w.Activity, kit.T("Finished."))
	case *agentv1.WatchResponse_Progress:
		return kit.Or(w.Progress.GetMessage(), w.Progress.GetName())
	case *agentv1.WatchResponse_Subagent:
		return strings.Join(parts(kit.Humanize(w.Subagent.GetKind()), line(w.Subagent.GetGoal()), line(w.Subagent.GetText())), ", ")
	case *agentv1.WatchResponse_Queue:
		n := len(w.Queue.GetMessages())
		return kit.N(n, "%d message is waiting.", "%d messages are waiting.", n)
	case *agentv1.WatchResponse_Turn:
		return kit.Or(w.Turn.GetSummary(), kit.Humanize(w.Turn.GetExit()))
	case *agentv1.WatchResponse_TurnStarted:
		return w.TurnStarted.GetTurnId()
	case *agentv1.WatchResponse_Failure:
		return w.Failure.GetMessage()
	case *agentv1.WatchResponse_Stopped:
		return w.Stopped.GetNotice()
	case *agentv1.WatchResponse_Control:
		return w.Control.GetGoal().GetText()
	case *agentv1.WatchResponse_Todos:
		n := len(w.Todos.GetTodos())
		return kit.N(n, "%d task", "%d tasks", n)
	case *agentv1.WatchResponse_Side:
		return w.Side.GetText()
	case *agentv1.WatchResponse_ExtensionEvent:
		return w.ExtensionEvent.GetName()
	case *agentv1.WatchResponse_Continued:
		return w.Continued
	case *agentv1.WatchResponse_Renewed:
		return w.Renewed
	}
	return ""
}

// messageText returns a message's text, or a description of its tool calls.
func messageText(m *sessionsv1.Message) string {
	if text := line(m.GetText()); text != "" {
		return text
	}
	said := make([]string, len(m.GetToolCalls()))
	for i, call := range m.GetToolCalls() {
		said[i] = callSaid(call)
	}
	return strings.Join(said, ", ")
}
