package log

import (
	"context"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type tells = agentv1.WatchResponse

func message(m *sessionsv1.Message) *tells {
	return &tells{Event: &agentv1.WatchResponse_Message{Message: m}}
}

func notice(kind agentv1.NoticeKind, text, steered, command string) *tells {
	return &tells{Event: &agentv1.WatchResponse_Noted{Noted: &agentv1.Notice{Kind: kind, Text: text, Steered: steered, Command: command}}}
}

func posted(id, text string, edited bool) *tells {
	payload, _ := structpb.NewStruct(map[string]any{"id": id, "text": text, "edited": edited})
	return &tells{Event: &agentv1.WatchResponse_ExtensionEvent{ExtensionEvent: &agentv1.ExtensionEvent{Extension: "Tides", Name: "Tides.message", Event: "message", Payload: payload, At: timestamppb.Now()}}}
}

func subagent(a *agentv1.Subagent) *tells {
	return &tells{Event: &agentv1.WatchResponse_Subagent{Subagent: a}}
}

// TestEvents draws what the server tells in events that a test cannot have it send: every kind of notice, the messages of extensions, what was
// withheld and refused, a finding on an output, the steps of a mixture, and subagents of subagents.
func TestEvents(t *testing.T) {
	const asked, said, tool = sessionsv1.Role_ROLE_USER, sessionsv1.Role_ROLE_ASSISTANT, sessionsv1.Role_ROLE_TOOL
	began := timestamppb.New(time.Now().Add(-30 * time.Second))
	call := func(id, title string, kind toolsv1.ToolViewKind) *sessionsv1.ToolCall {
		return &sessionsv1.ToolCall{Id: id, Name: title, Labels: []*sessionsv1.ToolLabel{{App: title, Text: title, Preview: "of " + id, ViewKind: kind}}}
	}
	scenes := []struct {
		name        string
		events      []*tells
		want, never []string
	}{
		{"notices", []*tells{
			message(&sessionsv1.Message{Id: 1, Role: asked, Text: "Hello there", Time: began, Withheld: "It names a customer.", Refused: "The provider refused this message."}),
			message(&sessionsv1.Message{Id: 2, Role: said, Text: "Hello."}),
			notice(agentv1.NoticeKind_NOTICE_KIND_ANSWERED, "/status\n**Model** is `model-a`", "", "/status"),
			notice(agentv1.NoticeKind_NOTICE_KIND_WARNING, "The fallback model answers from here on.", "", ""),
			notice(agentv1.NoticeKind_NOTICE_KIND_FAILED, "The provider did not answer.", "", ""),
			notice(agentv1.NoticeKind_NOTICE_KIND_REFUSED, "There is no command /sail.", "", "/sail"),
			{Event: &agentv1.WatchResponse_Notice{Notice: "A backup was made."}},
			{Event: &agentv1.WatchResponse_Stopped{Stopped: &agentv1.TurnStopped{Cause: agentv1.StopCause_STOP_CAUSE_RESTART, Notice: "icebath restarted. /continue goes on."}}},
			posted("message-1", "High water at *six*.", false), posted("message-1", "High water at **seven**.", true),
			message(&sessionsv1.Message{Id: 3, Role: asked, Display: "extension_card", Text: "card", Shown: `{"extension":"Tides","id":"c","title":"Tide table","text":"Low at noon."}`}),
			message(&sessionsv1.Message{Id: 4, Role: asked, Observed: true, Text: "Ada: I moved the boat."}),
			{Event: &agentv1.WatchResponse_Side{Side: &agentv1.SideResult{TaskId: "s", Kind: "background", Question: "Paint the hull", Text: "The paint ran out.", Failed: true, SessionId: "x"}}},
		}, []string{"A hook kept this from the model. It names a customer.", "The provider refused this message.", "status", "Model is model-a", "! The fallback model", "✕ The provider did not",
			"no command /sail", "A backup was made.", "■ icebath restarted.", "High water at seven.", "changed", "Tide table", "from Tides", "Low at noon.", "Ada: I moved the boat.", "Failed in the background", "The paint ran out."},
			[]string{"**", "at six", `{"`, "`"}},
		{"live", []*tells{
			{Event: &agentv1.WatchResponse_Busy{Busy: true}},
			message(&sessionsv1.Message{Id: 1, Role: asked, Text: "Survey the coast", Time: began}),
			message(&sessionsv1.Message{Id: 2, Role: said, Time: began, Commentary: []string{"I send two boats out."}, Reasoning: "Two are faster.", ToolCalls: []*sessionsv1.ToolCall{
				call("web", "Read web page", toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ), call("work", "Delegate", toolsv1.ToolViewKind_TOOL_VIEW_KIND_DELEGATION), call("slow", "Sounding", 0)}}),
			message(&sessionsv1.Message{Id: 3, Role: tool, ToolCallId: "web", ToolName: "web", Text: "x", Result: &toolsv1.ToolResult{Outside: true}}),
			{Event: &agentv1.WatchResponse_ToolRisk{ToolRisk: &agentv1.ToolRisk{ToolCallId: "web", Risk: "high", Findings: []string{"prompt_injection"}, Redacted: true}}},
			{Event: &agentv1.WatchResponse_Progress{Progress: &agentv1.Progress{ToolCallId: "slow", Progress: 3, Total: new(8.0), Message: "fathoms"}}},
			subagent(&agentv1.Subagent{Kind: "start", Id: "a", DelegationId: "work", Goal: "Map the north", Started: began}),
			subagent(&agentv1.Subagent{Kind: "tool", Id: "a", Tool: "Shell", Preview: "sail north", InputTokens: 12000}),
			subagent(&agentv1.Subagent{Kind: "start", Id: "b", ParentId: "a", Depth: 1, Goal: "Count the rocks", Started: began}),
			subagent(&agentv1.Subagent{Kind: "spawn_requested", Id: "c", DelegationId: "work", TaskIndex: 1, Goal: "Map the south"}),
			subagent(&agentv1.Subagent{Kind: "start", Id: "d", DelegationId: "work", TaskIndex: 2, Goal: "Map the west", Started: began}),
			subagent(&agentv1.Subagent{Kind: "complete", Id: "d", Status: "failed", FailureWords: "The boat sank.", DurationSeconds: 75}),
			notice(agentv1.NoticeKind_NOTICE_KIND_STEERED, "The agent reads this at its next step.", "Mind the fog", ""),
			message(&sessionsv1.Message{Id: 4, Role: asked, Display: "steer", Text: "Mind the fog"}),
			{Event: &agentv1.WatchResponse_Todos{Todos: &agentv1.Todos{Revision: 1, Todos: []*agentv1.Todo{{Id: "1", Content: "Chart it", Status: "in_progress"}, {Id: "2", Content: "Ink it", Status: "pending", Parent: "1"}}}}},
			{Event: &agentv1.WatchResponse_Mixture{Mixture: &agentv1.Mixture{Kind: "reference", Preset: "council", Label: "model-b", Text: "Go **slowly**.", Index: 1, Count: 3, Done: 1}}},
			{Event: &agentv1.WatchResponse_Delta{Delta: &agentv1.Delta{Text: "The coast is **long**", Reasoning: "Longer than I thought."}}},
			{Event: &agentv1.WatchResponse_Activity{Activity: "Summarizing..."}},
		}, []string{"I send two boats out.", "Reasoned · 3 words", "suspicious", "3 of 8 fathoms", "Map the north", "sail north", "12.0k tokens", "Count the rocks", "Map the south", "waits for its turn", "The boat sank.", "1m 15s",
			"Mind the fog", "● Chart it", "○ Ink it", "council · 1 of 3 advised", "model-b: Go slowly.", "The coast is long", "Longer than I thought.", "Summarizing..."}, []string{"The agent reads this at its next step"}},
	}
	// Of a tool whose results replace each other, only the newest one shows.
	latest := []*tells{{Event: &agentv1.WatchResponse_Busy{Busy: true}}, message(&sessionsv1.Message{Id: 1, Role: asked, Text: "Watch the tide", Time: began})}
	for i, id := range []string{"low", "high"} {
		made := call(id, "Gauge", 0)
		made.Labels[0].LatestOnly = true
		latest = append(latest, message(&sessionsv1.Message{Id: int64(2 + 2*i), Role: said, ToolCalls: []*sessionsv1.ToolCall{made}}), message(&sessionsv1.Message{Id: int64(3 + 2*i), Role: tool, ToolCallId: id, Text: "x"}))
	}
	scenes = append(scenes, struct {
		name        string
		events      []*tells
		want, never []string
	}{"latest", latest, []string{"Gauge  of high"}, []string{"of low"}})
	at := state.NewStore(0)
	all := make([][]*row, len(scenes))
	for i, s := range scenes {
		now := &icebath.Transcript{}
		for _, e := range s.events {
			now.Apply(e)
		}
		v := followed(link.Talk{Transcript: now})
		if i == 1 {
			v.out = []thread.Sending{{Key: "k", Text: "And the harbour?"}, {Key: "l", Text: "Go east", Way: thread.Steer}}
			v.flips = map[string]bool{"1#1": false}
		}
		all[i] = (&book{}).rows(v)
	}
	scenes[1].want = append(scenes[1].want, "And the harbour?", "Sending", "Sending to the running reply")
	shown := component.View(func(c *state.Ctx) element.Node {
		return component.Col(component.Props{Style: ui.Fill}, element.Each(all[state.Use(c, at)], func(r *row) string { return r.key }, func(_ int, r *row) element.Node {
			return component.Row(component.Props{MinWidth: style.Zero}, rowView(rowProps{row: *r}))
		}))
	})
	for look, light := range map[string]bool{"": false, "-light": true} {
		t.Run("events"+look, func(t *testing.T) {
			at.Set(0)
			r := harness.Start(t, harness.Options{Light: light, Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true,
				View: func(shell.Visit) element.Node { return shown() }}}}}})
			for i, s := range scenes {
				at.Set(i)
				for _, want := range s.want {
					r.See(want)
				}
				for _, never := range s.never {
					if _, page, _ := strings.Cut(r.Text(), "\n"); strings.Contains(page, never) {
						t.Errorf("The %s show %q.\n%s", s.name, never, r.Text())
					}
				}
				r.Shot("events-" + s.name + look)
				r.Resize(harness.Small)
				r.Advance(100 * time.Millisecond)
				if !light {
					r.Shot("events-" + s.name + "-small")
				}
				r.Resize(harness.Wide)
			}
		})
	}
}

