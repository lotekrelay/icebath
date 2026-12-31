package log

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/graphics"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// icons are the glyphs of what a tool does.
var icons = map[toolsv1.ToolIcon]string{
	toolsv1.ToolIcon_TOOL_ICON_READ: "▤", toolsv1.ToolIcon_TOOL_ICON_WRITE: "+", toolsv1.ToolIcon_TOOL_ICON_EDIT: "±", toolsv1.ToolIcon_TOOL_ICON_FIND: "◎",
	toolsv1.ToolIcon_TOOL_ICON_SEARCH: "◎", toolsv1.ToolIcon_TOOL_ICON_SHELL: "$", toolsv1.ToolIcon_TOOL_ICON_OUTPUT: "▤", toolsv1.ToolIcon_TOOL_ICON_KILL: "■",
	toolsv1.ToolIcon_TOOL_ICON_FETCH: "↓", toolsv1.ToolIcon_TOOL_ICON_AGENT: "◆", toolsv1.ToolIcon_TOOL_ICON_RECORD: "●", toolsv1.ToolIcon_TOOL_ICON_PLAN: "☰",
	toolsv1.ToolIcon_TOOL_ICON_SERVER: "⇄", toolsv1.ToolIcon_TOOL_ICON_ASK: "?",
}

// callView draws a tool call: a line that says what it does and how it went, and a part of its result under it.
var callView = component.New(func(c *state.Ctx, r row) element.Node {
	t, act := state.Use(c, app.Theme), state.Use(c, reach)
	d := state.UseMemo(c, func() content { return contentOf(r.call, r.result, r.dir) }, state.On(r.call, r.result, r.dir))
	tag := label(r.call)
	mark := component.Text(cmp.Or(icons[tag.GetIcon()], "•"), style.Style{FG: t.FGSecondary, Width: 1, FlexShrink: style.Off, Ornament: style.On})
	var glyph element.Node = mark
	switch {
	case r.live:
		glyph = ui.Mark(ui.Working)
	case d.state == ui.Failed:
		glyph = ui.Mark(ui.Failed)
	}
	names := make([]string, 0, 1)
	for _, l := range r.call.GetLabels() {
		if name := cmp.Or(l.GetText(), l.GetBadge()); name != "" {
			names = append(names, name)
		}
	}
	name := cmp.Or(strings.Join(slices.Compact(names), ", "), r.text, "Tool")
	about, went := short(tag.GetPreview(), r.dir), d.status
	if r.open && d.patch != "" {
		about, went = "", "" // The diff says both.
	}
	status := []element.Node{}
	say := func(words string, looks ...style.Style) {
		if words != "" {
			status = append(status, ui.Quiet(words, append(looks, ui.Line, style.Style{FlexShrink: style.Off})...))
		}
	}
	began := time.Time{}
	if stamp := r.message.GetTime(); stamp != nil {
		began = stamp.AsTime()
	}
	switch {
	case r.live:
		if p := r.progress; p != nil {
			line := p.GetMessage()
			if p.Total != nil && p.GetTotal() > 0 {
				line = strings.TrimSpace(strconv.FormatFloat(p.GetProgress(), 'f', -1, 64) + " of " + strconv.FormatFloat(p.GetTotal(), 'f', -1, 64) + " " + line)
			}
			status = append(status, ui.Quiet(line, ui.Line))
		}
		status = append(status, elapsed(began))
	case r.result == nil && r.call != nil:
		say("no result")
	default:
		if risky(&r) {
			status = append(status, ui.Status(ui.Attention, "suspicious"))
		}
		if d.state == ui.Failed {
			status = append(status, component.Text(cmp.Or(d.status, "failed"), ui.Line, style.Style{FG: t.Danger, FlexShrink: style.Off}))
		} else {
			say(went)
		}
		if stamp := r.result.GetTime(); stamp != nil && !began.IsZero() {
			if took := stamp.AsTime().Sub(began); took >= time.Second {
				say(span(took))
			}
		}
	}
	head := component.Row(ui.Filling(component.Props{Gap: 2}),
		component.Text(name, ui.Line, style.Style{FlexShrink: style.Off, MaxWidth: style.Pct(60)}), ui.Quiet(about, ui.Line, ui.Fill),
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off, MaxWidth: style.Pct(60)}, status...))
	var body element.Node
	shown := partView(share{d, r.key})
	if r.whole {
		shown = wholeView(share{d, r.key})
	}
	if r.open && (r.result != nil || r.risk != nil) {
		body = component.Col(component.Props{MinWidth: style.Zero, Padding: style.Edges{Left: 2}}, dangers(&r), shown, more(&r, &d, act))
	}
	return component.Col(component.Props{MinWidth: style.Zero}, component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, glyph, head), body)
})

