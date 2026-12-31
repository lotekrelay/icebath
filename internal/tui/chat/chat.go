// Package chat is the Chat place: the conversation with the agent, where a person spends nearly all their time.
//
// The conversation is a logbook with one live edge. Finished turns fold to a line, and everything that lives stands between the
// transcript and the message field: what waits for the person, what is queued, what is attached. Nothing there takes the focus. The
// message field is always mounted and is where the focus returns to. Everything about this conversation opens as a panel beside the
// transcript, or in its place in a narrow window, and Esc closes it.
//
// The parts are packages of their own, which package thread introduces.
package chat

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/asks"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/chats"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/compose"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/fleet"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/ground"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/knobs"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/log"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Place returns the Chat place. sound is what voice hears and plays with: speak.Computer() in the program. The zero Sound starts nothing.
func Place(sound speak.Sound) shell.Place {
	return shell.Place{ID: "chat", Title: "Chat", Letter: "c",
		Commands: func(c *state.Ctx, nav shell.Nav) []component.Command {
			return []component.Command{{Label: "New chat", Keys: []string{"alt+c"}, Global: true, Run: func() { nav.Chat("", "") }}, speak.Command(c, nav, sound)}
		},
		Pages: []shell.Page{{
			ID: "chat", Title: "Chat", Aliases: []string{"conversation", "talk", "sessions", "history", "message"},
			Targets: thread.Targets, Areas: areas, Wide: true, Console: true,
			View: func(v shell.Visit) element.Node {
				return thread.Page(v, func() element.Node { return speak.Provide(sound, body()) })
			},
		}},
	}
}

// panels draws each panel.
var panels = map[thread.Panel]func() element.Node{thread.Chats: chats.Chats, thread.Recap: chats.Recap, thread.Queue: compose.Queue,
	thread.Lines: compose.Lines, thread.Agents: fleet.Agents, thread.Goal: fleet.Goal, thread.Context: ground.Context, thread.Usage: ground.Usage,
	thread.History: ground.History, thread.Processes: ground.Processes, thread.Folder: ground.Folder, thread.Settings: knobs.Settings, thread.Defaults: func() element.Node { return defaults() },
	thread.Voice: speak.Voice, thread.Reader: log.Reader}

// inside is the trail of what is in the open panel. The steps of the page are its panels, so what a panel opens as a step of its own, such
// as an item of a list, is a step of the panel, and its item is what the panel shows.
func inside(here ui.Trail, chat thread.Chat) ui.Trail {
	page := here.Open
	here.Item = chat.About
	here.Open = func(key, name string) { page(string(chat.Panel)+" "+key, name) }
	return here
}

// body stacks the parts of the conversation.
var body = component.View(func(c *state.Ctx) element.Node {
	chat, here := state.Use(c, thread.Current), state.Use(c, ui.Here)
	main := element.Node(log.Log())
	if chat.ID == "" && len(chat.Out) == 0 {
		if main = chats.Begin(); chat.First.Due {
			main = steps()
		}
	}
	var panel, where element.Node
	if draw := panels[chat.Panel]; draw != nil {
		below := style.Cells(1) // Between the buttons of the panel and the message field, where there is room.
		if chat.Low {
			below = 0
		}
		panel = component.Col(ui.Filling(component.Props{Key: string(chat.Panel), Label: chat.Panel.Title(), Role: "region",
			Padding: style.Edges{Bottom: below}}), element.Provide(ui.Here, inside(here, chat), draw()))
	}
	if chat.ID == "" {
		where = ground.Where()
	}
	return component.Col(component.Props{Style: ui.Fill},
		component.Row(ui.Filling(component.Props{Key: "middle", Gap: 3, AlignItems: style.Stretch}),
			element.Activity(panel == nil || chat.Wide, component.Col(ui.Filling(component.Props{FlexGrow: 1.4}), main)), panel),
		component.Col(component.Props{Key: "edge", FlexShrink: style.Off}, fleet.Keys(), ground.Keys(), chats.Lost(), asks.Trouble(), asks.Asks(), where, speak.Strip()),
		component.Col(component.Props{Key: "composer", FlexShrink: style.Off}, compose.Composer()),
		component.Col(component.Props{Key: "status", FlexShrink: style.Off}, knobs.Status()))
})
