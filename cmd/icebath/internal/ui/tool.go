package ui

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/views"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// seconds converts a floating-point second count into a time.Duration.
func seconds(count float64) time.Duration {
	return time.Duration(count * float64(time.Second))
}

// bodyRows is how many rows a long tool result shows before the row is unfolded in its own view.
const bodyRows = 24

// callProps configure a tool call's row.
type callProps struct {
	app    *core.App
	router *router
	it     item
	open   bool
}

// callRow draws a tool call on one row: how it is doing, what it does and its target. When the row is unfolded, the result follows in
// the form that suits the call's kind.
var callRow = m.Component(func(c *m.Ctx, p callProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	it := p.it
	named := label(it.call)
	result := it.result
	typed := result.GetResult()

	verb := cmp.Or(named.GetText(), named.GetApp(), result.GetToolName(), it.call.GetName(), w.T("Tool"))
	about := kit.OneLine(cmp.Or(named.GetPreview(), it.call.GetShown()))
	failed := result.GetFailed()

	var mark m.Node
	switch {
	case result == nil && it.running:
		mark = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Style: m.NewStyle().W(1).Fixed()})
	case result == nil:
		mark = m.Text("○", m.NewStyle().FGColor(kit.Faint(th)).W(1).Fixed())
	case failed:
		mark = m.Text("●", m.NewStyle().FGColor(th.Error).W(1).Fixed())
	case it.stale:
		mark = m.Text("●", m.NewStyle().FGColor(kit.Faint(th)).W(1).Fixed())
	default:
		mark = m.Text("●", m.NewStyle().FGColor(th.Success).W(1).Fixed())
	}

	note, noteInk := "", th.FGSecondary
	switch {
	case result == nil && it.progress != nil:
		note = kit.OneLine(it.progress.GetMessage())
		if total := it.progress.GetTotal(); total > 0 {
			note = strings.TrimSpace(fmt.Sprintf("%s %d%%", note, int(it.progress.GetProgress()/total*100)))
		}
	case failed:
		note, noteInk = w.T("failed"), th.Error
	case it.stale:
		note = w.T("replaced")
	case result != nil:
		note = brief(w, typed)
	}
	if it.risk != nil && it.risk.GetRisk() != "" {
		note, noteInk = kit.OneLine(it.risk.GetRisk()), th.Warning
	}

	verbInk := th.FG
	if it.stale {
		verbInk = th.FGSecondary
	}
	head := m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1).CursorShape(m.MouseShapePointer)},
		mark,
		m.Text(verb, kit.Line().FGColor(verbInk).Bold()),
		m.Text(about, kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
		m.Text(note, kit.Line().FGColor(noteInk)),
	)
	if !p.open || result == nil {
		return m.Col(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0)}, head)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).PadXY(1, 0)},
		head,
		m.Box(m.Props{Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)}, resultBody(th, w, it, typed, func(path string) { openSaved(p.app, p.router, it, path) })),
	)
})

// openSaved shows a file the tool result of a row saved on the server.
func openSaved(app *core.App, router *router, it item, path string) {
	session, message := app.Shown.Get().ID, it.result.GetId()
	if router == nil || session == "" || message == 0 || path == "" {
		return
	}
	router.ask(func(close func()) m.Node { return views.Saved(session, message, path, close) })
}

// brief sums a finished tool call up in a few characters, by the kind of result it gave.
func brief(w *lang.Language, typed *toolsv1.ToolResult) string {
	switch typed.GetKind() {
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF:
		added, removed := 0, 0
		for _, line := range typed.GetDiff() {
			switch line.GetKind() {
			case toolsv1.DiffLineKind_DIFF_LINE_KIND_ADDED:
				added++
			case toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED:
				removed++
			}
		}
		if added+removed > 0 {
			return fmt.Sprintf("+%d -%d", added, removed)
		}
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL:
		if code, ok := number(typed.GetData(), "exit_code"); ok && code != 0 {
			return w.T("exit %d", int(code))
		}
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DELEGATION:
		if n := len(typed.GetDelegation().GetTasks()); n > 0 {
			return w.N(n, "%d task", "%d tasks", n)
		}
	}
	if typed.GetRepeats() != "" {
		return w.T("unchanged")
	}
	return ""
}