func risky(r *row) bool { return r.risk != nil || len(r.result.GetInjections()) > 0 }

// dangers says what the scanner found in the output of a call, and where the output came from.
func dangers(r *row) element.Node {
	var all []element.Node
	for _, i := range r.result.GetInjections() {
		words := cmp.Or(i.GetFrom(), "This output") + " holds text that reads like instructions to the agent (" + threats(i.GetThreats()) + "). "
		switch i.GetDid() {
		case "fenced":
			words += "The agent got it marked as data."
		case "removed":
			words += "It was removed before the agent read it."
		case "refused":
			words += "The agent did not get it."
		case "kept":
			words += "The agent read it as it is."
		}
		all = append(all, ui.Status(ui.Attention, strings.TrimSpace(words)))
	}
	if risk := r.risk; risk != nil && len(all) == 0 {
		words := "This output holds text that reads like instructions to the agent (" + threats(risk.GetFindings()) + "). The agent got it marked as data."
		if risk.GetRedacted() {
			words = "This output held text that reads like instructions to the agent (" + threats(risk.GetFindings()) + "). It was removed before the agent read it."
		}
		all = append(all, ui.Status(ui.Attention, words))
	}
	if all == nil {
		return nil
	}
	return component.Col(component.Props{MinWidth: style.Zero}, all...)
}

func threats(ids []string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = strings.ToLower(worded(id))
	}
	return cmp.Or(strings.Join(names, ", "), "unknown")
}

// more offers the reader when a call has more to say than its row shows, or says what is left where there is no reader.
func more(r *row, d *content, act hands) element.Node {
	left := left(r, d)
	switch {
	case left == "":
		return nil
	case act.read != nil:
		return clickable("o "+left, func() { act.read(r) })
	case r.whole:
		return ui.Quiet("Enter folds it", ui.Line)
	case longer(r):
		return ui.Quiet("Enter "+left, ui.Line)
	case r.result.GetResult().GetCut(), r.result.GetTruncated(), wholeOf(r.result.GetResult()) != "":
		return ui.Quiet("This is the beginning of a longer result.", ui.Line)
	}
	return nil
}

// longer reports whether the message of a call holds more than its row shows.
func longer(r *row) bool {
	if r.kind != callRow {
		return false
	}
	d := contentOf(r.call, r.result, r.dir)
	return long(&d)
}

func long(d *content) bool {
	return lineCount(d.text) > longResult || d.patch != "" && lineCount(d.patch) > 3*longResult+2 || len(d.items) > longResult || factCount(d.facts) > longResult || longItems(d.items) || len(d.todos) > fewTasks
}

// left says how to get at what a row leaves out, empty when it leaves out nothing.
func left(r *row, d *content) string {
	result := r.result.GetResult()
	saved := result.GetSaved()
	switch {
	case result.GetCut(), r.result.GetTruncated(), wholeOf(result) != "":
		return "reads all of it"
	case lineCount(d.text) > longResult:
		return "reads all " + plural(lineCount(d.text), "line")
	case long(d):
		return "reads all of it"
	case len(d.pictures) > 0 && d.pictures[0].path != "":
		return "shows it"
	case len(saved) > 0:
		return "reads " + plural(len(saved), "saved file")
	}
	return ""
}

