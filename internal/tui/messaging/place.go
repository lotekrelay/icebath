// Package messaging is the Messaging place: the chat apps the agent is reached through, the rooms it sits in, the people who may talk to
// it, its bots, and the other icebaths it is paired with. Each page has a file of its own.
package messaging

import (
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// Place returns the Messaging place with its pages in the order of the rail.
func Place() shell.Place {
	return shell.Place{ID: "messaging", Title: "Messaging", Letter: "g", Pages: []shell.Page{
		{
			ID: "chat-apps", Title: "Chat apps", Aliases: []string{"messengers", "gateway", "channels", "platforms", "send a message"},
			Targets: []string{"chatapps"}, Areas: []string{"gateway"}, Count: needing,
			View: func(v shell.Visit) element.Node { return chatApps(v) },
		},
		{
			ID: "rooms", Title: "Rooms", Aliases: []string{"group discussion", "team", "chats", "mute", "home chat"},
			Areas: []string{"rooms"}, Count: waitingRooms,
			View: func(v shell.Visit) element.Node { return roomsPage(v) },
		},
		{
			ID: "people", Title: "People", Aliases: []string{"access", "allowlist", "pairing codes", "blocked"},
			Targets: []string{"pairing", "connector"}, Areas: []string{"gateway.access"}, Count: asking,
			View: func(v shell.Visit) element.Node { return people(v) },
		},
		{
			ID: "bots", Title: "Bots", Aliases: []string{"teammates", "agents"}, Areas: []string{"bots"},
			View: func(v shell.Visit) element.Node { return bots(v) },
		},
		{
			ID: "peers", Title: "Other icebaths", Aliases: []string{"peers", "pair", "remote agents"}, Areas: []string{"peers"},
			View: func(v shell.Visit) element.Node { return peers(v) },
		},
	}}
}
