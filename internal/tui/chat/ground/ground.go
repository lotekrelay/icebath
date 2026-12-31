// Package ground shows what a conversation stands on: its context, usage, history, checkpoints, processes and folder.
//
// Each panel is one view, and what opens inside a panel is a step of the window's history, so Esc comes back from it. The argument of the
// panel says what is open: a message of [History] ("at:12"), a checkpoint ("checkpoint:1a2b"), a file of [Folder] ("file:/path").
package ground

import (
	"crypto/rand"
	"strings"

	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Context is the panel of what fills the context window, or of the size of a new conversation's prompt.
func Context() element.Node { return contextView() }

// Usage is the panel of tokens and cost.
func Usage() element.Node { return usageView() }

// History is the panel of the messages to go back to, and of the checkpoints.
func History() element.Node { return historyView() }

// Processes is the panel of the background processes.
func Processes() element.Node { return processesView() }

// Folder is the panel of the working folder, its files and its worktrees.
func Folder() element.Node { return folderView() }

// Where is the line that says where a new conversation starts, with a control for each part.
func Where() element.Node { return whereView() }

// Keys registers the keys of the panels that work while the person writes. It draws nothing.
func Keys() element.Node { return keysView() }

var keysView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	open := ui.Can("History", "alt+h", func() {
		if chat.Panel == thread.History {
			chat.Hide()
		} else {
			chat.Show(thread.History, "")
		}
	})
	open.Global = true
	ui.UseCommands(c, open)
	return nil
})

// request returns a new request ID, which makes a repeated call harmless.
func request() string { return rand.Text() }

// useFresh is a hook that reads data again when a value in keys changes, and keeps what shows until then.
func useFresh[T any](c *state.Ctx, data link.Data[T], keys ...any) link.Data[T] {
	first := state.UseRef(c, true)
	state.UseEffect(c, func() state.Cleanup {
		if !first.Current {
			data.Reload()
		}
		first.Current = false
		return nil
	}, state.On(keys...))
	return data
}

// useReturn is a hook that gives the focus back to a list when what was open over it closes.
func useReturn(c *state.Ctx, list *state.RefObject[component.ListHandle]) {
	covered := state.UseRef(c, false)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if covered.Current {
			list.Current.Focus()
		}
		return func() { covered.Current = true }
	}, state.OnMount)
}

// scope names the files the conversation works on: those of its session, or of the folder a new one starts in.
func scope(chat thread.Chat) *workspacev1.Scope {
	if chat.ID != "" {
		return &workspacev1.Scope{Profile: chat.Profile, SessionId: chat.ID}
	}
	return &workspacev1.Scope{Profile: chat.Profile, Folder: chat.Start.Get().Directory}
}

// sheet scrolls facts that are taller than the panel, and takes the focus as the person comes, so the arrows scroll it.
func sheet(label string, body ...element.Node) element.Node {
	return sheetView(sheetProps{label, body})
}

// note is what a panel says when it has nothing else to show. It takes the keyboard like a sheet, so the person is never on nothing.
func note(label, text string) element.Node { return sheet(label, ui.Quiet(text, ui.Prose)) }

type sheetProps struct {
	label string
	body  []element.Node
}

var sheetView = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	host := state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return host.Current })
	return component.ScrollView(component.ScrollViewProps{Label: p.label, Ref: host, Focusable: true, Style: ui.Fill}, element.Provide(sheetHost, host,
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off, Padding: style.Edges{Right: 1}}, p.body...)))
})

// sheetHost provides the sheet to what is in it.
var sheetHost = state.NewContext(&state.RefObject[*element.Host]{})

// facts wraps what a read brought into a sheet. When the button to try again goes away for it, the keyboard goes on to the sheet.
func facts(body ...element.Node) element.Node { return factsView(body) }

var factsView = component.New(func(c *state.Ctx, body []element.Node) element.Node {
	sheet := state.Use(c, sheetHost)
	ui.UseArrival(c, func() ui.Target { return sheet.Current })
	return element.Fragment(body...)
})

// group is a heading with what belongs to it right under it.
func group(title string, body ...element.Node) element.Node {
	return component.Col(component.Props{Key: title, FlexShrink: style.Off, MinWidth: style.Zero}, append([]element.Node{ui.Heading(title, ui.Line)}, body...)...)
}

// foot is the row of what can be done, under what it is done with. It wraps without a gap, since a panel is narrow.
func foot(commands ...ui.Command) element.Node {
	return component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off},
		element.Each(commands, func(k ui.Command) string { return k.Label }, func(_ int, k ui.Command) element.Node { return ui.Button(k, false) }))
}

// short is the height of a list of n items over what it is a list of: as high as it has to be, and lower where there is little room.
func short(n int) style.Style {
	return style.Style{Height: style.Cells(min(n, 8)), FlexShrink: style.Off, When: style.When{style.MaxHeight(20): {Height: style.Cells(min(n, 3))}}}
}

// oneLine puts text on one line.
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// tilde shortens a path under the home folder.
func tilde(path, home string) string {
	if home = strings.TrimRight(home, `/\`); home == "" {
		return path
	}
	if rest, under := strings.CutPrefix(path, home); under && (rest == "" || strings.ContainsAny(rest[:1], `/\`)) {
		return "~" + rest
	}
	return path
}

// brief keeps the end of a long path, which tells folders apart.
func brief(path string) string {
	const most = 36
	if len(path) <= most {
		return path
	}
	if up := parent(path); up != path {
		return ".../" + base(up) + "/" + base(path)
	}
	return path
}

// base returns the last part of a path of any system.
func base(path string) string {
	path = strings.TrimRight(path, `/\`)
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

// parent returns the folder that holds a path of any system, and the path itself at the top.
func parent(path string) string {
	trimmed := strings.TrimRight(path, `/\`)
	at := strings.LastIndexAny(trimmed, `/\`)
	switch {
	case at < 0:
		return path
	case at == 0 || trimmed[at-1] == ':':
		return trimmed[:at+1]
	}
	return trimmed[:at]
}

// onEsc returns what runs do for Esc before the window does, so an editor closes and not the panel.
func onEsc(do func()) event.Handlers {
	return event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
		if ev.Matches("esc") && !ev.DefaultPrevented() {
			ev.PreventDefault()
			ev.StopPropagation()
			do()
		}
	}}
}

// click returns what a button does for a mouse or a key.
func click(do func()) func(*event.MouseEvent) { return func(*event.MouseEvent) { do() } }