// wholeOf returns the path of the saved file with the whole of an output the result shows a part of, empty when it shows all.
func wholeOf(result *toolsv1.ToolResult) string {
	for _, f := range result.GetSaved() {
		switch f.GetKind() {
		case toolsv1.SavedKind_SAVED_KIND_OUTPUT, toolsv1.SavedKind_SAVED_KIND_REPEATED:
			return f.GetPath()
		case toolsv1.SavedKind_SAVED_KIND_DECLARED: // A command names the file with its output itself.
			if result.GetKind() == toolsv1.ToolViewKind_TOOL_VIEW_KIND_TERMINAL {
				return f.GetPath()
			}
		}
	}
	return ""
}

func longItems(all []item) bool {
	return slices.ContainsFunc(all, func(i item) bool { return lines(i.text, proseWidth) > 2 })
}

func factCount(all []ui.Fact) int {
	n := len(all)
	for _, f := range all {
		n += factCount(f.Rows)
	}
	return n
}

type share struct {
	content
	key string
}

// partView draws the part of a result that shows in the log.
var partView = component.New(func(c *state.Ctx, p share) element.Node {
	t, d := state.Use(c, app.Theme), &p.content
	var all []element.Node
	add := func(n element.Node) { all = append(all, n) }
	if d.fault != "" {
		add(component.Text(d.fault, ui.Prose, style.Style{FG: t.Danger}))
	}
	if d.patch != "" {
		patch, _ := clipped(d.patch, 3*longResult)
		add(diffView(patch, d.file))
	}
	switch {
	case d.text == "":
	case d.terminal:
		add(tail(tailProps{d.text, longResult}))
	case d.number > 0 || d.language != "":
		add(source(sourceProps{d.text, d.language, d.number, longResult}))
	case d.prose:
		text, left := headOf(d.text, longResult)
		if left > 0 {
			text += " ..."
		}
		add(prose(proseProps{text: text}))
	default:
		text, _ := headOf(d.text, longResult)
		add(component.Text(text, ui.Prose))
	}
	for i, it := range d.items {
		if i == longResult && len(d.items) > longResult+1 {
			add(ui.Quiet(plural(len(d.items)-i, "more item"), ui.Line))
			break
		}
		add(itemView(itemProps{it, 2}))
	}
	if d.facts != nil {
		add(ui.Sheet(firstFacts(d.facts, longResult)...))
	}
	if d.todos != nil {
		add(todoLines(d.todos, fewTasks))
	}
	for _, pic := range d.pictures {
		if len(pic.data) > 0 {
			add(pictureView(pictureProps{pic.name, string(pic.data), 10}))
		} else if pic.name != d.status {
			add(ui.Quiet(pic.name, ui.Line))
		}
	}
	for _, note := range d.notes {
		text, left := headOf(note, 3)
		if left > 0 {
			text += " ..."
		}
		add(ui.Quiet(text, ui.Prose))
	}
	if all == nil {
		return nil
	}
	return component.Col(component.Props{MinWidth: style.Zero}, all...)
})

// headOf returns the first lines of text, and how many it left out.
func headOf(s string, most int) (string, int) {
	all := strings.Split(s, "\n")
	if len(all) > most+1 {
		return strings.Join(all[:most], "\n"), len(all) - most
	}
	if limit := most * proseWidth; len(s) > limit+proseWidth {
		runes := []rune(s)
		return string(runes[:min(len(runes), limit)]), 1
	}
	return s, 0
}

// firstFacts returns the first facts, with those under them, that take at most most lines.
func firstFacts(all []ui.Fact, most int) []ui.Fact {
	var kept []ui.Fact
	for _, f := range all {
		if most <= 0 {
			break
		}
		most--
		f.Rows = firstFacts(f.Rows, most)
		most -= factCount(f.Rows)
		if text, left := headOf(f.Value, 3); left > 0 {
			f.Value = text + " ..."
		}
		kept = append(kept, f)
	}
	return kept
}