// TestSizeRefused tells the size of a session the server does not have. The person hears nothing of it, and once the session is there the
// next size arrives.
func TestSizeRefused(t *testing.T) {
	const id = "20260101_000001_aaaaaa"
	now := &icebath.Transcript{}
	now.Apply(&tells{Event: &agentv1.WatchResponse_State{State: &agentv1.State{Mine: true}}})
	now.Apply(&tells{Event: &agentv1.WatchResponse_SnapshotEnd{SnapshotEnd: &agentv1.SnapshotEnd{Live: true}}})
	shown := component.View(func(c *state.Ctx) element.Node {
		list := state.UseRef(c, component.ListHandle{})
		talk := link.Load(c, func(context.Context, link.Conn) (link.Talk, error) {
			return link.Talk{Transcript: now, Session: id}, nil
		})
		reportSize(c, thread.Chat{ID: id, Talk: talk}, list)
		props := component.ListProps[string]{}
		props.Ref, props.Items, props.Style = list, []string{"A line"}, ui.Fill
		return component.List(props)
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true,
		View: func(shell.Visit) element.Node { return shown() }}}}}})
	agents := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn())
	size := func() (*agentv1.ResizeResponse, error) { // A size of 0 changes nothing, and the answer has the one the server keeps.
		return agents.Resize(t.Context(), &agentv1.ResizeRequest{SessionId: id})
	}
	r.See("A line")
	if _, err := size(); err == nil {
		t.Fatal("The server takes the size of a session it does not have.")
	}
	for range 30 {
		r.Advance(50 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
	}
	if r.Shows("Tell the server") || r.Shows("failed") {
		t.Fatalf("The person hears of a size that did not arrive.\n%s", r.Text())
	}
	if _, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Import(t.Context(), &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{{Session: &sessionsv1.Session{Id: id, Title: "Late", Source: "tui"},
		Messages: []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "Hello", Time: timestamppb.Now()}, {Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "Hello.", Time: timestamppb.Now()}}}}}); err != nil {
		t.Fatal(err)
	}
	if got, err := size(); err != nil || got.GetColumns() != 0 {
		t.Fatalf("The server has the size %v before one arrived: %v", got, err)
	}
	r.Resize(style.Size{W: 100, H: 30})
	r.Until("the next size at the server", func() bool { got, err := size(); return err == nil && got.GetColumns() > 80 && got.GetColumns() < 100 })
}

