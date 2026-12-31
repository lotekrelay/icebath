package chats

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type actionsProps struct {
	button   ui.Command
	commands []ui.Command
	open     state.Binding[bool]
}

// actions is the menu of everything the list can do, with the key of each. The keys work in it too.
var actions = component.New(func(c *state.Ctx, p actionsProps) element.Node {
	run := func(k ui.Command) {
		p.open.Set(false)
		if k.Run != nil {
			k.Run()
		}
	}
	menu := component.ListProps[ui.Command]{Label: "Actions", AutoFocus: true, Items: p.commands, MaxHeight: 20,
		ItemKey: func(k ui.Command) string { return k.Label }, ItemText: func(k ui.Command) string { return k.Label },
		Selected:   state.Default(p.commands[0].Label),
		OnActivate: func(e component.Entry[ui.Command]) { run(e.Item) },
		OnKeyDown: func(ev *event.KeyEvent) {
			for _, k := range p.commands {
				if len(k.Keys) > 0 && ev.Matches(k.Keys[0]) {
					ev.PreventDefault()
					ev.StopPropagation()
					run(k)
					return
				}
			}
		},
		Render: func(e component.Entry[ui.Command]) element.Node {
			key := "enter"
			if len(e.Item.Keys) > 0 {
				key = e.Item.Keys[0]
			}
			return component.Row(component.Props{Gap: 2, FlexGrow: 1}, component.Text(e.Item.Label, ui.Line, ui.Fill), ui.Quiet(event.KeyName(key), style.Style{FlexShrink: style.Off}))
		}}
	return ui.Popover(component.PopoverProps{Label: "Actions", Open: p.open, Side: style.Top, Width: 40, Content: component.List(menu)}, ui.Button(p.button, false))
})

type overlayProps struct {
	over
	leave  func()
	change func() // Reads the list again.
}

// overlay is the dialog that is open over the list.
var overlay = component.New(func(c *state.Ctx, p overlayProps) element.Node {
	var title string
	var body element.Node
	switch p.what {
	case "export":
		title, body = "Export "+named(p.session), export(exportProps{p.session, p.leave, p.change})
	case "import":
		title, body = "Import an export", bring(bringProps{p.leave, p.change})
	case "adopt":
		title, body = "Take over a conversation", adopt(adoptProps{p.leave})
	case "idle":
		title, body = "Archive idle conversations", idle(idleProps{p.leave, p.change})
	default:
		return nil
	}
	return ui.Dialog(component.DialogProps{Key: p.what, Title: title, Width: style.Clamp(40, style.Full-4, 96), MaxHeight: style.Full - 2,
		Open: state.Bind(true, func(bool) { p.leave() })}, body)
})
