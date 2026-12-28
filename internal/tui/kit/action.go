package kit

import (
	"context"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
)

// Action is something the user can do in a view: with a key, with a button, or from the command list.
type Action struct {
	Label    string                          // The action's name, as in "Pause the job"
	Key      string                          // Key pattern that runs it, such as "p" or "ctrl+r". An action without a key only has a button.
	Icon     component.Icon                  // Button icon
	Tone     style.Tone                      // Color and meaning. Danger marks an action that destroys something.
	Primary  bool                            // Marks the main action in its view
	Disabled bool                            // The action is shown but cannot run right now
	Hidden   bool                            // Leaves the action out
	Global   bool                            // The key also works while the user is typing in a field
	Confirm  string                          // Question to ask before it runs. If it is empty, the action runs right away.
	Run      func(ctx context.Context) error // Does the work in the background. A failure shows in a toast.
	Do       func()                          // Runs immediately instead of Run, for example to open a dialog
}

// Run runs an action, after asking its confirmation question if it has a question.
func (e *Env) Run(a Action) {
	if a.Disabled || a.Hidden {
		return
	}
	do := func(ctx context.Context) error {
		if a.Do != nil {
			a.Do()
			return nil
		}
		if a.Run != nil {
			return a.Run(ctx)
		}
		return nil
	}
	if a.Confirm != "" {
		e.Confirm(Confirmation{Title: a.Label, Body: a.Confirm, Tone: a.Tone, Run: do})
		return
	}
	if a.Do != nil {
		a.Do()
		return
	}
	e.Go(a.Label, do)
}

// UseActions makes actions available by their keys while the component is mounted. The bar at the bottom of the program and the
// command list show them. The group is their heading in the list.
func UseActions(c *state.Ctx, group string, actions ...Action) {
	env := Use(c)
	mine := front(c, env)
	commands := make([]component.Command, 0, len(actions))
	for _, a := range actions {
		if a.Hidden || a.Key == "" {
			continue
		}
		commands = append(commands, component.Command{
			Item:   component.Item{Label: a.Label, Icon: a.Icon, Group: group, Disabled: a.Disabled || !mine},
			Keys:   []string{a.Key},
			Global: a.Global,
			Run:    func() { env.Run(a) },
		})
	}
	component.UseCommands(c, commands...)
}

// Buttons shows actions as a row of buttons, which wraps when there is not enough room.
func Buttons(actions ...Action) element.Node {
	shown := make([]Action, 0, len(actions))
	for _, a := range actions {
		if !a.Hidden {
			shown = append(shown, a)
		}
	}
	if len(shown) == 0 {
		return nil
	}
	return buttons(shown)
}

var buttons = component.New(func(c *state.Ctx, actions []Action) element.Node {
	env := Use(c)
	row := make([]element.Node, len(actions))
	for i, a := range actions {
		material := style.Tint
		if a.Primary {
			material = style.Solid
		}
		tip := ""
		if a.Key != "" {
			tip = a.Key
		}
		row[i] = component.Button(component.ButtonProps{
			Props: component.Props{
				Label: a.Label, Tooltip: tip, Disabled: a.Disabled,
				Style: style.Style{Height: 1, Surface: style.Surface{Material: material, Tone: a.Tone}},
				Listeners: event.Listeners{Handlers: event.Handlers{
					OnClick: func(*event.MouseEvent) { env.Run(a) },
				}},
			},
			Icon: a.Icon,
		})
	}
	return component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off}, row...)
})

// clicked returns a click handler that calls fn.
func clicked(fn func()) func(*event.MouseEvent) {
	return func(*event.MouseEvent) { fn() }
}

// Clicked returns a click handler that calls fn, for a button's OnClick.
func Clicked(fn func()) func(*event.MouseEvent) {
	return clicked(fn)
}
