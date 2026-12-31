package web

import (
	"net/url"
	"strings"
	"testing"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// message is the message field of the active conversation.
const message = `document.querySelector('.page:not([hidden]) .pane.active textarea[aria-label=Message]')`

// talk opens the conversation page on a new conversation, with m as the model of the server. A nil model leaves the server without one.
func talk(t *testing.T, m *model, o options) *rig {
	t.Helper()
	prepare := o.Prepare
	o.Prepare = func(r *rig) {
		if m != nil {
			m.Connect(t, r.Conn)
		}
		if prepare != nil {
			prepare(r)
		}
	}
	if o.Launch == nil {
		o.Launch = url.Values{"to": {"chat"}}
	}
	r := open(t, o)
	r.Until("the message field with the focus", `document.activeElement === `+message)
	r.Press("Escape") // Closes the arrival panel.
	return r
}

// Say types a message and sends it.
func (r *rig) Say(text string) {
	r.t.Helper()
	r.Until("the message field with the focus", `document.activeElement === `+message)
	r.Type(text)
	r.Press("Enter")
	r.Until("the empty message field", message+`.value === ''`)
}

// Session is the conversation the page shows.
func (r *rig) Session() string {
	r.t.Helper()
	r.Until("a conversation in the address", `/^\/webapp\/chat\/.+/.test(location.pathname)`)
	var path string
	r.Eval("location.pathname", &path)
	return strings.TrimPrefix(path, "/webapp/chat/")
}

// Idle waits until the server runs no reply in the conversation.
func (r *rig) Idle(session string) {
	r.t.Helper()
	r.Eventually("the end of the reply", func() bool {
		for _, s := range ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions() {
			if s.GetSessionId() == session && s.GetBusy() {
				return false
			}
		}
		return true
	})
}

// Stored returns the messages the server has of the conversation, as a person sees them.
func (r *rig) Stored(session string) []*sessionsv1.Message {
	r.t.Helper()
	return ask(r, r.sessions().Page, &sessionsv1.PageRequest{Id: session, View: "display"}).GetMessages()
}

func (r *rig) agent() agentv1connect.AgentServiceClient {
	return agentv1connect.NewAgentServiceClient(r.Conn)
}

func (r *rig) sessions() sessionsv1connect.SessionServiceClient {
	return sessionsv1connect.NewSessionServiceClient(r.Conn)
}

// all is the text of every message the server has of a conversation.
func (r *rig) all(session string) string {
	var b strings.Builder
	for _, stored := range r.Stored(session) {
		b.WriteString(stored.GetText() + "\n")
	}
	return b.String()
}

// busy reports whether a reply runs in the conversation.
func (r *rig) busy(session string) bool {
	for _, s := range ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions() {
		if s.GetSessionId() == session {
			return s.GetBusy()
		}
	}
	return false
}
