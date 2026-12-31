package log

import (
	"cmp"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"google.golang.org/protobuf/types/known/structpb"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// content is what a tool result holds, read from its typed fields, for the row that shows a part of it and the reader that shows all.
type content struct {
	status string   // The few words at the end of the row.
	state  ui.State // How it went.
	fault  string   // Why it failed, in the server's words.

	text     string // Its lines.
	terminal bool   // The lines may carry colors, and the last ones matter most.
	language string // The language of source code, empty for plain text.
	number   int    // The number of the first line, 0 when lines have none.
	prose    bool   // The text is Markdown.

	patch    string
	file     string // The file the patch changes, when it is one.
	items    []item
	facts    []ui.Fact
	todos    []*agentv1.Todo
	pictures []picture
	notes    []string // What the server says about it.
}

// item is one entry of a list a result holds, such as a match of a search.
type item struct {
	state       ui.State
	name, about string
	text        string
}

// picture is an image a result holds: its bytes, or the saved file that has them.
type picture struct {
	name string
	data []byte
	path string
}

// longResult is how many lines of a result show in the log.
const longResult = 8

// empty reports whether there is nothing to show under the row.
func (d *content) empty() bool {
	return d.fault == "" && d.text == "" && d.patch == "" && len(d.items) == 0 && len(d.facts) == 0 && len(d.todos) == 0 && len(d.pictures) == 0 && len(d.notes) == 0
}

// shows reports whether the content of a call is worth its room without being asked for.
func shows(r *row) bool {
	switch label(r.call).GetViewKind() {
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF, toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL, toolsv1.ToolViewKind_TOOL_VIEW_KIND_CLARIFY,
		toolsv1.ToolViewKind_TOOL_VIEW_KIND_TASK_LIST, toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_IMAGE, toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_VIDEO:
		return true
	}
	return false
}

// kindOf returns the kind of result, from the result or else from the label of its call.
func kindOf(call *sessionsv1.ToolCall, m *sessionsv1.Message) toolsv1.ToolViewKind {
	if kind := m.GetResult().GetKind(); kind != toolsv1.ToolViewKind_TOOL_VIEW_KIND_UNSPECIFIED {
		return kind
	}
	return label(call).GetViewKind()
}

// contentOf reads a tool result.
func contentOf(call *sessionsv1.ToolCall, m *sessionsv1.Message, dir string) content {
	var d content
	if m == nil {
		return d
	}
	result := m.GetResult()
	data := result.GetData()
	raw := cmp.Or(result.GetText(), m.GetText())
	partial := false
	if data == nil && !result.GetCut() && structured(raw) {
		if data = parsed(raw); data == nil { // A long result comes as the start of its JSON, which the server gives no value for.
			data = begun(raw)
			partial = data != nil || strings.HasPrefix(strings.TrimSpace(raw), `{"`)
		}
	}
	if m.GetFailed() {
		d.state = ui.Failed
		d.fault = cmp.Or(result.GetError(), str(data, "error"))
	}
	if id := result.GetRepeats(); id != "" {
		d.status = "the same as before"
		d.notes = append(d.notes, "This is the same output as an earlier call of this reply gave.")
		return d
	}
	switch kindOf(call, m) {
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DIFF:
		d.diff(m, data)
		d.file = short(label(call).GetPreview(), dir)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL:
		d.output(m, data, raw)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONTENT_BLOCKS:
		d.blocks(result, raw, data)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_IMAGE, toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_VIDEO:
		d.media(m, data, raw)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_TASK_LIST:
		d.taskList(data)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_SEARCH_RESULTS:
		d.found(data, dir)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_CONNECTIONS:
		d.connections(data)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_DELEGATION:
		d.delegated(result.GetDelegation())
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_CLARIFY:
		d.asked(data)
	case toolsv1.ToolViewKind_TOOL_VIEW_KIND_FILE_READ:
		d.reads(call, data)
	}
	// A result without a known shape, or of a tool that says nothing about it, still reads as words.
	if known := d.text != "" || d.patch != "" || d.items != nil || d.facts != nil || d.todos != nil || d.pictures != nil; !known && !result.GetCut() {
		_, ran := field(data, "exit_code").GetKind().(*structpb.Value_NumberValue)
		switch {
		case d.terminal && ran: // A command that said nothing. The row has its exit code.
		case data != nil && (d.fault == "" || kindOf(call, m) == toolsv1.ToolViewKind_TOOL_VIEW_KIND_UNSPECIFIED):
			d.facts = facts(data, d.fault)
		case data != nil, partial:
		case strings.TrimSpace(raw) != strings.TrimSpace(d.fault):
			d.text = strings.TrimRight(raw, "\n")
		}
	}
	if result.GetNotes() != "" {
		d.notes = append(d.notes, result.GetNotes())
	}
	if partial {
		d.notes = append(d.notes, "Only the beginning of a long result shows.")
	}
	if d.status == "" && d.text != "" {
		d.status = plural(lineCount(d.text), "line")
	}
	switch m.GetEffectDisposition() {
	case "unknown":
		d.notes = append(d.notes, "It was cut off, so part of it may have happened.")
	case "none":
		d.notes = append(d.notes, "It did not run.")
	}
	if m.GetUnreadExcerpt() {
		d.notes = append(d.notes, "The agent keeps only an excerpt of this.")
	}
	if d.state == ui.Failed && d.fault == "" && d.empty() {
		d.fault = "It failed without a reason."
	}
	return d
}

func (d *content) diff(m *sessionsv1.Message, data *structpb.Value) {
	lines := m.GetResult().GetDiff()
	switch {
	case len(lines) > 0:
		all := make([]string, len(lines))
		added, removed := 0, 0
		for i, line := range lines {
			switch all[i] = line.GetText(); line.GetKind() {
			case toolsv1.DiffLineKind_DIFF_LINE_KIND_ADDED:
				added++
			case toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED:
				removed++
			}
		}
		d.patch, d.status = strings.Join(all, "\n"), signed(added, removed)
	case strings.Contains(field(data, "diff").GetStringValue(), "@@"):
		d.patch = strings.TrimRight(field(data, "diff").GetStringValue(), "\n")
		d.status = signed(changes(d.patch))
	case field(data, "no_change").GetBoolValue():
		d.status = "no change"
	}
	d.say(data, "note", "message", "_warning", "lsp_diagnostics")
	if lint := field(data, "lint"); str(lint, "status") == "error" {
		d.notes = append(d.notes, "The check after the change found a problem.\n"+cmp.Or(str(lint, "output"), str(lint, "message")))
	}
	if d.patch == "" && d.state != ui.Failed && len(d.notes) == 0 {
		d.notes = append(d.notes, "Nothing in the file changed.")
	}
}

func (d *content) output(m *sessionsv1.Message, data *structpb.Value, raw string) {
	d.terminal = true
	if data == nil {
		if !m.GetFailed() || strings.TrimSpace(raw) != strings.TrimSpace(d.fault) {
			d.text = screen(raw)
		}
		return
	}
	d.text = screen(cmp.Or(str(data, "output"), str(data, "stdout"), str(data, "log"), str(data, "tail")))
	if list := list(data, "processes"); d.text == "" && list != nil {
		for _, p := range list {
			d.items = append(d.items, item{name: cmp.Or(str(p, "command"), str(p, "session_id")), about: str(p, "status")})
		}
		d.status = plural(len(list), "process")
		return
	}
	size := linesOf(d.text)
	if total := num(data, "output_total_chars"); total > 0 {
		size = plural(total, "character")
	}
	code := field(data, "exit_code")
	if _, given := code.GetKind().(*structpb.Value_NumberValue); given {
		if n := int(code.GetNumberValue()); n != 0 {
			d.status = "exit " + strconv.Itoa(n)
			d.state = ui.Failed
			if meaning := str(data, "exit_code_meaning"); meaning != "" && !m.GetFailed() {
				d.state = ui.Plain // The command answers with its exit code, as grep does.
			}
		}
	}
	if d.status == "" {
		d.status = cmp.Or(size, str(data, "status"), "no output")
	} else if size != "" {
		d.status = size + " · " + d.status
	}
	if fault := str(data, "error"); fault != "" && d.fault == "" {
		d.fault = fault
	}
	if strings.TrimSpace(d.fault) != "" && strings.Contains(d.text, strings.TrimSpace(d.fault)) {
		d.fault = ""
	}
	d.say(data, "exit_code_meaning", "approval", "auto_backgrounded", "promoted_from_foreground", "environment_recreated", "cwd_fallback", "pty_note", "note", "warning")
}

func (d *content) blocks(result *toolsv1.ToolResult, raw string, data *structpb.Value) {
	saved := map[string]string{}
	for _, f := range result.GetSaved() {
		saved[f.GetField()] = f.GetPath()
	}
	var texts []string
	for i, b := range result.GetBlocks() {
		switch b.GetType() {
		case "text", "":
			if value := parsed(b.GetText()); value != nil {
				d.facts = append(d.facts, facts(value, d.fault)...)
			} else if strings.TrimSpace(b.GetText()) != strings.TrimSpace(d.fault) {
				texts = append(texts, strings.TrimSpace(b.GetText()))
			}
		case "image":
			d.pictures = append(d.pictures, picture{name: cmp.Or(b.GetName(), "Image "+strconv.Itoa(i+1)), data: b.GetData(), path: saved["blocks."+strconv.Itoa(i)+".uri"]})
		case "resource":
			r := b.GetResource()
			if len(r.GetThumbnail()) > 0 {
				d.pictures = append(d.pictures, picture{name: r.GetUri(), data: r.GetThumbnail()})
			}
			d.items = append(d.items, item{name: r.GetUri(), about: r.GetMimeType(), text: r.GetText()})
		default:
			about := cmp.Or(b.GetDescription(), b.GetMimeType())
			d.items = append(d.items, item{name: cmp.Or(b.GetName(), b.GetUri(), worded(b.GetType())), about: about})
		}
	}
	if d.text = strings.Join(texts, "\n\n"); d.text != "" {
		d.prose = true
	}
	if s := result.GetStructured(); s != nil && d.facts == nil && d.text == "" {
		d.facts = facts(s, d.fault)
	}
}

func (d *content) media(m *sessionsv1.Message, data *structpb.Value, raw string) {
	for i, media := range m.GetMedia() {
		if strings.HasPrefix(media.GetMimeType(), "image/") {
			d.pictures = append(d.pictures, picture{name: "Image " + strconv.Itoa(i+1), data: media.GetData()})
		}
	}
	file := cmp.Or(str(data, "file"), str(data, "cached_image"), str(data, "cached_video"), str(data, "image"), str(data, "video"))
	if file != "" && len(d.pictures) == 0 {
		d.pictures = append(d.pictures, picture{name: filepath.Base(file), path: file})
	}
	if w, h := num(data, "width"), num(data, "height"); w > 0 && h > 0 {
		d.status = strconv.Itoa(w) + " × " + strconv.Itoa(h)
	}
	if d.text = str(data, "analysis"); d.text != "" {
		d.prose = true
	} else if data == nil && !m.GetFailed() && !strings.HasPrefix(raw, "data:") {
		d.text, d.prose = strings.TrimSpace(raw), true
	}
	d.say(data, "scale_note", "note")
	if len(d.pictures) > 0 && d.status == "" {
		d.status = d.pictures[0].name
	}
}

func (d *content) taskList(data *structpb.Value) {
	for _, t := range list(data, "todos") {
		d.todos = append(d.todos, &agentv1.Todo{Id: str(t, "id"), Content: str(t, "content"), Status: str(t, "status"), Parent: str(t, "parent")})
	}
	if d.todos != nil {
		d.status = doneOf(d.todos)
	}
}

// doneOf says how much of a to-do list is done.
func doneOf(all []*agentv1.Todo) string {
	done := 0
	for _, t := range all {
		if t.GetStatus() == "completed" || t.GetStatus() == "cancelled" {
			done++
		}
	}
	return strconv.Itoa(done) + " of " + strconv.Itoa(len(all)) + " done"
}

func (d *content) found(data *structpb.Value, dir string) {
	if data == nil {
		return
	}
	d.items = []item{}
	add := func(all []*structpb.Value) {
		for _, v := range all {
			if s := v.GetStringValue(); s != "" {
				d.items = append(d.items, item{name: short(s, dir)})
				continue
			}
			i := item{name: cmp.Or(str(v, "title"), str(v, "name"), short(str(v, "path"), dir), str(v, "url"), str(v, "session_id"))}
			if line := num(v, "line"); line > 0 {
				i.name = short(str(v, "path"), dir) + ":" + strconv.Itoa(line)
				i.about = strings.TrimSpace(str(v, "content"))
			} else {
				i.about = cmp.Or(str(v, "url"), str(v, "when"), str(v, "category"))
				i.text = strings.TrimSpace(cmp.Or(str(v, "description"), str(v, "snippet"), str(v, "preview"), str(v, "content"), str(v, "about")))
			}
			if i.about == i.name {
				i.about = ""
			}
			d.items = append(d.items, i)
		}
	}
	for _, name := range []string{"matches", "results", "web", "files", "sessions", "skills", "citations", "messages", "tools"} {
		add(list(data, name))
	}
	add(list(field(data, "data"), "web"))
	if counts := field(data, "counts").GetStructValue(); counts != nil {
		for _, name := range sorted(counts) {
			d.items = append(d.items, item{name: short(name, dir), about: plural(int(counts.GetFields()[name].GetNumberValue()), "match")})
		}
	}
	d.text = cmp.Or(strings.TrimSpace(str(data, "matches_text")), strings.TrimSpace(str(data, "answer")))
	d.prose = str(data, "answer") != ""
	total := max(num(data, "total_count"), num(data, "count"), len(d.items))
	d.status = plural(total, "match")
	if total == 0 {
		d.status = "nothing found"
	}
	if field(data, "truncated").GetBoolValue() || field(data, "total_count_is_lower_bound").GetBoolValue() {
		d.status = "at least " + d.status
	}
	if len(d.items) == 0 && d.text == "" && total > 0 { // A shape of its own.
		d.items, d.facts = nil, facts(data, d.fault)
	}
	d.say(data, "message", "warning", "limit_reason", "_omitted", "degraded_reason")
}

func (d *content) connections(data *structpb.Value) {
	for _, s := range slices.Concat(list(data, "servers"), list(data, "targets")) {
		i := item{name: str(s, "name"), about: cmp.Or(str(s, "shown"), str(s, "detail"), str(s, "state")), text: cmp.Or(str(s, "error"), str(s, "discovery_error"), str(s, "instructions"))}
		if n := num(s, "tools"); n > 0 {
			i.about += " · " + plural(n, "tool")
		}
		switch str(s, "state") {
		case "connected":
			i.state = ui.Good
		case "failed":
			i.state = ui.Failed
		case "disabled":
			i.state = ui.Off
		}
		d.items = append(d.items, i)
	}
	if len(d.items) > 0 {
		d.status = plural(len(d.items), "connection")
	}
	d.say(data, "said", "note")
}

func (d *content) delegated(done *toolsv1.Delegation) {
	if done == nil {
		return
	}
	for _, t := range done.GetTasks() {
		i := item{state: ui.Good, name: "Task " + strconv.Itoa(int(t.GetIndex())+1), about: t.GetStatus(), text: cmp.Or(t.GetError(), t.GetSummary())}
		if t.GetStatus() != "completed" {
			i.state = ui.Failed
		}
		if t.GetSeconds() > 0 {
			i.about += " · " + span(seconds(t.GetSeconds()))
		}
		if t.GetModel() != "" {
			i.about += " · " + t.GetModel()
		}
		d.items = append(d.items, i)
	}
	for _, s := range done.GetSubagents() {
		d.items = append(d.items, item{name: s.GetGoal(), about: cmp.Or(s.GetStatus(), "working"), text: s.GetNote()})
	}
	for _, goal := range done.GetGoals() {
		d.items = append(d.items, item{name: goal})
	}
	switch {
	case done.GetTotalSeconds() > 0:
		d.status = plural(len(done.GetTasks()), "task") + " · " + span(seconds(done.GetTotalSeconds()))
	case done.GetStatus() != "":
		d.status = strings.ReplaceAll(done.GetStatus(), "_", " ")
	case len(d.items) > 0:
		d.status = plural(len(d.items), "subagent")
	}
	if done.GetAction() != "" && done.GetNote() != "" {
		d.notes = append(d.notes, done.GetNote())
	}
}

func (d *content) asked(data *structpb.Value) {
	for _, r := range list(data, "responses") {
		answer := inline(field(r, "user_response"))
		i := item{name: str(r, "question"), text: answer}
		if answer == "" {
			i.about = strings.ReplaceAll(cmp.Or(str(r, "status"), "no answer"), "_", " ")
		}
		d.items = append(d.items, i)
	}
	if n := len(d.items); n > 0 {
		d.status = plural(n, "question")
	}
	d.say(data, "notice")
}

func (d *content) reads(call *sessionsv1.ToolCall, data *structpb.Value) {
	if data == nil {
		return
	}
	if pages := list(data, "results"); pages != nil {
		for _, p := range pages {
			i := item{name: cmp.Or(str(p, "title"), str(p, "url")), about: str(p, "url"), text: str(p, "content")}
			if i.about == i.name {
				i.about = ""
			}
			if fault := str(p, "error"); fault != "" {
				i.state, i.text = ui.Failed, fault
			}
			d.items = append(d.items, i)
		}
		d.status = plural(len(pages), "page")
		return
	}
	if _, given := data.GetStructValue().GetFields()["content"]; !given {
		if d.text = strings.TrimSpace(str(data, "message")); d.text != "" {
			d.status = strings.ReplaceAll(str(data, "status"), "_", " ")
		}
		return
	}
	d.number, d.text = unnumbered(str(data, "content"))
	path := cmp.Or(str(data, "path"), label(call).GetPreview())
	if d.language = text.Language(path); d.language == "markdown" {
		d.language = ""
	}
	if total := num(data, "total_lines"); total > 0 {
		d.status = plural(total, "line")
		if n := lineCount(d.text); n < total && d.text != "" {
			d.status = strconv.Itoa(n) + " of " + d.status
		}
	}
	if d.fault == "" {
		d.say(data, "_warning")
		if d.text == "" {
			d.say(data, "hint")
		}
	}
	if similar := list(data, "similar_files"); len(similar) > 0 {
		names := make([]string, len(similar))
		for i, s := range similar {
			names[i] = s.GetStringValue()
		}
		d.notes = append(d.notes, "Similar: "+strings.Join(names, ", "))
	}
}

// say adds the sentences of the named fields to the notes.
func (d *content) say(data *structpb.Value, names ...string) {
	for _, name := range names {
		if words := strings.TrimSpace(str(data, name)); words != "" && words != d.fault && !slices.Contains(d.notes, words) {
			d.notes = append(d.notes, words)
		}
	}
}

// whole returns everything the content says as plain text, for the clipboard and for a search in it.
func (d *content) whole() string {
	var parts []string
	add := func(s string) {
		if s = strings.TrimRight(s, "\n"); strings.TrimSpace(s) != "" {
			parts = append(parts, s)
		}
	}
	add(d.fault)
	add(d.patch)
	if d.terminal {
		add(text.Strip(d.text))
	} else {
		add(d.text)
	}
	var items []string
	for _, i := range d.items {
		line := i.name
		if i.about != "" {
			line += "  " + i.about
		}
		if i.text != "" {
			line += "\n" + i.text
		}
		items = append(items, line)
	}
	add(strings.Join(items, "\n"))
	add(strings.Join(factLines(d.facts, 0), "\n"))
	var todos []string
	for _, t := range nested(d.todos) {
		todos = append(todos, strings.Repeat("  ", t.depth)+"- "+t.GetContent()+" ("+strings.ReplaceAll(t.GetStatus(), "_", " ")+")")
	}
	add(strings.Join(todos, "\n"))
	for _, p := range d.pictures {
		add(p.name)
	}
	add(strings.Join(d.notes, "\n"))
	return strings.Join(parts, "\n\n")
}

func factLines(all []ui.Fact, depth int) []string {
	var lines []string
	for _, f := range all {
		line := strings.Repeat("  ", depth) + f.Label
		if f.Value != "" {
			line += ": " + f.Value
		}
		lines = append(lines, line)
		lines = append(lines, factLines(f.Rows, depth+1)...)
	}
	return lines
}

// todo is an item of a to-do list with how deep it stands.
type todo struct {
	*agentv1.Todo
	depth int
}

// nested puts every item under the one it is a part of.
func nested(all []*agentv1.Todo) []todo {
	known, seen := map[string]bool{}, map[string]bool{}
	for _, t := range all {
		known[t.GetId()] = true
	}
	var out []todo
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		for _, t := range all {
			under := t.GetParent()
			if !known[under] || under == t.GetId() {
				under = ""
			}
			if under != parent || seen[t.GetId()] {
				continue
			}
			seen[t.GetId()] = true
			out = append(out, todo{t, depth})
			if t.GetId() != "" {
				walk(t.GetId(), depth+1)
			}
		}
	}
	walk("", 0)
	for _, t := range all { // Items that only name each other.
		if !seen[t.GetId()] {
			out = append(out, todo{t, 0})
		}
	}
	return out
}

