package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/structpb"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
)

// TestChatLogStaysQuick shows results made to be slow to show, in the transcript and whole in the reader, and types a letter after each.
func TestChatLogStaysQuick(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Say("Hello")
	session := r.Session()
	r.Idle(session)
	r.Until("the short reply", `document.querySelector('.says')?.innerText === 'Understood.' && !document.querySelector('.going-on')`)
	logSend(r, session, logMessage(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_USER, Id: 8000, Uid: "slow", Text: "Show me"}), &agentv1.WatchResponse{Event: &agentv1.WatchResponse_Busy{Busy: true}})
	r.Until("the turn", `document.querySelectorAll('.tn').length === 2`)

	const terminal, read, diff, search, tasks, plain = toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL, toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ, toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF,
		toolsv1.ToolViewKind_TOOL_VIEW_KIND_SEARCH_RESULTS, toolsv1.ToolViewKind_TOOL_VIEW_KIND_TASK_LIST, toolsv1.ToolViewKind_TOOL_VIEW_KIND_UNSPECIFIED
	var changed, file strings.Builder
	changed.WriteString("--- a/x\n+++ b/x\n@@ -1,20000 +1,20000 @@\n")
	for i := range 20_000 {
		fmt.Fprintf(&changed, "-the old line %d says one thing (and more)\n", i)
	}
	for i := range 20_000 {
		fmt.Fprintf(&changed, "+the new line %d says another thing [and more]\n", i)
		fmt.Fprintf(&file, "%d|\tcall(\"line\", %d) /* open\n", i+1, i)
	}
	deep := strings.Repeat(`{"a":[`, 2500) + "1" + strings.Repeat("]}", 2500)
	list := make([]any, 5000)
	for i := range list {
		list[i] = map[string]any{"id": fmt.Sprint(i), "content": "Step", "status": "pending", "parent": fmt.Sprint(i - 1)}
	}
	output := func(text string) map[string]any { return map[string]any{"output": text, "exit_code": 0} }
	for _, c := range []struct {
		name string
		kind toolsv1.ToolViewKind
		data map[string]any
		text string
	}{
		{"blank lines", terminal, output("a" + strings.Repeat("\n", 40_000) + "b"), ""},
		{"blanks", terminal, output("a" + strings.Repeat("\n ", 100_000) + "b"), ""},
		{"one line", terminal, output(strings.Repeat("word ", 40_000)), ""},
		{"one word", terminal, output(strings.Repeat("x", 200_000)), ""},
		{"returns", terminal, output("a" + strings.Repeat("\r", 100_000) + "b"), ""},
		{"no returns", terminal, output(strings.Repeat("a", 200_000) + "\nb\rc"), ""},
		{"escapes", terminal, output(strings.Repeat("\x1b", 100_000)), ""},
		{"open escapes", terminal, output(strings.Repeat("\x1b[", 100_000)), ""},
		{"titles", terminal, output(strings.Repeat("\x1b]0;", 50_000)), ""},
		{"colors", terminal, output(strings.Repeat("\x1b[31ma\x1b[32mb", 20_000)), ""},
		{"brackets", read, map[string]any{"path": "x.go", "content": strings.Repeat("[", 100_000)}, ""},
		{"quotes", read, map[string]any{"path": "x.go", "content": strings.Repeat(`"`, 100_000)}, ""},
		{"backslashes", read, map[string]any{"path": "x.go", "content": strings.Repeat(`\`, 100_000)}, ""},
		{"a long file", read, map[string]any{"path": "x.go", "content": strings.TrimSuffix(file.String(), "\n"), "total_lines": 20_000}, ""},
		{"a changed file", diff, map[string]any{"diff": changed.String()}, ""},
		{"nested", plain, nil, deep},
		{"nested in text", plain, map[string]any{"value": deep}, ""},
		{"steps in steps", tasks, map[string]any{"todos": list}, ""},
		{"found blanks", search, map[string]any{"results": []any{map[string]any{"title": "Blank", "description": "a" + strings.Repeat("\n", 40_000) + "b"}, map[string]any{"title": "Dashes", "description": strings.Repeat("- ", 50_000)}}}, ""},
		{"plain blanks", plain, nil, "a" + strings.Repeat("\n", 40_000) + "b"},
		{"open JSON", plain, nil, strings.Repeat("[", 100_000)},
	} {
		id := "quick " + c.name
		result := &toolsv1.ToolResult{Kind: c.kind}
		if c.data != nil {
			// The value goes through JSON, as the server's does.
			data, err := json.Marshal(c.data)
			if err != nil {
				t.Fatal(err)
			}
			result.Data = &structpb.Value{}
			if err := result.Data.UnmarshalJSON(data); err != nil {
				t.Fatal(err)
			}
		}
		logSend(r, session, logMessage(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_ASSISTANT, Uid: "c" + id, ToolCalls: []*sessionsv1.ToolCall{{Id: id, Name: "x", Labels: []*sessionsv1.ToolLabel{{App: c.name, Text: c.name, Preview: "x.go", ViewKind: c.kind}}}}}))
		r.Until("the call", `document.querySelector('.tool[data-call="`+id+`"]')`)
		event := logMessage(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_TOOL, Uid: "r" + id, ToolCallId: id, Text: c.text, Result: result})
		logHold(r, session, event)
		var took []float64
		r.Eval(`(async () => {
			const frame = () => new Promise(done => requestAnimationFrame(() => setTimeout(done, 0)))
			const at = performance.now()
			await window.release()
			const tool = document.querySelector('.tool[data-call="`+id+`"]'), opens = tool.querySelector('.opens')
			if (opens.getAttribute('aria-expanded') === 'false') opens.click()
			await frame()
			const shown = performance.now()
			const all = [...tool.querySelectorAll('.after-out > button')].find(b => b.innerText.startsWith('Read all'))
			if (!all) return [shown - at, 0]
			const from = performance.now()
			all.click()
			await frame()
			while (!document.querySelector('.reader-in')) await frame()
			await frame()
			return [shown - at, performance.now() - from]
		})()`, &took)
		t.Logf("%s: %.0f ms in the transcript, %.0f ms in the reader", c.name, took[0], took[1])
		if took[0] > 1000 || took[1] > 1000 {
			t.Errorf("%s holds the page up for %.0f ms and %.0f ms.", c.name, took[0], took[1])
		}
		if took[1] > 0 {
			// Looking for something in it is as quick.
			r.Eval(`document.querySelector('.reader-tools input').focus()`, nil)
			r.Press("a")
			r.Until("the count", `document.querySelector('.found-n').innerText !== ''`)
			r.Press("Escape")
			r.Until("the reader to close", `!document.querySelector('.reader-in')`)
		}
		r.Eval(message+`.focus()`, nil)
		r.Press("k")
		r.Until("the letter", message+`.value === 'k'`)
		r.Clear()
	}
	var text string
	r.Eval(`document.querySelector('.tool[data-call="quick nested in text"] .out-parts').innerText`, &text)
	if strings.Contains(text, `{"`) || !strings.Contains(text, "1") {
		t.Errorf("What is nested deep shows as %q.", text[:min(len(text), 300)])
	}
	r.Shot("quick")
}

// logHold gives the page an event of the server that it takes once window.release runs.
func logHold(r *rig, session string, event *agentv1.WatchResponse) {
	r.t.Helper()
	r.Eval(`window.hold = true`, nil)
	logSend(r, session, event)
}
