package web

import (
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
)

// msgApp reads how a chat app stands on the server.
func msgApp(r *rig, name string) *gatewayv1.App {
	r.t.Helper()
	for _, app := range ask(r, gatewayv1connect.NewGatewayServiceClient(r.Conn).List, &gatewayv1.ListRequest{}).GetApps() {
		if app.GetName() == name {
			return app
		}
	}
	return nil
}

// msgConfirms waits for a question with a text in it and says yes.
func (r *rig) msgConfirms(text string) {
	r.t.Helper()
	r.Until("the question "+text, inDialog+`?.innerText.includes(`+quoted(text)+`)`)
	r.Until("the focus in it", inDialog+`.contains(document.activeElement)`)
	// A question about something that cannot be taken back has the focus on the harmless answer.
	if r.Focused() == "Cancel" {
		r.Press("Shift+Tab")
	}
	r.Press("Enter")
	r.Until("the question to go", `!`+inDialog)
}

// msgTabTo opens a tab of the part of the page the focus is before.
func (r *rig) msgTabTo(list, name string) {
	r.t.Helper()
	at := `document.querySelector('.page:not([hidden]) [role=tablist][aria-label=` + quoted(list) + `] [role=tab][aria-selected=true]')`
	r.Until("the tabs of "+list, at)
	var now string
	r.Eval(at+`.innerText.replace(/\d+$/, '').trim()`, &now)
	r.msgReachTab(list)
	for range 8 {
		if strings.HasPrefix(r.Focused(), name) {
			break
		}
		r.Press("ArrowRight")
		if strings.HasPrefix(r.Focused(), name) {
			break
		}
	}
	if !strings.HasPrefix(r.Focused(), name) {
		r.Press("Home")
		for range 8 {
			if strings.HasPrefix(r.Focused(), name) {
				break
			}
			r.Press("ArrowRight")
		}
	}
	r.Press("Enter")
	r.Until("the tab "+name, at+`.innerText.startsWith(`+quoted(name)+`)`)
}

// msgReachTab presses Tab until the focus is in a list of tabs.
func (r *rig) msgReachTab(list string) {
	r.t.Helper()
	for range 200 {
		var in bool
		r.Eval(`document.activeElement?.closest('[role=tablist]')?.getAttribute('aria-label') === `+quoted(list), &in)
		if in {
			return
		}
		r.Press("Tab")
	}
	r.t.Fatalf("The Tab key never reached the tabs %q.", list)
}

const msgDetail = `document.querySelector('.page:not([hidden]) .split > .d')`