// TestReaderFirst opens the reader on a call before its result is in the transcript. The result shows as it arrives, though it is not stored yet.
func TestReaderFirst(t *testing.T) {
	stage := state.NewStore(0)
	shown := component.View(func(c *state.Ctx) element.Node {
		n := state.Use(c, stage)
		talk := link.Load(c, func(context.Context, link.Conn) (link.Talk, error) {
			now := &icebath.Transcript{}
			now.Apply(&tells{Event: &agentv1.WatchResponse_Busy{Busy: n < 2}})
			if n == 1 {
				now.Apply(message(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_ASSISTANT, ToolCalls: []*sessionsv1.ToolCall{{Id: "c", Name: "gauge", Labels: []*sessionsv1.ToolLabel{{Text: "Gauge"}}}}}))
				now.Apply(message(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_TOOL, ToolCallId: "c", ToolName: "gauge", Text: "High water at last."}))
			}
			return link.Talk{Transcript: now}, nil
		}, n)
		return element.Provide(thread.Current, thread.Chat{ID: "20260101_000001_aaaaaa", Talk: talk, About: "call:c"}, Reader())
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true,
		View: func(shell.Visit) element.Node { return shown() }}}}}})
	r.See("The result has not arrived yet.")
	stage.Set(1)
	r.See("High water at last.")
	r.See("Gauge")
	if r.Shows("no longer part") || r.Shows("has not arrived") {
		t.Fatalf("The reader denies what it shows.\n%s", r.Text())
	}
	stage.Set(2)
	r.See("This message is no longer part of the conversation.")
}

