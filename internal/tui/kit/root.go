package kit

import (
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Provide gives children the program's Env, with its toasts and dialogs. A program uses it once, around everything else.
func Provide(env *Env, children ...element.Node) *element.Element {
	inside := append([]element.Node{mount(env)}, children...)
	inside = append(inside, Dialogs())
	// Toasts appear at the top, away from the dialog buttons and the composer.
	return component.ToastProvider(component.ToastProviderProps{Side: style.Top | style.Right},
		element.Provide(Context, env, inside...),
	)
}

// mount gives the Env the parts of the program that are only available to a mounted component.
var mount = component.New(func(c *state.Ctx, env *Env) element.Node {
	program, toasts := state.Use(c, app.Current), state.Use(c, component.Toasts)
	state.UseEffect(c, func() state.Cleanup {
		env.Mount(program, toasts)
		return nil
	}, state.OnMount)
	return nil
})
