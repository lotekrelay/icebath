package safety

import (
	"context"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// window is a dialog of a page. It is there while the page draws it, so what was typed in it goes with it.
func window(title string, width style.Dimension, close func(), body ...element.Node) element.Node {
	return ui.Dialog(component.DialogProps{Title: title, Width: style.Clamp(40, style.Full-4, width), Open: state.Bind(true, func(bool) { close() })},
		component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, body...))
}

// sheet is a dialog with a form. It stays open with what was typed until the server takes it.
func sheet[T any](title, yes string, danger bool, start T, send func(context.Context, T) error, close func(), fields func(state.Binding[T]) []element.Node) element.Node {
	tone := style.Primary
	if danger {
		tone = style.Danger
	}
	return window(title, 80, close, component.Form(component.FormProps[T]{Action: send, Field: component.Field[T]{Value: state.Default(start)}, Render: func(v state.Binding[T]) element.Node {
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, append(fields(v),
			component.Row(component.Props{FlexShrink: style.Off}, component.Button(component.ButtonProps{Label: yes, Submit: true, Tone: tone, Material: style.Solid})))...)
	}}))
}

type vacancy struct {
	title, why string
	fill       ui.Command
}

// vacant is an empty state whose button also answers to its key, for a command the page does not register itself.
func vacant(title, why string, fill ui.Command) element.Node {
	return emptied(vacancy{title, why, fill})
}

var emptied = component.New(func(c *state.Ctx, p vacancy) element.Node {
	ui.UseCommands(c, p.fill)
	return ui.Empty(p.title, p.why, p.fill)
})

// bar is the row of a page's commands, nothing for a page without one.
func bar(commands ...ui.Command) []element.Node {
	if len(commands) == 0 {
		return nil
	}
	return []element.Node{ui.Buttons(false, commands...)}
}

type field struct {
	label, hint, sample string
	first, need, secret bool
}

// typed is a text field of a form.
func typed(f field, value state.Binding[string]) element.Node {
	input := component.InputProps{Label: f.label, Hint: f.hint, Placeholder: f.sample, AutoFocus: f.first, Required: f.need, Value: value}
	if f.secret {
		input.Mask = '•'
	}
	return component.Input(input)
}

// option is a choice with what the server says it means.
func option[T comparable](id, label, about string, value T) component.Choice[T] {
	return component.Choice[T]{Item: component.Item{ID: id, Label: label, Description: about}, Value: value}
}

// code shows a command whole, however long it is.
func code(text string) element.Node {
	return component.CodeBlock(component.CodeBlockProps{Code: plain(text), Language: "bash", Header: ui.Quiet("Command"), TextWrap: style.WrapChar})
}

// part is a group of a detail with its heading.
func part(title string, body ...element.Node) element.Node {
	return component.Col(component.Props{FlexShrink: style.Off}, append([]element.Node{ui.Heading(title)}, body...)...)
}

// detail stacks the groups of a detail.
func detail(parts ...element.Node) element.Node {
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}