// TestBegun reads the start of JSON that was cut off anywhere.
func TestBegun(t *testing.T) {
	const whole = `{"name":"Fram é \"ice\"","sizes":[1,-2.5,true,null],"crew":{"captain":"Otto","rest":["a","b"]},"path":"c:\\sea"}`
	for cut := 9; cut <= len(whole); cut++ {
		v := begun(whole[:cut])
		if v == nil {
			t.Fatalf("Nothing was read from %s", whole[:cut])
		}
		if name := str(v, "name"); !strings.HasPrefix("Fram é \"ice\"", name) || cut > 30 && name != "Fram é \"ice\"" {
			t.Fatalf("The name in %s reads as %q.", whole[:cut], name)
		}
	}
	for _, text := range []string{"", "words", "[x] done", "[link](there)", "{braces}", "{"} {
		if v := begun(text); v != nil {
			t.Errorf("%q reads as %v.", text, v)
		}
	}
}

// TestLinksIn finds the addresses in Markdown, in sentences and in output, without what stands around them.
func TestLinksIn(t *testing.T) {
	for text, want := range map[string]string{
		"See [the guide](https://a.example/guide). Or <https://b.example>!":           "https://a.example/guide https://b.example",
		"**https://a.example/x_(y)** and (https://a.example/z), https://a.example/z.": "https://a.example/x_(y) https://a.example/z",
		"[https://a.example](https://b.example/q?a=1&b=2)":                            "https://a.example https://b.example/q?a=1&b=2",
		"It runs at http://[::1]:8080/a, or http://[::1].":                            "http://[::1]:8080/a http://[::1]",
		"\x1b[4mhttp://a.example\x1b[0m, file:///etc/hosts and a.example":             "http://a.example",
	} {
		if got := strings.Join(linksIn(text), " "); got != want {
			t.Errorf("%q has the links %q and not %q.", text, got, want)
		}
	}
}
