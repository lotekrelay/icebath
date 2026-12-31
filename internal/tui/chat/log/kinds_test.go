package log_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/log"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func value(t *testing.T, text string) *structpb.Value {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	out, err := structpb.NewValue(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// sample is a tool call with its result, as the server sends one.
type sample struct {
	title, preview string
	icon           toolsv1.ToolIcon
	kind           toolsv1.ToolViewKind
	raw            string
	failed         bool
	cut            bool // The server gives the start of a long result as text, and no value.
	message        *sessionsv1.Message
	want, never    []string
}

func picture(t *testing.T) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for x := range 64 {
		for y := range 32 {
			img.Set(x, y, color.RGBA{uint8(4 * x), uint8(8 * y), 200, 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestKinds draws a result of every kind from its typed fields. None shows as JSON.
func TestKinds(t *testing.T) {
	samples := []sample{
		{title: "Shell", preview: "make test", icon: toolsv1.ToolIcon_TOOL_ICON_SHELL, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL,
			raw: `{"output":"compile\nlink\u001b[32m ok\u001b[0m","exit_code":0,"error":null,"approval":"Command was approved by the user."}`, want: []string{"link ok", "2 lines", "approved by the user"}},
		{title: "Shell", preview: "grep nothing", icon: toolsv1.ToolIcon_TOOL_ICON_SHELL, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL,
			raw: `{"output":"","exit_code":1,"error":null,"exit_code_meaning":"No matches found (not an error)"}`, want: []string{"exit 1", "No matches found"}, never: []string{"Exit code"}},
		{title: "Shell", preview: "make", icon: toolsv1.ToolIcon_TOOL_ICON_SHELL, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL, failed: true,
			raw: `{"output":"make: *** no rule","exit_code":2,"error":null}`, want: []string{"exit 2", "no rule"}},
		{title: "Edit", preview: "a.go", icon: toolsv1.ToolIcon_TOOL_ICON_EDIT, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF,
			raw: `{"success":true,"diff":"--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n package a\n-var x = 1\n+var x = 2\n"}`, want: []string{"+1", "var x = 2", "var x = 1"}},
		{title: "Web search", preview: "tides", icon: toolsv1.ToolIcon_TOOL_ICON_SEARCH, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_SEARCH_RESULTS,
			raw: `{"results":[{"title":"Tides explained","url":"https://example.com/tides","description":"Why the sea rises twice a day."},{"title":"Moon","url":"https://example.com/moon","description":"It pulls."}]}`, want: []string{"2 matches", "Tides explained", "https://example.com/tides", "Why the sea rises"}},
		{title: "Search", preview: "TODO", icon: toolsv1.ToolIcon_TOOL_ICON_SEARCH, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_SEARCH_RESULTS,
			raw: `{"total_count":0}`, want: []string{"nothing found"}},
		{title: "Connections", icon: toolsv1.ToolIcon_TOOL_ICON_SERVER, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONNECTIONS,
			raw: `{"status":"ok","servers":[{"name":"github","state":"connected","shown":"Connected","connected":true,"enabled":true,"transport":"http","tools":12},{"name":"notion","state":"failed","shown":"Failed","error":"The sign-in expired."}]}`, want: []string{"2 connections", "github", "12 tools", "The sign-in expired."}},
		{title: "Ask", icon: toolsv1.ToolIcon_TOOL_ICON_ASK, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_CLARIFY,
			raw: `{"responses":[{"question":"Which branch?","choices_offered":["main","dev"],"status":"answered","user_response":"dev"},{"question":"Push it?","status":"skipped","user_response":null}],"outcome":"answered"}`, want: []string{"Which branch?", "dev", "Push it?", "skipped"}},
		{title: "Tasks", icon: toolsv1.ToolIcon_TOOL_ICON_PLAN, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_TASK_LIST,
			raw: `{"todos":[{"id":"a","content":"Outer","status":"in_progress"},{"id":"b","content":"Inner","status":"completed","parent":"a"}],"revision":3}`, want: []string{"1 of 2 done", "● Outer", "  ✓ Inner"}},
		{title: "Read web page", icon: toolsv1.ToolIcon_TOOL_ICON_FETCH, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ,
			raw: `{"results":[{"url":"https://example.com","title":"Example","content":"# Welcome\n\nHello there.","error":null},{"url":"https://nope.example","title":"","content":"","error":"The page did not answer."}]}`, want: []string{"2 pages", "Example", "The page did not answer."}, never: []string{"https://nope.example  https"}},
		{title: "Read", preview: "main.go", icon: toolsv1.ToolIcon_TOOL_ICON_READ, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ,
			raw: `{"content":"41|func main() {\n42|\trun()\n43|}","total_lines":90,"file_size":800,"truncated":true,"is_binary":false,"is_image":false,"not_found":false}`, want: []string{"3 of 90 lines", "41 func main()", "43 }"}, never: []string{"41|"}},
		{title: "Weather", icon: toolsv1.ToolIcon_TOOL_ICON_UNSPECIFIED, raw: `{"city":"Bergen","wind_speed":12.5,"rain":true,"hours":[{"name":"Noon","degrees":8},{"name":"Night","degrees":3}]}`,
			want: []string{"City", "Bergen", "Wind speed", "12.5", "yes", "Noon", "Degrees"}},
		{title: "Forecast", raw: `{"city":"Bergen","detail":"{\"wind_speed\":12.5,\"gusts\":[1,2]}"}`, want: []string{"Bergen", "Wind speed", "12.5", "Gusts"}},
		{title: "Catalog", raw: `{"count":3,"boats":[{"name":"Fram","length":39},{"name":"Gjoa","len`, cut: true, want: []string{"Count", "Fram", "Length", "39", "Only the beginning"}},
		{title: "Shell", preview: "cat log", icon: toolsv1.ToolIcon_TOOL_ICON_SHELL, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL, cut: true,
			raw: `{"output":"first line\nsecond \"quoted\" line\nthird li\`, want: []string{"first line", `second "quoted" line`, "third li", "Only the beginning"}},
		{title: "Strange", raw: "Plain words from a tool nobody knows.", want: []string{"Plain words from a tool"}},
		{title: "Strange", raw: `{"error":"It broke in half."}`, failed: true, want: []string{"It broke in half."}},
	}
	mcp := sample{title: "Github · List issues", icon: toolsv1.ToolIcon_TOOL_ICON_SERVER, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONTENT_BLOCKS, raw: "Two issues.",
		want: []string{"Two", "issues", "the readme", "Image 2", "data, never"}, message: &sessionsv1.Message{
			Injections: []*sessionsv1.Injection{{From: "Github", Threats: []string{"prompt_injection"}, Did: "fenced"}},
			Result: &toolsv1.ToolResult{Outside: true, Blocks: []*toolsv1.ContentBlock{{Type: "text", Text: "**Two** issues."}, {Type: "image", Data: picture(t), MimeType: "image/png", Name: "Image 2"},
				{Type: "resource_link", Uri: "file:///readme", Name: "the readme", Description: "How it works"}}}}}
	mcp.want = []string{"Two issues.", "the readme", "How it works", "reads like instructions", "The agent got it marked"}
	work := sample{title: "Delegate", icon: toolsv1.ToolIcon_TOOL_ICON_AGENT, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_DELEGATION, raw: "{}", want: []string{"2 tasks", "Found eight.", "It ran out of time.", "timeout"},
		message: &sessionsv1.Message{Result: &toolsv1.ToolResult{Delegation: &toolsv1.Delegation{TotalSeconds: 12, Tasks: []*toolsv1.DelegatedTask{{Status: "completed", Summary: "Found eight.", Seconds: 4, Model: "model-a"},
			{Index: 1, Status: "timeout", Error: "It ran out of time.", Seconds: 12}}}}}}
	shot := sample{title: "Generate image", preview: "a boat", icon: toolsv1.ToolIcon_TOOL_ICON_WRITE, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_IMAGE, raw: `{"success":true,"image":"/tmp/boat.png","file":"/tmp/boat.png","width":640,"height":320,"model":"painter"}`,
		want: []string{"640 × 320"}, message: &sessionsv1.Message{Media: []*sessionsv1.Media{{MimeType: "image/png", Data: picture(t)}}}}
	film := sample{title: "Generate video", preview: "a storm", icon: toolsv1.ToolIcon_TOOL_ICON_WRITE, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_VIDEO, raw: `{"success":true,"video":"/tmp/storm.mp4","file":"/tmp/storm.mp4"}`, want: []string{"storm.mp4"}, never: []string{"longer result"}}
	again := sample{title: "Read", preview: "main.go", icon: toolsv1.ToolIcon_TOOL_ICON_READ, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ, raw: "(same)", want: []string{"the same as before"}, never: []string{"(same)"},
		message: &sessionsv1.Message{Result: &toolsv1.ToolResult{Repeats: "call-1"}}}
	samples = append(samples, mcp, work, shot, film, again)

	at := state.NewStore(-1)
	pages := make([][]*sessionsv1.Message, len(samples))
	for i, s := range samples {
		pages[i] = s.messages(t)
	}
	shown := component.View(func(c *state.Ctx) element.Node {
		i := state.Use(c, at)
		if i < 0 {
			return nil
		}
		return component.ScrollView(component.ScrollViewProps{Label: "Stored", Style: ui.Fill}, log.Messages(pages[i])).Key(strconv.Itoa(i))
	})
	place := shell.Place{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", View: func(shell.Visit) element.Node { return shown() }}}}
	r := harness.Start(t, harness.Options{Places: []shell.Place{place}})
	for i, s := range samples {
		at.Set(i)
		r.Until("the stored messages", func() bool { return r.Shows("ask for it") && r.Shows("▸") })
		click(r, "▸")
		r.Until("the work to unfold", func() bool { return r.Shows("▾") })
		if !r.Shows(s.want[len(s.want)-1]) {
			click(r, s.title)
		}
		for _, want := range s.want {
			r.See(want)
		}
		for _, never := range append(s.never, `{"`, `":`) {
			if r.Shows(never) {
				t.Errorf("The result of %s shows %q.\n%s", s.title, never, r.Text())
			}
		}
		both(r, "kind-"+strconv.Itoa(i))
	}
}

// TestStored opens and folds stored messages from the keyboard, a long result in two steps.
func TestStored(t *testing.T) {
	long := sample{title: "Shell", preview: "seq 30", icon: toolsv1.ToolIcon_TOOL_ICON_SHELL, kind: toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL,
		raw: `{"output":"row 1` + strings.Repeat(`\nrow`, 28) + `\nrow 30","exit_code":0}`}
	all := long.messages(t)
	shown := component.View(func(*state.Ctx) element.Node {
		return component.ScrollView(component.ScrollViewProps{Label: "Stored", Style: ui.Fill}, log.Messages(all))
	})
	place := shell.Place{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, View: func(shell.Visit) element.Node { return shown() }}}}
	r := harness.Start(t, harness.Options{Places: []shell.Place{place}})
	r.See("▸ Shell")
	r.TabTo("button", "Shell")
	r.Keys("enter")
	r.See("22 lines above")
	r.TabTo("button", "Shell")
	r.Keys("tab")
	r.See("Enter reads all 30 lines")
	r.Keys("enter")
	r.See("row 1")
	r.Gone("22 lines above")
	both(r, "stored")
	r.Keys("enter")
	r.Gone("row 30")
	r.Keys("enter")
	r.See("22 lines above")
}

// messages returns a turn whose only work is the call. The call fails or stays folded as its kind has it, so the test unfolds it.
func (s sample) messages(t *testing.T) []*sessionsv1.Message {
	made := s.message
	if made == nil {
		made = &sessionsv1.Message{}
	}
	made.Role, made.ToolCallId, made.Text, made.Failed, made.Id = sessionsv1.Role_ROLE_TOOL, "c", s.raw, s.failed, 3
	if made.Result == nil {
		made.Result = &toolsv1.ToolResult{}
	}
	made.Result.Kind = s.kind
	if strings.HasPrefix(s.raw, "{") && !s.cut {
		made.Result.Data = value(t, s.raw)
		if s.failed {
			made.Result.Error = made.Result.GetData().GetStructValue().GetFields()["error"].GetStringValue()
		}
	}
	return []*sessionsv1.Message{{Role: sessionsv1.Role_ROLE_USER, Text: "ask for it", Id: 1, Uid: "u"},
		{Role: sessionsv1.Role_ROLE_ASSISTANT, Id: 2, ToolCalls: []*sessionsv1.ToolCall{{Id: "c", Name: "x", Labels: []*sessionsv1.ToolLabel{{App: s.title, Text: s.title, Preview: s.preview, Icon: s.icon, ViewKind: s.kind}}}}}, made}
}

// both saves the screen in the dark and in the light.
func both(r *harness.Rig, name string) {
	r.T.Helper()
	r.Shot(name)
	r.Keys("alt+t")
	r.Shot(name + "-light")
	r.Keys("alt+t")
}

// click clicks the last place that shows text, which is the call and not the line its turn folds to.
func click(r *harness.Rig, text string) {
	r.T.Helper()
	r.See(text)
	b := r.Screen()
	for y := b.H - 1; y > 0; y-- {
		if at := strings.LastIndex(b.Row(y), text); at >= 0 {
			r.ClickAt(style.Point{X: utf8.RuneCountInString(b.Row(y)[:at]), Y: y})
			return
		}
	}
}