// facts turns a value of any shape into lines of what it says.
func facts(v *structpb.Value, known string) []ui.Fact {
	switch k := v.GetKind().(type) {
	case *structpb.Value_StructValue:
		var all []ui.Fact
		for _, name := range sorted(k.StructValue) {
			value := k.StructValue.GetFields()[name]
			if words := inline(value); words != "" {
				if words != known {
					all = append(all, ui.Fact{Label: worded(name), Value: words})
				}
			} else if rows := facts(value, known); rows != nil {
				all = append(all, ui.Fact{Label: worded(name), Rows: rows})
			}
		}
		return all
	case *structpb.Value_ListValue:
		var all []ui.Fact
		for i, value := range k.ListValue.GetValues() {
			label := strconv.Itoa(i + 1)
			if words := inline(value); words != "" {
				all = append(all, ui.Fact{Label: label, Value: words})
				continue
			}
			rows := facts(value, known)
			for at, r := range rows { // An entry is known by its name.
				if r.Label == "Name" || r.Label == "Title" {
					label, rows = r.Value, slices.Delete(rows, at, at+1)
					break
				}
			}
			all = append(all, ui.Fact{Label: label, Rows: rows})
		}
		return all
	}
	if within := parsed(v.GetStringValue()); within != nil {
		return facts(within, known)
	}
	if words := inline(v); words != "" && words != known {
		return []ui.Fact{{Label: "Value", Value: words}}
	}
	return nil
}

