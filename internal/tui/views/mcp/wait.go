package mcp

import (
	"context"
	"sync"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// watchedProps are the props of watched.
type watchedProps struct {
	node element.Node
	gone func() // Called when the content is no longer shown
}

// watched shows a dialog's content and calls gone when the dialog closes, regardless of how it was closed.
var watched = component.New(func(c *state.Ctx, props watchedProps) element.Node {
	state.UseEffect(c, func() state.Cleanup { return props.gone }, state.OnMount)
	return props.node
})

// wait asks the user something in a dialog and waits for the answer. It returns false if the user closes the dialog without answering or
// if ctx ends.
func wait[V any](ctx context.Context, env *kit.Env, title string, body func(answer func(V)) element.Node) (V, bool) {
	answers, gone := make(chan V, 1), make(chan struct{})
	left := sync.OnceFunc(func() { close(gone) })
	shut := env.Dialog(kit.Dialog{Title: title, Width: 76, Body: func(shut func()) element.Node {
		return watched(watchedProps{gone: left, node: body(func(v V) {
			select {
			case answers <- v:
			default:
			}
			shut()
		})})
	}})
	defer shut()
	var none V
	select {
	case v := <-answers:
		return v, true
	case <-gone:
		// An answer also closes the dialog, so both channels can be ready.
		select {
		case v := <-answers:
			return v, true
		default:
			return none, false
		}
	case <-ctx.Done():
		return none, false
	}
}

// option is an answer that ask offers.
type option struct {
	label string
	value string
	tone  style.Tone
}

// ask shows a question with a button for each answer and waits. It returns an empty string if the user closes the dialog.
func ask(ctx context.Context, env *kit.Env, title, question string, options ...option) string {
	picked, _ := wait(ctx, env, title, func(answer func(string)) element.Node {
		row := make([]element.Node, len(options))
		for i, o := range options {
			row[i] = button(o.label, o.tone, func() { answer(o.value) })
		}
		return component.Col(component.Props{Gap: 1}, component.Text(question),
			component.Row(component.Props{Gap: 1, FlexWrap: style.On, JustifyContent: style.End}, row...))
	})
	return picked
}

// valuesForm are the props of askValues.
type valuesForm struct {
	about string           // Text above the fields
	specs []*mcpv1.EnvSpec // Values to request
	yes   string           // Submit button label
	send  func(values map[string]string)
}

// askValues asks for the values that a catalog entry needs. Secret values are hidden while the user types.
var askValues = component.New(func(c *state.Ctx, props valuesForm) element.Node {
	given := state.UseBinding(c, state.Default(map[string]string{}))
	failed, setFailed := state.UseState(c, "")
	send := func() {
		values := map[string]string{}
		for _, spec := range props.specs {
			value := kit.Or(given.Get()[spec.GetName()], spec.GetDefault())
			if value == "" && spec.GetRequired() {
				setFailed(kit.T("%s is required.", spec.GetName()))
				return
			}
			if value != "" {
				values[spec.GetName()] = value
			}
		}
		props.send(values)
	}
	fields := make([]element.Node, len(props.specs))
	for i, spec := range props.specs {
		name := spec.GetName()
		hint := spec.GetPrompt()
		if spec.GetRequired() {
			hint = kit.T("%s (required)", kit.Or(hint, kit.T("A value")))
		}
		in := component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Key: name, Label: name, AutoFocus: i == 0}, Hint: hint,
				Value: state.Bind(given.Get()[name], func(next string) {
					given.Update(func(prev map[string]string) map[string]string {
						all := map[string]string{name: next}
						for k, v := range prev {
							if k != name {
								all[k] = v
							}
						}
						return all
					})
				}),
			},
			Placeholder: spec.GetDefault(), OnSubmit: func(string) { send() },
		}}
		if spec.GetSecret() {
			in.Mask = '•'
		}
		fields[i] = component.Input(in)
	}
	var problem element.Node
	if failed != "" {
		problem = kit.Banner(style.Danger, failed)
	}
	return component.Col(component.Props{Gap: 1}, component.Text(props.about),
		component.Col(component.Props{Gap: 1}, fields...), problem,
		component.Row(component.Props{JustifyContent: style.End}, button(kit.Or(props.yes, kit.T("Continue")), style.Primary, send)))
})

// waitValues asks for values in a dialog and waits for them.
func waitValues(ctx context.Context, env *kit.Env, title, about, yes string, specs []*mcpv1.EnvSpec) (map[string]string, bool) {
	return wait(ctx, env, title, func(answer func(map[string]string)) element.Node {
		return askValues(valuesForm{about: about, specs: specs, yes: yes, send: answer})
	})
}
