package web

import (
	"net/url"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// composeStands is how a window stands in a conversation, as AgentService.Live tells it.
type composeStands struct {
	Mine, Shared bool
	Holder       string
	Bar          string
}

// composeTerminalStands asks the server as the terminal.
func (r *rig) composeTerminalStands(session string) (s composeStands) {
	r.t.Helper()
	for _, live := range ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions() {
		if live.GetSessionId() == session {
			return composeStands{live.GetMine(), live.GetShared(), live.GetHolder(), live.GetWriteBar().String()}
		}
	}
	return s
}

// composeBrowserStands asks the server as the browser's window.
func (r *rig) composeBrowserStands(session string) (s composeStands) {
	r.t.Helper()
	r.Eval(`(async () => { const { send } = await import('/webapp/js/link/call.js'), { AgentService } = await import('/webapp/js/gen/plugins_agent.js');
  const live = (await send(AgentService.Live({}))).sessions.find(s => s.sessionId === `+quoted(session)+`); return { Mine: !!live?.mine, Shared: !!live?.shared, Holder: live?.holder ?? '', Bar: live?.writeBar ?? '' } })()`, &s)
	return s
}

// composeDoor signs the browser in with the server's password.
func (r *rig) composeDoor() {
	r.t.Helper()
	r.Until("the password field with the focus", `document.activeElement.id === 'door-password'`)
	r.Type(password(r))
	r.Press("Enter")
	r.Until("the focus in the message field", `document.activeElement === `+message)
}

// TestChatComposeWhoWritesFirst opens a conversation nobody holds. The browser gets it, and the terminal that comes later is refused.
func TestChatComposeWhoWritesFirst(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Door: true, Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.composeDoor()
	session := ask(r, r.sessions().Create, &sessionsv1.CreateRequest{Directory: scratch(t), Title: "Nobody holds this"}).GetSession().GetId()
	r.Visit("chat/" + session)
	r.Until("the field", `location.pathname.endsWith(`+quoted(session)+`) && document.activeElement === `+message)
	r.Say("Mine from the start")
	r.Eventually("the message", func() bool { return composeAsked(m, "Mine from the start") })
	here, there := r.composeBrowserStands(session), r.composeTerminalStands(session)
	if !here.Mine || here.Shared || here.Holder == "" {
		t.Errorf("The browser stands as %+v in the conversation it opened first.", here)
	}
	if there.Mine || there.Shared || there.Holder != here.Holder || there.Bar != "WRITE_BAR_HELD" {
		t.Errorf("The terminal stands as %+v in the browser's conversation.", there)
	}
	_, err := r.agent().Send(t.Context(), &agentv1.SendRequest{SessionId: session, Text: "Too late"})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("The terminal's message got %v, not a refusal.", err)
	}
	if strings.Contains(r.text(), "Too late") {
		t.Error("The refused message shows.")
	}
}

// TestChatComposeWhoWritesBeside writes from a browser of a launch link beside the terminal that holds the conversation.
func TestChatComposeWhoWritesBeside(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Launch: url.Values{"to": {"chat"}}, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	watch(r, session)
	r.Press("Escape")
	r.Visit("chat/" + session)
	r.Until("the field", `location.pathname.endsWith(`+quoted(session)+`) && document.activeElement === `+message)
	r.See("Understood.")
	r.Idle(session)
	r.Say("Written beside it")
	r.Eventually("the message", func() bool { return composeAsked(m, "Written beside it") })
	here, there := r.composeBrowserStands(session), r.composeTerminalStands(session)
	if !here.Mine || !here.Shared {
		t.Errorf("The browser stands as %+v beside its terminal.", here)
	}
	if !there.Mine || there.Shared || there.Holder != here.Holder {
		t.Errorf("The terminal stands as %+v in its own conversation.", there)
	}
	r.Idle(session)
	ask(r, r.agent().Send, &agentv1.SendRequest{SessionId: session, Text: "And from the terminal"})
	r.See("And from the terminal")
}

// TestChatComposeWhoWritesRefused opens the terminal's conversation from a browser that signed in with the password.
func TestChatComposeWhoWritesRefused(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	watch(r, session)
	r.composeDoor()
	r.Visit("chat/" + session)
	r.See("A terminal holds this conversation.")
	r.See("Understood.")
	r.Until("no field", "!"+message)
	here, there := r.composeBrowserStands(session), r.composeTerminalStands(session)
	if here.Mine || here.Shared || here.Holder != there.Holder || !there.Mine || here.Bar != "WRITE_BAR_HELD" || there.Bar != "WRITE_BAR_UNSPECIFIED" {
		t.Errorf("The browser stands as %+v and the terminal as %+v.", here, there)
	}
	r.ReachBack("Clone it and go on here")
	r.Press("Enter")
	r.Until("the clone", `location.pathname !== '/webapp/chat/`+session+`' && document.activeElement === `+message)
	clone := r.Session()
	r.Eventually("the clone held by the browser", func() bool { s := r.composeBrowserStands(clone); return s.Mine && !s.Shared && s.Holder != "" })
}

// TestChatComposeNobodys opens a conversation of a scheduled job. No window holds it and none may write in it, and the page says whose it is.
func TestChatComposeNobodys(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	cron := cronv1connect.NewCronServiceClient(r.Conn)
	job := ask(r, cron.Save, &cronv1.SaveRequest{Changes: &cronv1.Changes{Name: new("digest"), Prompt: new("Write the morning digest."), Schedule: new("every 24h")}}).GetJob()
	ask(r, cron.Run, &cronv1.RunRequest{Id: job.GetId(), Wait: true})
	var session, title string
	r.Eventually("the conversation of the job", func() bool {
		for _, s := range ask(r, r.sessions().List, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Source: "cron", Tree: true}}).GetSessions() {
			session, title = s.GetId(), s.GetSourceTitle()
		}
		return session != ""
	})
	r.Visit("chat/" + session)
	r.See("This conversation belongs to: " + title + ".")
	r.See("Understood.")
	r.Until("no field", "!"+message)
	if r.Shows("free once") || r.Shows("Another window") || r.Shows("lost its connection") {
		t.Error("The page says that a window holds it, or that it will be free.")
	}
	r.Shot("nobodys")
	if here := r.composeBrowserStands(session); here.Mine || here.Holder != "" {
		t.Errorf("The browser stands as %+v in a conversation of a schedule.", here)
	}
	r.Reach("Clone it and go on here")
	r.Press("Enter")
	r.Until("the clone", `location.pathname !== '/webapp/chat/`+session+`' && document.activeElement === `+message)
	r.Say("Mine now")
	r.Eventually("the message in the clone", func() bool { return composeAsked(m, "Mine now") })
}