// field returns the value the structured result data holds under key.
func field(data *structpb.Value, key string) *structpb.Value {
	return data.GetStructValue().GetFields()[key]
}

// number returns the number data holds under key.
func number(data *structpb.Value, key string) (float64, bool) {
	value := field(data, key)
	if _, ok := value.GetKind().(*structpb.Value_NumberValue); ok {
		return value.GetNumberValue(), true
	}
	return 0, false
}

// bodies lists the fields in a structured result that carry text for the user, in the order they are shown.
var bodies = []string{"output", "stdout", "stderr", "content", "text", "result", "message", "summary"}

// readable returns the text a user reads in a tool result: its text, or the text fields in its structured value.
func readable(result *sessionsv1.Message) string {
	typed := result.GetResult()
	if data := typed.GetData().GetStructValue(); data != nil {
		var parts []string
		for _, key := range bodies {
			if text := strings.TrimRight(data.GetFields()[key].GetStringValue(), "\n"); strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
	}
	if text := cmp.Or(typed.GetText(), result.GetShown(), result.GetText()); strings.TrimSpace(text) != "" {
		return pretty(text)
	}
	if data := typed.GetData(); data != nil {
		if encoded, err := json.MarshalIndent(data.AsInterface(), "", "  "); err == nil {
			return string(encoded)
		}
	}
	return ""
}

// pretty returns text that is one JSON value with each part on its own line, and any other text unchanged.
func pretty(text string) string {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return text
	}
	var out bytes.Buffer
	if json.Indent(&out, []byte(trimmed), "", "  ") != nil {
		return text
	}
	return out.String()
}