func diffView(patch, file string) element.Node {
	return component.DiffView(component.DiffViewProps{Patch: patch, FileName: file, WordDiff: true})
}

type tailProps struct {
	text string
	most int
}

// tail draws the last lines of a command's output, with its colors.
var tail = component.New(func(c *state.Ctx, p tailProps) element.Node {
	all := strings.Split(p.text, "\n")
	from := 0
	if len(all) > p.most+1 {
		from = len(all) - p.most
	}
	nodes := make([]element.Node, 0, len(all)-from+1)
	if from > 0 {
		nodes = append(nodes, ui.Quiet(plural(from, "line")+" above", ui.Line))
	}
	for i, line := range all[from:] {
		if len(line) > 4096 {
			line = line[:4096]
		}
		nodes = append(nodes, component.RichText(component.Props{Key: strconv.Itoa(i), TextWrap: style.WrapTruncate, MinHeight: 1}, text.Parse(text.ExpandTabs(line, 8))...))
	}
	return component.Col(component.Props{MinWidth: style.Zero}, nodes...)
})

type sourceProps struct {
	text, language string
	first, most    int
}

// source draws lines of a file with their numbers.
var source = component.New(func(c *state.Ctx, p sourceProps) element.Node {
	code, _ := headOf(p.text, cmp.Or(p.most, 1<<30))
	props := component.CodeBlockProps{Code: code, Language: p.language, Header: element.Fragment()}
	if p.first > 0 {
		wide := len(strconv.Itoa(p.first + lineCount(code)))
		props.Gutter = func(line int) element.Node {
			number := strconv.Itoa(p.first + line)
			return ui.Quiet(strings.Repeat(" ", wide-len(number))+number, style.Style{Ornament: style.On})
		}
	}
	return component.CodeBlock(props)
})

type itemProps struct {
	item
	most int // How many lines of its text show, 0 for all.
}

var itemView = component.New(func(c *state.Ctx, p itemProps) element.Node {
	var glyph, about, words element.Node
	if p.state != ui.Plain {
		glyph = ui.Mark(p.state)
	}
	if p.about != "" {
		about = ui.Quiet(p.about, ui.Line, ui.Fill)
	}
	if text := p.text; text != "" {
		if p.most > 0 {
			var left int
			if text, left = headOf(oneLine(text), p.most); left > 0 {
				text += " ..."
			}
			words = ui.Quiet(text, ui.Prose, style.Style{Padding: style.Edges{Left: 2}})
		} else {
			words = prose(proseProps{text: text, indent: 2})
		}
	}
	return component.Col(component.Props{MinWidth: style.Zero}, component.Row(component.Props{Gap: 2, MinWidth: style.Zero},
		component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, glyph, component.Text(p.name, ui.Line)), about), words)
})

type pictureProps struct {
	name, data string
	rows       int
}

// pictureView draws an image where the terminal can, in as many colors as it has.
var pictureView = component.New(func(c *state.Ctx, p pictureProps) element.Node {
	read := link.Load(c, func(context.Context, link.Conn) (image.Image, error) {
		img, _, err := image.Decode(bytes.NewReader([]byte(p.data)))
		if err != nil {
			return nil, errors.New("This image is of a kind the terminal client cannot draw: " + p.name + ".")
		}
		return img, nil
	}, p.data)
	return ui.Show(read, func(img image.Image) element.Node {
		props := component.ImageProps{Source: img, Fit: graphics.FitContain}
		props.Label = p.name
		if props.MaxWidth = style.Full; p.rows > 0 {
			props.Height = style.Cells(p.rows)
			size := img.Bounds().Size()
			props.Width = style.Cells(max(2*p.rows*size.X/max(size.Y, 1), 1))
		} else {
			props.Style = style.Merge(ui.Fill, props.Style)
		}
		return component.Image(props)
	})
})

