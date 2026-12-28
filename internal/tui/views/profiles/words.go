package profiles

import (
	"context"
	"strings"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// count returns a number for a tab's badge, or an empty string for zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// yesNo returns the word for yes or no.
func yesNo(on bool) string {
	if on {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// joined joins sentences with spaces and skips empty sentences.
func joined(sentences ...string) string {
	var all []string
	for _, s := range sentences {
		if s = strings.TrimSpace(s); s != "" {
			all = append(all, s)
		}
	}
	return strings.Join(all, " ")
}

// scroll stacks children in the remaining space and scrolls if they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// lines shows each text on its own line, without gaps.
func lines(texts ...string) element.Node {
	all := make([]element.Node, len(texts))
	for i, t := range texts {
		all[i] = component.Text(t)
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// stack shows banners directly below each other, or nothing if all is empty.
func stack(all []element.Node) element.Node {
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// told shows a change's result. A dialog lists any other steps that the server completed or could not complete. Without such steps, the
// title shows in a toast.
func told(env *kit.Env, title string, done, failed []string) {
	if len(done) == 0 && len(failed) == 0 {
		env.Done(title)
		return
	}
	var all []element.Node
	for _, f := range failed {
		all = append(all, kit.Banner(style.Warning, f))
	}
	if len(done) > 0 {
		all = append(all, lines(done...))
	}
	env.Show(title, component.Col(component.Props{Gap: 1}, all...))
}

// work is a page's background work: its progress, the latest error, and functions to start and stop it.
type work struct {
	busy   string // Label for the running work. Empty while nothing runs.
	failed string // Error text from the latest work
	run    func(label string, do func(ctx context.Context, say func(string)) error)
	stop   func()
}

// useWork returns a page's background work. Only one piece of work runs at a time.
func useWork(c *state.Ctx) work {
	env := kit.Use(c)
	busy, setBusy := state.UseState(c, "")
	failed, setFailed := state.UseState(c, "")
	cancel := state.UseRef[context.CancelFunc](c, nil)
	stop := func() {
		if cancel.Current != nil {
			cancel.Current()
		}
	}
	return work{busy: busy, failed: failed, stop: stop, run: func(label string, do func(ctx context.Context, say func(string)) error) {
		if busy != "" {
			return
		}
		ctx, end := context.WithCancel(env.Life())
		cancel.Current = end
		setBusy(label)
		setFailed("")
		go func() {
			defer end()
			err := do(ctx, setBusy)
			setBusy("")
			switch {
			case err != nil && ctx.Err() != nil:
				setFailed(kit.T("Stopped."))
			case err != nil:
				setFailed(kit.Said(err))
			}
		}()
	}}
}

// status shows the running work with a stop button, or the latest error.
func (w work) status() element.Node {
	switch {
	case w.busy != "":
		return component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
			component.Spinner(component.SpinnerProps{Props: component.Props{Label: w.busy}}),
			kit.Buttons(kit.Action{Label: kit.T("Stop"), Do: w.stop}))
	case w.failed != "":
		return kit.Banner(style.Danger, w.failed)
	}
	return nil
}

// input returns a single-line text field.
func input(label, hint, place string, value state.Binding[string]) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value}, Placeholder: place,
	}})
}

// area returns a multi-line text field.
func area(label, hint string, value state.Binding[string]) element.Node {
	return component.TextArea(component.TextAreaProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value},
	}, Rows: 3, MaxRows: 12})
}

// toggle returns a switch.
func toggle(label, hint string, value state.Binding[bool]) element.Node {
	return component.Switch(component.ToggleProps{Field: component.Field[bool]{
		Props: component.Props{Label: label}, Hint: hint, Value: value,
	}})
}

// option is one of the choices in a choose control.
type option struct{ value, label string }

// choose returns a control for selecting one of several values.
func choose(label, hint string, value state.Binding[string], options ...option) element.Node {
	choices := make([]component.Choice[string], len(options))
	for i, o := range options {
		choices[i] = component.Choice[string]{Item: component.Item{ID: kit.Or(o.value, "default"), Label: o.label}, Value: o.value}
	}
	return component.Select(component.SelectProps[string]{
		Field:   component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: value},
		Choices: component.Choices[string]{Options: choices, Filter: component.Filter{Show: len(options) > 10}},
	})
}

// withPick returns a text field with a button that opens a list of choices.
func withPick(label, hint, button string, value state.Binding[string], open func()) element.Node {
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value},
		}}),
		component.Button(component.ButtonProps{Props: component.Props{
			Label: button, Tooltip: label, Listeners: kit.OnClick(open),
			Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
		}}))
}

// stamp formats a time that the server sent as text, including its date. It returns the text unchanged if it is not a valid time.
func stamp(text string) string {
	at, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return text
	}
	return kit.When(at.Local())
}