// TestMessagingChatApp sets a chat app up from nothing with the keyboard: a value the server refuses, the ones it takes, the connection it then
// makes to a stand-in on loopback, a test message that arrives, silence for a chat, and turning the app off.
func TestMessagingChatApp(t *testing.T) {
	n := msgIRC(t)
	r := open(t, options{Path: "chat-apps/irc"})
	r.Until("the app", msgDetail+`?.querySelector('h2')?.innerText === 'IRC' && `+msgDetail+`.querySelector('.stepped input')`)
	r.Press("Escape")
	r.Until("the arrival to go", `!document.querySelector('.arrive .hand')`)
	if state := msgApp(r, "irc").GetState(); state != gatewayv1.State_STATE_OFF {
		t.Fatalf("The app begins as %v.", state)
	}
	// What the app lacks stands there in the words of the server.
	r.See("IRC needs Server and Nick filled in")
	r.Reach("Server")
	r.Type(n.Host)
	r.Reach("Nick")
	r.Type("icebot")
	r.Reach("Channels")
	r.Type("#lobby")
	r.Reach("Port")
	r.Clear()
	r.Type("99999")
	r.Press("Enter")
	r.Until("the refusal at its field", `document.activeElement.labels?.[0]?.innerText === 'Port' && document.activeElement.getAttribute('aria-invalid') === 'true' && document.activeElement.closest('.f').querySelector('.e').innerText.length > 10`)
	r.Until("everything that was typed", `[...`+msgDetail+`.querySelectorAll('.stepped input')].map(i => i.value).join(' ').includes('`+n.Host+` icebot 99999')`)
	r.Shot("app-refused")
	if got := value(r, "gateway.irc.server"); got != "" && got != `""` && got != "''" {
		t.Fatalf("A form with a refused value saved the server as %s.", got)
	}
	r.Clear()
	r.Type(n.Port)
	r.Reach("Encrypted")
	r.Press("Space")
	r.Until("the switch", `document.activeElement.getAttribute('aria-checked') === 'false'`)
	r.Reach("NickServ")
	r.Type("swordfish77")
	r.Press("Enter")
	// An unencrypted connection needs a yes, in the words of the server.
	r.msgConfirms("Messages and passwords then travel unencrypted.")
	r.Eventually("the port", func() bool { return value(r, "gateway.irc.port") == n.Port })
	r.Until("the saved form", `[...`+msgDetail+`.querySelectorAll('input[type=password]')].every(i => i.value === '' && i.placeholder.startsWith('Set'))`)
	// The secret is on the server and nowhere in the browser, now and after the page is loaded again.
	raw := ask(r, configv1connect.NewConfigServiceClient(r.Conn).Value, &configv1.ValueRequest{Key: "gateway.irc.nickserv_password", Raw: true}).GetJson()
	if !strings.Contains(raw, "swordfish77") {
		t.Fatalf("The server keeps %q.", raw)
	}
	hidden := func(when string) {
		t.Helper()
		var leaked bool
		r.Eval(`/swordfish77/.test(document.documentElement.outerHTML + [...document.querySelectorAll('input,textarea')].map(i => i.value).join(' ') + JSON.stringify({ ...localStorage, ...sessionStorage }))`, &leaked)
		if leaked {
			t.Errorf("The browser holds the secret %s.", when)
		}
	}
	hidden("after it was saved")
	if msgApp(r, "irc").GetState() == gatewayv1.State_STATE_OFF {
		r.Reach("Turn on IRC")
		r.Press("Enter")
		r.msgConfirms("Turn on IRC?")
	}
	r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
	r.Until("the new state in the server's word", msgDetail+`.querySelector('.dh .st').innerText === `+quoted(msgApp(r, "irc").GetStanding()))
	r.Shot("app-connected")
	r.Eval("location.reload()", nil)
	r.Until("the page again", msgDetail+`?.querySelector('h2')?.innerText === 'IRC'`)
	hidden("after the page was loaded again")

	// A test message arrives, and the answer says where it went.
	r.msgTabTo("About IRC", "Send")
	r.Allow("503")
	r.Reach("To")
	r.Press("End")
	r.Until("another chat", `document.activeElement.value === 'other'`)
	r.Reach("Chat")
	r.Type("#nowhere")
	r.Reach("Message")
	r.Type("Lost")
	r.Reach("Send it")
	r.Press("Enter")
	r.Until("the refusal, with the message kept", msgDetail+`.querySelector('.outcome.bad')?.innerText.includes('#nowhere') && `+msgDetail+`.querySelector('textarea').value === 'Lost'`)
	r.ReachBack("Chat")
	r.Clear()
	r.Type("alice")
	r.Reach("Message")
	r.Clear()
	r.Type("Hello from the browser")
	r.Reach("Send it")
	r.Press("Enter")
	r.Eventually("the message in the app", func() bool {
		return slices.ContainsFunc(n.Said(), func(line string) bool {
			return strings.HasPrefix(line, "alice ") && strings.Contains(line, "Hello from the browser")
		})
	})
	r.See("It is sent to irc:alice")
	r.Shot("app-sent")

	// Turning it off asks first, and the server has it off with its settings kept.
	r.Reach("IRC is on")
	r.Press("Space")
	r.msgConfirms("Turn off IRC?")
	r.Eventually("the app off", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_OFF })
	if got := value(r, "gateway.irc.port"); got != n.Port {
		t.Fatalf("Turning the app off lost its port: %s", got)
	}

	// Removing it takes everything that was filled in, the secret too.
	r.Reach("More for IRC")
	r.Press("Enter")
	r.Until("the menu", `document.activeElement.innerText === 'Remove it from this profile'`)
	r.Press("Enter")
	r.msgConfirms("Remove IRC from this profile?")
	r.Eventually("nothing of the app", func() bool {
		client := configv1connect.NewConfigServiceClient(r.Conn)
		return value(r, "gateway.irc.port") != n.Port && !strings.Contains(ask(r, client.Value, &configv1.ValueRequest{Key: "gateway.irc.nickserv_password", Raw: true}).GetJson(), "swordfish77") &&
			msgApp(r, "irc").GetState() == gatewayv1.State_STATE_OFF
	})
}

