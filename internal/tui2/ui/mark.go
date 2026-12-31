package ui

import (
	"reflect"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
)

// State says how a thing is doing.
type State uint8

const (
	Plain     State = iota // A fact, which gets no glyph.
	Good                   // It works.
	Attention              // It needs a decision or works in part.
	Failed                 // It does not work.
	Working                // It is busy.
	Off                    // It is off or not set up.
)

// Mark draws the glyph for a state in a column of one cell. A word that says the same always stands beside it.
func Mark(s State) element.Node { return mark(s) }

var mark = component.New(func(c *state.Ctx, s State) element.Node {
	t := state.Use(c, app.Theme)
	if s == Working {
		return component.Spinner(component.SpinnerProps{FG: t.Primary, FlexShrink: style.Off})
	}
	glyph, ink := " ", t.FG
	switch s {
	case Good:
		glyph, ink = "✓", t.Success
	case Attention:
		glyph, ink = "!", t.Warning
	case Failed:
		glyph, ink = "✕", t.Danger
	case Off:
		glyph, ink = "○", t.FGSecondary
	}
	return component.Text(glyph, style.Style{FG: ink, Width: 1, FlexShrink: style.Off})
})

// Status is a mark with the words that say the same.
func Status(s State, words string) element.Node {
	return component.Row(component.Props{Gap: 1, MinWidth: style.Zero, Role: "status", Label: words}, Mark(s), component.Text(words, style.Style{MinWidth: style.Zero})) // A long word breaks inside the row, and is not cut at its edge.
}

// StateOf returns the state that shows a tone.
func StateOf(tone link.Tone) State {
	return map[link.Tone]State{link.Good: Good, link.Note: Plain, link.Warned: Attention, link.Broke: Failed}[tone]
}

// Outcome shows how an action went beside the control that ran it, and nothing while there is nothing to say.
func Outcome[P, S any](d link.Doing[P, S]) element.Node {
	out, over := d.Outcome()
	if !over || out.Text() == "" {
		return nil
	}
	return Status(StateOf(out.Tone), out.Text())
}

// Command is something the person can do, with its key. The same command feeds a button, the key and the help dialog.
type Command struct {
	component.Command
	Busy  bool // It runs now.
	Waits bool // Something else runs. The button stays in reach and does nothing, since one that is turned off cannot take the keyboard back from a question.
}

// Off reports whether the command does nothing right now.
func (k Command) Off() bool { return k.Disabled || k.Busy || k.Waits }

// Do returns a command that runs an action for p. It is busy while the action runs for p, and waits while it runs for something else. Two
// values are the same when == says so. One that == cannot compare, such as a slice, only ever has the command wait.
func Do[P, S any](label, key string, d link.Doing[P, S], p P) Command {
	on, going := d.On()
	busy := going && reflect.TypeFor[P]().Comparable() && any(on) == any(p)
	return Command{Command: component.Command{Item: component.Item{Label: label}, Keys: keys(key), Run: func() { d.Run(p) }}, Busy: busy, Waits: going && !busy}
}

// Can returns a command that runs a function.
func Can(label, key string, run func()) Command {
	return Command{Command: component.Command{Label: label, Keys: keys(key), Run: run}}
}

func keys(key string) []string {
	if key == "" {
		return nil
	}
	return []string{key}
}

// UseCommands registers commands while the component is on screen, so their keys work and the help dialog and the palette list them. They work
// while nothing stands over what the component is in: the page, or a dialog. The key of one that is off does nothing, and goes to no one behind.
func UseCommands(c *state.Ctx, commands ...Command) {
	all := make([]component.Command, len(commands))
	for i, k := range commands {
		all[i] = k.Command
		all[i].Disabled = k.Off()
	}
	useCommands(c, false, all)
}

// Button shows a command as a button labelled with its key. A screen gives solid to one button at most.
func Button(k Command, solid bool) element.Node {
	p := component.ButtonProps{Label: k.Label, Icon: k.Icon, Disabled: k.Disabled, State: style.Busy.If(k.Busy), FlexShrink: style.Off,
		Tooltip: k.Description, OnClick: func(*event.MouseEvent) {
			if k.Run != nil && !k.Waits {
				k.Run()
			}
		}}
	if solid {
		p.Material, p.Tone = style.Solid, style.Primary
	}
	if k.Waits {
		p.Attrs = style.Dim
	}
	var hint element.Node
	if len(k.Keys) > 0 {
		hint = component.Text(event.KeyName(k.Keys[0]), style.Style{Attrs: style.Dim, TextWrap: style.WrapNone})
	}
	return component.Button(p, hint)
}

// Buttons shows commands in a row that wraps, the first one solid when solid is set. Rows that wrap stand one under the other with no
// blank row between, so many commands stay one block.
func Buttons(solid bool, commands ...Command) element.Node {
	if len(commands) == 0 {
		return nil
	}
	return component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off},
		element.Each(commands, func(k Command) string { return k.Label }, func(i int, k Command) element.Node { return Button(k, solid && i == 0) }))
}
