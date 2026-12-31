package chats

import (
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// edit is the name of a conversation while the person writes it in its row.
type edit struct {
	name    state.Binding[string]
	busy    bool
	refused bool // The server did not take the name. The list says why.
	save    func(string)
	leave   func()
}

type lineProps struct {
	row
	wide  bool
	now   time.Time
	shown bool   // It is the conversation on screen.
	here  string // The folder this window works in, which goes without saying.
	edit  *edit
}

// tall returns how many lines a conversation takes.
func tall(_ row, wide bool) int {
	if wide {
		return 1
	}
	return 2
}

// line draws a conversation: how it is doing, its name and when, then what it does or said last and where it works. A wide list has all of
// it in one line of columns.
var line = component.New(func(c *state.Ctx, p lineProps) element.Node {
	t, words := state.Use(c, app.Theme), link.Words(c)
	ink := style.Ink{}
	switch {
	case p.shown:
		ink = style.Ink{FG: t.Primary, Attrs: style.Bold}
	case p.GetUnread(), p.state == ui.Attention:
		ink = style.Ink{FG: t.FGHighlight, Attrs: style.Bold}
	}
	at := p.GetUpdated()
	if p.hit != nil {
		at = p.hit.GetTime()
	}
	var name element.Node = component.Text(named(p.Session), ui.Line, ui.Fill, style.Style{Ink: ink})
	if p.edit != nil {
		name = pen(p.edit)
	}
	var word element.Node
	if p.word != "" {
		tint, tinted := map[ui.State]style.Color{ui.Attention: t.Warning, ui.Failed: t.Danger, ui.Working: t.Primary}[p.state]
		if !tinted {
			tint = t.FGSecondary
		}
		word = component.Text(p.word, style.Style{Ink: style.Ink{FG: tint}, TextWrap: style.WrapNone, FlexShrink: style.Off})
	}
	when := ui.Quiet(moment(words, at, p.now, p.dated), style.Style{TextWrap: style.WrapNone, FlexShrink: style.Off})
	where := ui.Quiet(p.where(words.Number), ui.Line, style.Style{FlexShrink: style.Off, MaxWidth: style.Full * 2 / 5})
	doing := p.detail(t)
	indent := style.Edges{Left: style.Cells(2 * min(p.depth, 6))}
	if p.wide {
		return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero, Padding: indent},
			component.Row(component.Props{Gap: 1, Width: style.Pct(38), FlexShrink: style.Off}, ui.Mark(p.state), name),
			component.Row(ui.Filling(component.Props{Gap: 1}), word, doing), where, when)
	}
	return component.Col(component.Props{FlexGrow: 1, MinWidth: style.Zero, Padding: indent},
		component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, ui.Mark(p.state), name, when),
		component.Row(component.Props{Gap: 1, MinWidth: style.Zero, Padding: style.Edges{Left: 2}}, word, doing, where))
})

// where says what sets a conversation apart from those of this window: its folder, the program or app it came from, and the subagents
// the list leaves out.
func (p lineProps) where(number func(any) string) string {
	var parts []string
	if p.below > 0 && !p.open {
		parts = append(parts, "+"+number(p.below)+" subagents")
	}
	if p.more > 0 {
		parts = append(parts, number(p.more)+" more")
	}
	if p.depth > 0 && p.GetRelation() != "" {
		parts = append(parts, map[string]string{"branch": "branch", "subagent": "subagent", "fork": "copy", "spawned": "started by it", "continuation": "goes on from it"}[p.GetRelation()])
	} else if source := p.GetSourceTitle(); source != "" && p.GetSource() != icebath.KindTUI {
		parts = append(parts, source)
	}
	if p.hit == nil && p.GetDirectory() != "" && p.GetDirectory() != p.here && p.GetWorkspace() != p.here {
		parts = append(parts, folderOf(p.Session))
	}
	if p.GetArchived() && p.group != archived {
		parts = append(parts, "archived")
	}
	if p.shown {
		parts = append(parts, "on screen")
	}
	return strings.Join(parts, " · ")
}

// detail returns what a conversation does or said last. For a search it is what was said, with the words that match.
func (p lineProps) detail(t style.Theme) element.Node {
	quiet := style.Ink{FG: t.FGSecondary}
	look := style.Merge(ui.Fill, ui.Line)
	switch {
	case p.edit != nil && p.edit.refused:
		return component.Text("Not saved. Esc cancels.", look, style.Style{Ink: style.Ink{FG: t.Danger}})
	case p.edit != nil:
		return ui.Quiet("Enter saves, Esc cancels.", look)
	case p.hit == nil:
		return ui.Quiet(p.doing, look)
	}
	spans := []text.Span{{Text: who(p.hit) + "  ", Ink: quiet}}
	rest := oneLine(p.hit.GetSnippet())
	if before, after, found := strings.Cut(rest, ">>>"); found {
		rest = tail(before) + ">>>" + after
	}
	for {
		before, after, found := strings.Cut(rest, ">>>")
		spans = append(spans, text.Span{Text: before, Ink: quiet})
		if !found {
			break
		}
		match, next, _ := strings.Cut(after, "<<<")
		spans = append(spans, text.Span{Text: match, Ink: style.Ink{FG: t.FGHighlight, Attrs: style.Bold}})
		rest = next
	}
	return component.RichText(component.Props{Style: look}, spans...)
}

// tail returns the last words before a match, so the match shows in a narrow list too.
func tail(before string) string {
	const most = 16
	if len(before) <= most {
		return before
	}
	words := strings.SplitAfter(before, " ")
	kept := ""
	for i := len(words) - 1; i >= 0 && len(kept)+len(words[i]) <= most; i-- {
		kept = words[i] + kept
	}
	return "..." + kept
}

// who says whose words a search found.
func who(hit *sessionsv1.Hit) string {
	switch {
	case hit.GetToolTitle() != "":
		return hit.GetToolTitle()
	case hit.GetRole() == sessionsv1.Role_ROLE_USER:
		return "You"
	case hit.GetRole() == sessionsv1.Role_ROLE_TOOL:
		return "A tool"
	}
	return "The agent"
}

// pen is the field a name is written in, in the place of the name.
var pen = component.New(func(c *state.Ctx, p *edit) element.Node {
	field := component.InputProps{}
	field.Placeholder, field.Value, field.AutoFocus, field.ReadOnly = "New name", p.name, true, p.busy
	field.Material, field.Height, field.Style = style.Plain, style.Cells(1), style.Merge(ui.Fill, field.Style)
	field.OnSubmit = p.save
	field.OnKeyDown = func(ev *event.KeyEvent) {
		switch ev.Key {
		case event.KeyEscape:
			p.leave()
		case event.KeyUp, event.KeyDown, event.KeyPageUp, event.KeyPageDown:
		default:
			return
		}
		ev.PreventDefault()
		ev.StopPropagation()
	}
	return component.Input(field)
})