// inline returns a value that fits on a line, and empty for one that needs lines of its own or says nothing.
func inline(v *structpb.Value) string {
	switch k := v.GetKind().(type) {
	case *structpb.Value_StringValue:
		if parsed(k.StringValue) != nil {
			return "" // A value written as JSON inside a string reads as what it holds.
		}
		return strings.TrimSpace(k.StringValue)
	case *structpb.Value_NumberValue:
		return strconv.FormatFloat(k.NumberValue, 'f', -1, 64)
	case *structpb.Value_BoolValue:
		if k.BoolValue {
			return "yes"
		}
		return "no"
	case *structpb.Value_ListValue:
		var parts []string
		for _, value := range k.ListValue.GetValues() {
			switch value.GetKind().(type) {
			case *structpb.Value_StructValue, *structpb.Value_ListValue:
				return ""
			case *structpb.Value_StringValue:
				if parsed(value.GetStringValue()) != nil {
					return ""
				}
			}
			parts = append(parts, inline(value))
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

func field(v *structpb.Value, name string) *structpb.Value {
	return v.GetStructValue().GetFields()[name]
}

func str(v *structpb.Value, name string) string { return field(v, name).GetStringValue() }

func num(v *structpb.Value, name string) int { return int(field(v, name).GetNumberValue()) }

func list(v *structpb.Value, name string) []*structpb.Value {
	return field(v, name).GetListValue().GetValues()
}

// sorted returns the names of a structure's fields with the ones that say what it is first.
func sorted(s *structpb.Struct) []string {
	first := []string{"name", "title", "message", "status"}
	names := make([]string, 0, len(s.GetFields()))
	for name := range s.GetFields() {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		x, y := slices.Index(first, a), slices.Index(first, b)
		if x < 0 {
			x = len(first)
		}
		if y < 0 {
			y = len(first)
		}
		return cmp.Or(cmp.Compare(x, y), cmp.Compare(a, b))
	})
	return names
}

// worded turns the name of a field such as "status_code" or "retryAfter" into words.
func worded(name string) string {
	var out strings.Builder
	last := ' '
	for _, r := range name {
		switch {
		case r == '_' || r == '-' || r == '.':
			r = ' '
		case unicode.IsUpper(r) && unicode.IsLower(last):
			out.WriteRune(' ')
			r = unicode.ToLower(r)
		}
		if out.Len() == 0 {
			r = unicode.ToUpper(r)
		}
		out.WriteRune(r)
		last = r
	}
	return strings.TrimSpace(out.String())
}

// unnumbered takes the number and the bar off each line of a file as the agent reads it, and returns the first number.
func unnumbered(s string) (int, string) {
	if s == "" {
		return 0, ""
	}
	lines := strings.Split(s, "\n")
	first := 0
	for i, line := range lines {
		number, rest, found := strings.Cut(line, "|")
		n, err := strconv.Atoi(number)
		if !found || err != nil || i > 0 && n != first+i {
			return 0, s
		}
		if i == 0 {
			first = n
		}
		lines[i] = rest
	}
	return first, strings.Join(lines, "\n")
}

// screen returns output as a terminal shows it once the command is over: a line that was written over keeps its last words.
func screen(s string) string {
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n ")
	if !strings.Contains(s, "\r") {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		lines[i] = line[strings.LastIndexByte(line, '\r')+1:]
	}
	return strings.Join(lines, "\n")
}

// oneLine returns Markdown as words on one line, for a row that has room for no more.
func oneLine(s string) string {
	s = strings.TrimLeft(strings.NewReplacer("**", "", "__", "", "`", "").Replace(s), "#> \t\n")
	return strings.Join(strings.Fields(s), " ")
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}

func linesOf(s string) string {
	if s == "" {
		return ""
	}
	return plural(lineCount(s), "line")
}

// lines returns how many lines text takes at a width.
func lines(s string, width int) int {
	n := 0
	for line := range strings.SplitSeq(s, "\n") {
		n += 1 + max(len(line)-1, 0)/max(width, 1)
	}
	return n
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	switch {
	case strings.HasSuffix(one, "ch"), strings.HasSuffix(one, "ss"):
		one += "es"
	default:
		one += "s"
	}
	return grouped(n) + " " + one
}

// grouped writes a number with its thousands apart.
func grouped(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func signed(added, removed int) string {
	return "+" + strconv.Itoa(added) + " −" + strconv.Itoa(removed)
}

// changes counts the added and the removed lines of a unified diff.
func changes(patch string) (added, removed int) {
	inside := false
	for line := range strings.SplitSeq(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			inside = true
		case strings.HasPrefix(line, "diff "), !inside:
			inside = inside && !strings.HasPrefix(line, "diff ")
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}

// clipped returns the start of a unified diff of at most most lines, with the counts of the last hunk corrected, and how many lines it
// left out.
func clipped(patch string, most int) (string, int) {
	all := strings.Split(patch, "\n")
	if len(all) <= most+2 {
		return patch, 0
	}
	kept := all[:most]
	at := -1
	for i, line := range kept {
		if strings.HasPrefix(line, "@@ ") {
			at = i
		}
	}
	if at < 0 {
		return patch, 0
	}
	if at == len(kept)-1 {
		if kept = kept[:at]; !slices.ContainsFunc(kept, func(l string) bool { return strings.HasPrefix(l, "@@ ") }) {
			return patch, 0
		}
		return strings.Join(kept, "\n"), len(all) - len(kept)
	}
	old, now := 0, 0
	for _, line := range kept[at+1:] {
		switch {
		case strings.HasPrefix(line, "+"):
			now++
		case strings.HasPrefix(line, "-"):
			old++
		case !strings.HasPrefix(line, "\\"):
			old, now = old+1, now+1
		}
	}
	parts := strings.Fields(all[at]) // @@ -1,3 +1,4 @@ where
	if len(parts) < 4 {
		return patch, 0
	}
	from, _, _ := strings.Cut(parts[1], ",")
	to, _, _ := strings.Cut(parts[2], ",")
	kept = slices.Clone(kept)
	kept[at] = strings.Join(slices.Concat([]string{"@@", from + "," + strconv.Itoa(old), to + "," + strconv.Itoa(now)}, parts[3:]), " ")
	return strings.Join(kept, "\n"), len(all) - len(kept)
}

// short writes a path from the folder the conversation works in.
func short(path, dir string) string {
	if dir != "" && filepath.IsAbs(path) {
		if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return path
}
