package web

import (
	"net/url"
	"testing"
)

// TestEveryConversationIsWatchedForConnections holds the window to what the server counts: it asks the person about a connection only while somebody
// watches with the ID of the conversation, whatever page shows.
func TestEveryConversationIsWatchedForConnections(t *testing.T) {
	m := newModel(t)
	m.On("clean up", say{Tool: "terminal", Args: map[string]any{"command": "rm -rf ./captures"}}, say{Text: "Done."})
	session := ""
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"board"}}, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Please say hello.")
	}})
	r.Press("Escape")
	// The calls that are open on the window's connection, by what they were opened with.
	r.Eval(`(() => {
		const real = WebSocket.prototype.send
		window.calls = new Map()
		WebSocket.prototype.send = function (text) {
			const m = JSON.parse(text)
			if (m.open?.endsWith('McpService/Watch')) calls.set(m.id, '')
			if (m.send && calls.has(m.id)) calls.set(m.id, m.send.session ?? '')
			if (m.cancel) calls.delete(m.id)
			return real.call(this, text)
		}
	})()`, nil)
	const watched = `[...window.calls.values()]`
	r.Visit("chat/" + session)
	r.Until("a watch with the ID of the conversation", watched+`.includes('`+session+`')`)
	r.Visit("board")
	r.See("The board is here.")
	r.Eval(`new Promise(r => setTimeout(r, 4000))`, nil)
	r.Until("the watch while another page shows", watched+`.includes('`+session+`')`)

	// A conversation of this window in which the agent works, while the page has gone on to a new one.
	r.Visit("chat")
	r.Until("the message field", `document.activeElement === `+field)
	r.Type("Please clean up.")
	r.Press("Enter")
	r.Until("the new conversation", `/\/chat\/.+/.test(location.pathname) && !location.pathname.endsWith('`+session+`')`)
	var mine string
	r.Eval(`location.pathname.split('/').pop()`, &mine)
	r.raised()
	r.Visit("chat")
	r.Eval(`new Promise(r => setTimeout(r, 4000))`, nil)
	r.Until("the watch of the one the agent works in", watched+`.includes('`+mine+`')`)
}