// agentView draws a subagent: what it was asked, what it does now, and what it used.
var agentView = component.New(func(c *state.Ctx, r row) element.Node {
	t, a := state.Use(c, app.Theme), r.agent
	glyph := ui.Mark(ui.Working)
	doing := strings.TrimSpace(a.GetTool() + "  " + a.GetPreview())
	switch a.GetStatus() {
	case "queued":
		glyph, doing = ui.Mark(ui.Off), "waits for its turn"
	case "waiting_to_resume":
		glyph, doing = ui.Mark(ui.Attention), cmp.Or(a.GetText(), "waits to go on")
	case "completed":
		glyph, doing = ui.Mark(ui.Good), a.GetSummary()
	case "failed", "error", "timeout", "interrupted":
		glyph, doing = ui.Mark(ui.Failed), cmp.Or(a.GetFailureWords(), a.GetSummary(), a.GetStatus())
	default:
		doing = cmp.Or(doing, a.GetText(), "working")
	}
	used := ""
	if n := a.GetInputTokens() + a.GetOutputTokens(); n > 0 {
		used = brief(n) + " tokens"
	}
	var took element.Node
	if r.live && a.GetStatus() != "queued" && a.GetStarted() != nil {
		took = elapsed(a.GetStarted().AsTime())
	} else if s := a.GetDurationSeconds(); s > 0 {
		took = ui.Quiet(span(seconds(s)), ui.Line, style.Style{FlexShrink: style.Off})
	}
	var spent element.Node
	if used != "" {
		spent = ui.Quiet(used, ui.Line, style.Style{FlexShrink: style.Off})
	}
	branch := component.Text("└", style.Style{FG: t.FGSecondary, FlexShrink: style.Off, Ornament: style.On})
	return component.Row(component.Props{Gap: 1, MinWidth: style.Zero, Padding: style.Edges{Left: style.Cells(2 + 2*r.depth)}}, branch, glyph,
		component.Row(component.Props{Gap: 2, MinWidth: style.Zero, FlexGrow: 1, FlexBasis: style.Zero},
			component.Text(strings.Join(strings.Fields(a.GetGoal()), " "), ui.Line, style.Style{MaxWidth: style.Pct(55), FlexShrink: style.Off}),
			ui.Quiet(oneLine(doing), ui.Line, ui.Fill), spent, took))
})

// height estimates how many lines a row takes before it was drawn.
func (r *row) height(width int) int {
	width = max(width-4, 10)
	narrow := min(width, proseWidth)
	n := 1
	switch r.kind {
	case askedRow, sentRow:
		if n = lines(r.text, narrow-8); r.folds && !r.open {
			n = shortened + 1
		}
		n += len(r.message.GetAttachments()) + min(len(r.message.GetMedia()), 1) + min(len(r.message.GetReactions()), 1)
	case answerRow, saidRow, heardRow, postRow, sideRow, noticeRow, steerRow, cardRow:
		n = lines(r.text, narrow) + min(len(r.message.GetReactions()), 1)
	case thoughtRow, summaryRow, eventRow:
		if r.open {
			n += lines(r.text, narrow)
		}
	case callRow:
		if r.open && r.result != nil {
			d := contentOf(r.call, r.result, r.dir)
			n += d.height(narrow)
		}
	case tasksRow:
		if r.open {
			n += min(len(r.tasks.GetTodos()), fewTasks)
		}
	}
	if r.first {
		n++
	}
	return max(n, 1)
}

func (d *content) height(width int) int {
	n := 0
	if d.fault != "" {
		n += lines(d.fault, width)
	}
	if d.patch != "" {
		n += min(lineCount(d.patch), 3*longResult)
	}
	if d.text != "" {
		n += min(lineCount(d.text), longResult+2)
	}
	for _, i := range d.items[:min(len(d.items), longResult)] {
		n++
		if i.text != "" {
			n += min(lines(i.text, width), 2)
		}
	}
	n += min(factCount(d.facts), longResult) + min(len(d.todos), fewTasks) + len(d.notes)
	for _, p := range d.pictures {
		if n++; len(p.data) > 0 {
			n += 9
		}
	}
	return n
}
