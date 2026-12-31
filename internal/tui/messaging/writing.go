package messaging

import (
	"context"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type writingProps struct {
	label   string
	send    func(ctx context.Context, text string) error
	handles []string // What @ completes to, without the @.
	bare    bool     // It may go without text, such as with a file.
}

// writing is the field a message to a room, a bot or another icebath is written in. What is typed stays until the server took it. Enter
// sends, Shift+Enter begins a line, and Tab completes a handle.
var writing = component.New(func(c *state.Ctx, p writingProps) element.Node {
	text, set := state.UseState(c, "")
	caret, move := state.UseState(c, 0)
	busy, going := state.UseState(c, false)
	problem, tell := state.UseState[error](c, nil)
	input := state.UseRef(c, component.TextHandle{})
	ui.UseArrival(c, func() ui.Target { return input.Current })
	form := state.UseRef(c, component.FormHandle{})
	shell.UseInterrupt(c, func(by shell.Interrupt) bool {
		if by == shell.CtrlC && text != "" {
			set("")
			return true
		}
		return false
	})

	// The word with @ the caret stands behind, and the first handle it can become.
	start, offer := -1, ""
	if before := text[:min(caret, len(text))]; strings.Contains(before, "@") {
		at := strings.LastIndexByte(before, '@')
		typed := before[at+1:]
		if (at == 0 || strings.ContainsAny(before[at-1:at], " \n\t(")) && !strings.ContainsAny(typed, " \n\t") {
			for _, handle := range p.handles {
				if len(typed) < len(handle) && strings.HasPrefix(strings.ToLower(handle), strings.ToLower(typed)) {
					start, offer = at+1, handle
					break
				}
			}
		}
	}
	hint := "Enter sends, Shift+Enter begins a new line."
	if offer != "" {
		hint = "Tab completes @" + offer + "."
	}
	return component.Col(component.Props{FlexShrink: off}, component.Form(component.FormProps[struct{}]{Ref: form, Action: func(ctx context.Context, _ struct{}) error {
		if strings.TrimSpace(text) == "" && !p.bare {
			return nil
		}
		going(true)
		err := p.send(ctx, text)
		going(false)
		if tell(err); err == nil {
			set("")
		}
		return nil // The field shows the refusal, and what was typed stays.
	}, Render: func(state.Binding[struct{}]) element.Node {
		return component.TextArea(component.TextAreaProps{Rows: 1, MaxRows: 6, SubmitOnEnter: true, TextField: component.TextField{Ref: input, Placeholder: p.label,
			OnSubmit: func(string) { form.Current.Submit() }, OnCaretMove: func(at component.TextCaret) { move(at.Offset) },
			Field: component.Field[string]{Value: state.Bind(text, func(next string) { set(next); tell(nil) }), Hint: hint, Err: problem, ReadOnly: busy,
				Props: component.Props{Tooltip: p.label, Width: style.Full, OnKeyDown: func(ev *event.KeyEvent) {
					if offer != "" && ev.Matches("tab") {
						ev.PreventDefault()
						ev.StopPropagation()
						input.Current.Replace(start, caret, offer+" ")
					}
				}}}}})
	}}))
})