// resultBody draws a tool result in the form its kind asks for.
func resultBody(th m.Theme, w *lang.Language, it item, typed *toolsv1.ToolResult, open func(path string)) m.Node {
	result := it.result
	var rows []m.Node
	if reason := strings.TrimSpace(typed.GetError()); reason != "" && result.GetFailed() {
		rows = append(rows, m.Text(kit.Clean(reason), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	switch typed.GetKind() {
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF:
		if patch := cmp.Or(result.GetShown(), patchOf(typed.GetDiff())); strings.TrimSpace(patch) != "" {
			rows = append(rows, m.DiffView(m.DiffViewProps{Unified: patch, WordDiff: true, Style: m.NewStyle().WPct(100)}))
		}
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DELEGATION:
		rows = append(rows, delegation(th, w, typed.GetDelegation())...)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONTENT_BLOCKS:
		rows = append(rows, blocks(th, w, typed.GetBlocks())...)
	}
	if len(rows) == 0 || (result.GetFailed() && typed.GetError() == "") {
		if text := readable(result); strings.TrimSpace(text) != "" {
			rows = append(rows, output(th, w, text))
		}
	}
	for _, saved := range typed.GetSaved() {
		path := saved.GetPath()
		says := w.T("Open full output")
		switch saved.GetKind() {
		case toolsv1.SavedKind_SAVED_KIND_MEDIA, toolsv1.SavedKind_SAVED_KIND_DECLARED:
			says = w.T("Open %s", filepath.Base(path))
		case toolsv1.SavedKind_SAVED_KIND_REPEATED:
			says = w.T("Open previous result")
		}
		if chars := saved.GetChars(); chars > 0 {
			says += "  " + w.T("%s characters", kit.Short(chars))
		}
		rows = append(rows, kit.Press(says, kit.Line().FGColor(th.Primary), func() { open(path) }).Key("saved:"+path))
	}
	if typed.GetCut() || result.GetTruncated() {
		rows = append(rows, m.Text(w.T("Output truncated."), kit.Line().FGColor(kit.Faint(th))))
	}
	for _, found := range result.GetInjections() {
		rows = append(rows, m.Text(w.T("Possible prompt injection: %s", strings.Join(found.GetThreats(), ", ")),
			m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	if len(rows) == 0 {
		rows = append(rows, m.Text(w.T("No output"), kit.Line().FGColor(kit.Faint(th))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// patchOf writes typed diff lines back as a unified diff.
func patchOf(lines []*toolsv1.DiffLine) string {
	var patch strings.Builder
	for _, line := range lines {
		text := line.GetText()
		switch line.GetKind() {
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_ADDED:
			if !strings.HasPrefix(text, "+") {
				text = "+" + text
			}
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED:
			if !strings.HasPrefix(text, "-") {
				text = "-" + text
			}
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_CONTEXT:
			if !strings.HasPrefix(text, " ") {
				text = " " + text
			}
		}
		patch.WriteString(text)
		patch.WriteByte('\n')
	}
	return patch.String()
}

// output draws the text of a tool result as a terminal would: in its own colors, and cut after the rows a transcript has room for.
func output(th m.Theme, w *lang.Language, text string) m.Node {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	left := 0
	if len(lines) > bodyRows {
		left = len(lines) - bodyRows
		lines = lines[:bodyRows]
	}
	rows := make([]m.Node, 0, len(lines)+1)
	for n, line := range lines {
		spans := m.ParseANSI(m.ExpandTabs(line, 4))
		if len(spans) == 0 {
			spans = []m.Span{m.S(" ")}
		}
		rows = append(rows, m.RichText(m.Props{Key: fmt.Sprint(n), Style: m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapChar)}, spans...))
	}
	if left > 0 {
		rows = append(rows, m.Text(w.N(left, "%d more line", "%d more lines", left), kit.Line().FGColor(kit.Faint(th))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// delegation draws the work a call gave to subagents: each task with how it ended.
func delegation(th m.Theme, w *lang.Language, given *toolsv1.Delegation) []m.Node {
	var rows []m.Node
	if note := strings.TrimSpace(given.GetNote()); note != "" {
		rows = append(rows, m.Text(kit.Clean(note), m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)))
	}
	tasks := slices.Clone(given.GetTasks())
	slices.SortFunc(tasks, func(a, b *toolsv1.DelegatedTask) int { return cmp.Compare(a.GetIndex(), b.GetIndex()) })
	for _, task := range tasks {
		ink := th.Success
		if task.GetError() != "" {
			ink = th.Error
		}
		head := m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().GapAll(1)},
			m.Text("●", m.NewStyle().FGColor(ink).W(1).Fixed()),
			m.Text(w.T("Task %d", int(task.GetIndex())+1), kit.Line().FGColor(th.FG)),
			m.Text(kit.OneLine(cmp.Or(task.GetModel(), task.GetStatus())), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Text(kit.Took(seconds(task.GetSeconds())), kit.Line().FGColor(th.FGSecondary)),
		)
		rows = append(rows, head)
		if words := strings.TrimSpace(cmp.Or(task.GetError(), task.GetSummary())); words != "" {
			rows = append(rows, m.Box(m.Props{Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)},
				m.Markdown(m.MarkdownProps{Content: words, SoftWrapCode: true, Style: m.NewStyle().WPct(100)})))
		}
	}
	return rows
}

// blocks draws the content blocks in the answer from an MCP server tool or an extension tool.
func blocks(th m.Theme, w *lang.Language, listed []*toolsv1.ContentBlock) []m.Node {
	var rows []m.Node
	for _, block := range listed {
		switch {
		case strings.TrimSpace(block.GetText()) != "":
			rows = append(rows, output(th, w, pretty(block.GetText())))
		case block.GetUri() != "":
			rows = append(rows, m.Text(cmp.Or(block.GetName(), block.GetUri()), kit.Line().FGColor(th.Primary).Link(block.GetUri())))
		default:
			rows = append(rows, m.Text(strings.TrimSpace(cmp.Or(block.GetName(), block.GetType())+"  "+block.GetMimeType()),
				kit.Line().FGColor(th.FGSecondary)))
		}
	}
	return rows
}