// TestMessagingChatAppFails has an app point at an address where nothing listens: the page says why in the words of the server, and stops and goes on
// trying as it is told.
func TestMessagingChatAppFails(t *testing.T) {
	r := open(t, options{Path: "chat-apps/irc", Prepare: func(r *rig) { (&msgNetwork{Host: "127.0.0.1", Port: "1"}).connect(r) }})
	r.Within(4*patience, "the failure", msgDetail+`?.querySelector('.dh .st.fail')`)
	r.Press("Escape")
	r.Eventually("a failed app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_FAILED })
	r.Until("why, in the server's words", `document.body.innerText.includes(`+quoted("Unable to connect to IRC server at 127.0.0.1:1")+`)`)
	r.Shot("app-failed")
	r.Reach("Stop trying")
	r.Press("Enter")
	r.Eventually("no more tries", func() bool { return msgApp(r, "irc").GetPaused() })
	r.Reach("Try again by itself")
	r.Press("Enter")
	r.Eventually("tries again", func() bool { return !msgApp(r, "irc").GetPaused() })
	// The number beside the place says that an app needs the person.
	r.Until("the number beside the place", `[...document.querySelectorAll('.places a')].find(a => a.innerText.startsWith('Messaging')).querySelector('b')?.innerText === '1'`)
}

// TestMessagingBotToken makes the bot of a chat app the way the server describes it, and gives its token, which is never shown again.
func TestMessagingBotToken(t *testing.T) {
	r := open(t, options{Path: "bots?view=apps"})
	r.Until("the apps with a bot", `document.querySelector('.page:not([hidden]) table[aria-label="Bots in chat apps"] tbody tr[data-row]')`)
	r.Press("Escape")
	r.Shot("bots-in-apps")
	r.Reach("Telegram: set up its bot")
	r.Press("Enter")
	r.Until("the steps of the server", `location.pathname === '/webapp/chat-apps/telegram' && `+msgDetail+`.querySelectorAll('.do li').length > 1`)
	r.Shot("app-steps")
	r.Reach("Token")
	r.Type("123456:not-a-real-token-of-telegram")
	r.Press("Enter")
	r.Eventually("the token", func() bool {
		return strings.Contains(ask(r, configv1connect.NewConfigServiceClient(r.Conn).Value, &configv1.ValueRequest{Key: "gateway.telegram.token", Raw: true}).GetJson(), "not-a-real-token")
	})
	r.Until("the empty field", `document.activeElement.type !== 'password' || document.activeElement.value === ''`)
	r.Eval("location.reload()", nil)
	r.Until("the page again", msgDetail+`?.querySelector('.stepped input[type=password]')`)
	var leaked bool
	r.Eval(`/not-a-real-token/.test(document.documentElement.outerHTML + [...document.querySelectorAll('input')].map(i => i.value).join(' ') + JSON.stringify({ ...localStorage, ...sessionStorage }))`, &leaked)
	if leaked {
		t.Fatal("The page shows the token again.")
	}
}

// TestMessagingChats works on a chat of an app: it becomes the home chat, falls silent and speaks again, and takes over a conversation.
func TestMessagingChats(t *testing.T) {
	m, n := newModel(t), msgIRC(t)
	r := open(t, options{Path: "chat-apps/irc?tab=chats", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		n.connect(r)
		msgSet(r, "gateway.irc.allow_from", "[alice]")
	}})
	r.Allow("400", "412")
	client := gatewayv1connect.NewGatewayServiceClient(r.Conn)
	r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
	n.Write("alice", "Hello agent")
	chat := func() *gatewayv1.Chat {
		for _, c := range ask(r, client.Chats, &gatewayv1.ChatsRequest{App: "irc"}).GetChats() {
			if c.GetAddress() == "alice" {
				return c
			}
		}
		return nil
	}
	r.Eventually("the chat", func() bool { return chat() != nil })
	r.Within(3*patience, "it on the page", msgDetail+`?.querySelector('table[aria-label="Chats of IRC"]')?.innerText.includes('alice')`)
	r.Press("Escape")
	r.Reach("Make home")
	r.Press("Enter")
	r.Eventually("a home chat", func() bool { return chat().GetHome() })
	r.See("home chat")
	r.Reach("Mute alice")
	r.Press("Enter")
	r.Until("how long", `document.activeElement.innerText === 'For an hour'`)
	r.Shot("app-mute")
	r.Press("Enter")
	r.Eventually("a silent chat", func() bool { return chat().GetMuted() && chat().GetMutedUntil() != nil })
	r.Reach("Unmute alice")
	r.Press("Enter")
	r.Eventually("a chat that answers", func() bool { return !chat().GetMuted() })

	// A conversation of this icebath goes on there.
	session := begin(r, "Plan the garden")
	r.Eval("location.reload()", nil)
	r.Until("the conversation to pick", `[...(`+msgDetail+`?.querySelectorAll('select option') ?? [])].some(o => o.value === `+quoted(session)+`)`)
	r.Reach("Conversation")
	r.Eval(`(() => { const s = document.activeElement; s.value = `+quoted(session)+`; s.dispatchEvent(new Event('change')) })()`, nil)
	// The server moves no conversation whose reply still runs, and says to try again.
	r.Reach("Move it there")
	r.Press("Enter")
	for end := time.Now().Add(4 * patience); !r.Shows("goes on there") && time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		if r.Has(".page:not([hidden]) form .outcome.bad") {
			r.Press("Enter")
		}
	}
	r.See("goes on there")
	if state := ask(r, client.HandoffState, &gatewayv1.HandoffStateRequest{Session: session}); state.GetState() != gatewayv1.HandoffStatus_HANDOFF_STATUS_COMPLETED {
		t.Fatalf("The server has the move as %v.", state)
	}
	r.Shot("app-chats")

	// A reaction goes to the message of the person that is named.
	r.msgTabTo("About IRC", "Send")
	r.Reach("React to a message there")
	r.Press("Enter")
	r.Reach("Message ID")
	r.Type("m1")
	r.Reach("React")
	r.Press("Enter")
	r.Eventually("the reaction in the app", func() bool {
		return slices.ContainsFunc(n.Said(), func(line string) bool { return strings.Contains(line, "react") && strings.Contains(line, "=m1") })
	})
	r.See("The reaction is there.")
}
