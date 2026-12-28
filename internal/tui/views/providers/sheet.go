package providers

import (
	"context"
	"maps"
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// sheet is a dialog that asks for several values at once. It is for values without their own field in a request message, so kit.Form
// cannot build the inputs: an account's fields, which only the server knows, a limit's fields, which the server describes, or the values
// that a sign-in method needs before it starts.
type sheet struct {
	Title  string                                                    // Dialog title
	About  string                                                    // Explanation above the fields
	Notes  []string                                                  // Notes to read before continuing
	Fields []field                                                   // Inputs to show
	Yes    string                                                    // Submit button label
	Tone   style.Tone                                                // Tone for the dialog and its submit button
	Submit func(ctx context.Context, values map[string]string) error // Receives the values by field ID
}

// field is an input in a sheet.
type field struct {
	ID      string       // Key for the value in Submit
	Label   string       // Input label
	Hint    string       // Help text below the input
	Value   string       // Initial value
	Place   string       // Placeholder text
	Need    bool         // Requires a value
	Secret  bool         // Hides the typed text
	Lines   bool         // Allows several lines
	Choices []kit.Choice // Options to choose from instead of typing
}

// ask shows a sheet. The sheet closes when Submit succeeds.
func (d desk) ask(s sheet) {
	d.env.Dialog(kit.Dialog{Title: s.Title, Tone: s.Tone, Width: 84, Body: func(shut func()) element.Node {
		return fenced(sheetBody(sheetProps{sheet: s, shut: shut}))
	}})
}

// fenced stops plain keys in a dialog from reaching the page behind it, because the page's actions use plain keys too.
func fenced(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Style{MinHeight: style.Zero}, Listeners: event.Listeners{Handlers: event.Handlers{
		OnKeyDown: func(ev *event.KeyEvent) {
			if !ev.DefaultPrevented() && ev.Key == event.KeyRune && ev.Mod&^event.ModShift == 0 {
				ev.StopPropagation()
			}
		},
	}}}, children...)
}

type sheetProps struct {
	sheet
	shut func()
}

var sheetBody = component.New(func(c *state.Ctx, props sheetProps) element.Node {
	env := kit.Use(c)
	values, setValues := state.UseStateFunc(c, func() map[string]string {
		all := map[string]string{}
		for _, f := range props.Fields {
			all[f.ID] = f.Value
		}
		return all
	})
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	send := func() {
		if busy {
			return
		}
		for _, f := range props.Fields {
			if f.Need && strings.TrimSpace(values[f.ID]) == "" {
				setFailed(kit.T("Fill in \"%s\" first.", f.Label))
				return
			}
		}
		setBusy(true)
		setFailed("")
		go func() {
			err := props.Submit(env.Life(), maps.Clone(values))
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			props.shut()
		}()
	}

	rows := []element.Node{kit.Quiet(props.About)}
	for _, note := range props.Notes {
		rows = append(rows, kit.Banner(style.Secondary, note))
	}
	for i, f := range props.Fields {
		rows = append(rows, control(f, i == 0, values[f.ID], func(next string) {
			all := maps.Clone(values)
			all[f.ID] = next
			setValues(all)
			setFailed("")
		}, send))
	}
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Label: kit.T("Working")})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	}
	tone := props.Tone
	if tone == style.ToneAuto {
		tone = style.Primary
	}
	// The fields scroll if they do not all fit, and the buttons stay visible.
	body := component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: style.Style{MaxHeight: style.Full, MinHeight: 3, FlexShrink: 1}}},
		component.Col(component.Props{Gap: 1}, rows...))
	buttons := component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off}, kit.Buttons(
		kit.Action{Label: kit.T("Cancel"), Do: props.shut},
		kit.Action{Label: props.Yes, Primary: true, Tone: tone, Disabled: busy, Do: send},
	))
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, body, status, buttons)
})

// control returns the input component for a field.
func control(f field, first bool, value string, set func(string), send func()) element.Node {
	what := component.Field[string]{
		Props: component.Props{Key: f.ID, Label: f.Label, AutoFocus: first}, Hint: f.Hint, Required: f.Need, Value: state.Bind(value, set),
	}
	if len(f.Choices) > 0 {
		options := make([]component.Choice[string], len(f.Choices))
		for i, o := range f.Choices {
			options[i] = component.Choice[string]{
				Item:  component.Item{ID: "option:" + o.Value, Label: kit.Or(o.Label, o.Value), Description: o.About, Badge: o.Badge, Disabled: o.Disabled},
				Value: o.Value,
			}
		}
		return component.Select(component.SelectProps[string]{Field: what, Choices: component.Choices[string]{
			Options: options, Filter: component.Filter{Show: len(options) > 10},
		}})
	}
	text := component.TextField{Field: what, Placeholder: f.Place}
	if f.Lines {
		return component.TextArea(component.TextAreaProps{TextField: text, Rows: 3, MaxRows: 10})
	}
	text.OnSubmit = func(string) { send() }
	in := component.InputProps{TextField: text}
	if f.Secret {
		in.Mask = '•'
	}
	return component.Input(in)
}

// linesOf returns the non-empty lines in text, without surrounding spaces.
func linesOf(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}
