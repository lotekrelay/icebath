package kit

import (
	"context"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// AskProps configures an [Ask].
type AskProps[T any] struct {
	Title  string
	About  string // What it is for, or what it does.
	Yes    string // The label of the button that sends it.
	Danger bool
	Start  T // What the form holds at first.

	Fields func(state.Binding[T]) element.Node
	Send   func(context.Context, T) error // Usually the Submit of a link.Doing. The form stays open with its reason when it fails.
	Shut   func()                         // Runs when the form was sent and when the person closes it.
	Forget bool                           // What was typed is a secret, which goes from the form with every try.
}

// Ask is a form in a dialog. Draw it for as long as it is open. It closes once Send worked.
func Ask[T any](p AskProps[T]) element.Node {
	return ui.Dialog(component.DialogProps{Title: p.Title, Width: style.Clamp(40, style.Full-4, 80), Open: state.Bind(true, func(bool) { p.Shut() })},
		element.New(renderAsk[T], p))
}

func renderAsk[T any](c *state.Ctx, p AskProps[T]) element.Node {
	value := state.UseBinding(c, state.Default(p.Start))
	var about element.Node
	if p.About != "" {
		about = ui.Quiet(p.About, ui.Prose)
	}
	// The fields give way when room is short. The buttons, and the reason under them when the server refuses, are always on screen.
	return component.Form(component.FormProps[T]{Field: component.Field[T]{Props: component.Props{MinHeight: style.Zero, FlexShrink: style.On}, Value: value},
		Action: func(ctx context.Context, v T) error {
			if p.Forget {
				value.Set(p.Start)
			}
			err := p.Send(ctx, v)
			if err == nil {
				p.Shut()
			}
			return err
		},
		Render: func(value state.Binding[T]) element.Node {
			return component.Col(component.Props{MinHeight: style.Zero, FlexShrink: style.On}, fields(fieldsProps{p.Title, Stack(about, p.Fields(value))}),
				component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, send(sendProps{p.Yes, p.Danger}), ui.Button(ui.Can("Cancel", "", p.Shut), false)))
		}})
}

type fieldsProps struct {
	title string
	body  element.Node
}

// fields scrolls what a form asks when room is short. The row under it, which is blank otherwise, says that there is more below.
var fields = component.New(func(c *state.Ctx, p fieldsProps) element.Node {
	view := state.UseRef[*element.Host](c, nil)
	at := state.Use(c, element.WatchLayout(view))
	more := " "
	if at.Scroll.Y < at.ScrollMax.Y {
		more = "More below"
	}
	return element.Fragment(component.ScrollView(component.ScrollViewProps{Ref: view, Label: p.title, FlexShrink: style.On, MinHeight: 3}, p.body),
		ui.Quiet(more, ui.Line, style.Style{FlexShrink: style.Off}))
})

type sendProps struct {
	label  string
	danger bool
}

// send is the button that sends a form.
var send = component.New(func(c *state.Ctx, p sendProps) element.Node {
	props := component.ButtonProps{Label: p.label, Submit: true, Material: style.Solid, Tone: style.Primary, State: style.Busy.If(state.Use(c, component.FormStatus).Pending)}
	if p.danger {
		props.Tone = style.Danger
	}
	return component.Button(props)
})

// Entry is a field of one line in an [Ask].
type Entry struct {
	Label, Example, Hint string
	First, Needed        bool // It has the keyboard as the form opens. It cannot be empty.
	Secret               bool // What is typed does not show.
	Check                func(string) error
}

// In draws the field.
func (e Entry) In(value state.Binding[string]) element.Node {
	p := component.InputProps{TextField: component.TextField{Placeholder: e.Example, Field: component.Field[string]{
		Props: component.Props{Label: e.Label, AutoFocus: e.First}, Value: value, Required: e.Needed, Hint: e.Hint, Validate: e.Check}}}
	if e.Secret {
		p.Mask = '•'
	}
	return component.Input(p)
}

// Secret is a password on its way to one call. Take hands it over and forgets it, so what an action worked on does not keep it.
type Secret struct{ text string }

// Hide returns text as a [Secret].
func Hide(text string) *Secret { return &Secret{text} }

// Take returns the secret, once.
func (s *Secret) Take() string {
	text := s.text
	s.text = ""
	return text
}

// UseTell is a hook that returns what shows how a form went, for the Done of an action that is sent with Submit, which says nothing itself.
func UseTell(c *state.Ctx) func(title string, out link.Outcome) {
	l := state.Use(c, link.Current)
	return func(title string, out link.Outcome) {
		if out.Text() != "" {
			l.Tell(link.Notice{Tone: out.Tone, Title: title, Body: out.Text()})
		}
	}
}
