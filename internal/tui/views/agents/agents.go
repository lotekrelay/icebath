// Package agents has the views about the session open in the chat, apart from its conversation: its subagents, its message queue,
// the contents of the model's context window, its standing goal, and other session tools.
package agents

import (
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	group := kit.T("Agent")
	return []kit.View{
		{
			ID: "agents", Title: kit.T("Subagents"), Group: group,
			About:    kit.T("Subagents from this session's latest and earlier replies"),
			Keywords: []string{"tasks", "delegation", "spawn", "replay", "tree", "steer", "worktree", "transcript"},
			Render:   func(arg string) element.Node { return subagents(newSubagentsAt(arg)) },
		},
		{
			ID: "queue", Title: kit.T("Queue"), Group: group,
			About:    kit.T("Messages waiting for the current reply to end"),
			Keywords: []string{"pending", "waiting", "held", "steer", "send"},
			Render:   func(arg string) element.Node { return queue(newQueueAt(arg)) },
		},
		{
			ID: "context", Title: kit.T("Context"), Group: group,
			About:    kit.T("See what fills the model's context window"),
			Keywords: []string{"tokens", "window", "usage", "files", "skills", "tools"},
			Render:   func(arg string) element.Node { return contextView(newContextAt(arg)) },
		},
		{
			ID: "goals", Title: kit.T("Goals"), Group: group,
			About:    kit.T("Goals that sessions keep working toward until they are met"),
			Keywords: []string{"goal", "subgoal", "criteria", "gate", "loop", "heartbeat", "automation"},
			Render:   func(arg string) element.Node { return goals(newGoalsAt(arg)) },
		},
		{
			ID: "session", Title: kit.T("Session tools"), Group: group,
			About: kit.T("This session's summary, tasks, side questions and events"),
			Keywords: []string{"visit", "summary", "folder", "todo", "tasks", "events", "inject", "react", "emoji", "redirect", "run", "one-shot",
				"methods", "extensions", "battery", "environment", "background", "btw", "side question", "finalize", "hooks", "confirm"},
			Render: func(arg string) element.Node { return session(newSessionAt(arg)) },
		},
	}
}

// service returns a client for the server's agent service.
func service(env *kit.Env) agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(env.Conn())
}

// newRequest returns an ID for a request. The server uses it to recognize a request that is sent again.
func newRequest() string {
	return uuid.NewString()
}

// nobody says that the chat does not have a session yet and offers ways to start or open a session.
func nobody(env *kit.Env) element.Node {
	return kit.Empty(kit.T("The chat has no session yet, so there is nothing to show here. Send a first message, or open an earlier session."),
		kit.Action{Label: kit.T("Go to the chat"), Primary: true, Do: env.Home},
		kit.Action{Label: kit.T("Earlier sessions"), Do: func() { env.Open("resume", "") }},
	)
}

// line returns text as a single line.
func line(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// when returns a server timestamp with its date in this computer's time zone, or an empty string if the time is not set.
func when(at *timestamppb.Timestamp) string {
	if at.GetSeconds() <= 0 {
		return ""
	}
	return kit.When(at.AsTime().Local())
}

// short returns a server timestamp in a compact form that fits a column.
func short(at *timestamppb.Timestamp) string {
	if at == nil {
		return "-"
	}
	return kit.Short(at.AsTime())
}

// ago returns how long ago a server timestamp was.
func ago(at *timestamppb.Timestamp) string {
	if at == nil {
		return "-"
	}
	return kit.Ago(at.AsTime())
}

// count returns a number for a tab's badge, or an empty string for zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// positive returns a number, or an empty string if it is not above zero, so that Facts leaves it out.
func positive[N int32 | int64](n N) string {
	if n <= 0 {
		return ""
	}
	return kit.Number(n)
}

// money returns a cost in US dollars, or an empty string if the cost is unknown.
func money(cost float64) string {
	if cost <= 0 {
		return ""
	}
	return kit.T("$%.4f", cost)
}

// column is a box that fills its room and stacks its children with an empty line between them.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll is a box that fills its room and scrolls when its children do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// inline shows a query as one of several parts of a scrolling view, where kit.Load would not have any room to fill.
func inline[R any](q kit.Query[R], render func(R) element.Node) element.Node {
	var above, content element.Node
	switch {
	case q.Err != nil:
		above = kit.Banner(style.Danger, kit.Said(q.Err))
	case !q.Loaded:
		above = kit.Loading("")
	}
	if q.Loaded {
		content = render(q.Value)
	}
	return component.Col(component.Props{FlexShrink: style.Off}, above, content)
}

// markdown shows text written by a model.
func markdown(text string) element.Node {
	return component.Markdown(component.MarkdownProps{Content: text})
}
