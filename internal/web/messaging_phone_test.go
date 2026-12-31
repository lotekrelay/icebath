package web

import (
	"slices"
	"strings"
	"testing"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
)

// msgTap touches the middle of an element the way a finger does.
func (r *rig) msgTap(what, element string) {
	r.t.Helper()
	r.Until(what, `(e => e?.checkVisibility())(`+element+`)`)
	var at struct{ X, Y float64 }
	r.Eval(`(() => { const e = `+element+`; e.scrollIntoView({ block: 'center', inline: 'center' }); const b = e.getBoundingClientRect(); return { X: b.x + b.width / 2, Y: b.y + b.height / 2 } })()`, &at)
	r.must(r.b.call(r.session, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true}, nil))
	r.must(r.b.call(r.session, "Input.dispatchTouchEvent", map[string]any{"type": "touchStart", "touchPoints": []map[string]any{{"x": at.X, "y": at.Y}}}, nil))
	r.must(r.b.call(r.session, "Input.dispatchTouchEvent", map[string]any{"type": "touchEnd", "touchPoints": []map[string]any{}}, nil))
}

// TestMessagingOnAPhone does the main thing of each page in a window of 390 by 844: by keyboard, and once with a finger where something floats over the page.
func TestMessagingOnAPhone(t *testing.T) {
	phone := func(t *testing.T, path string, prepare func(r *rig)) *rig {
		r := open(t, options{Path: path, Phone: true, Prepare: prepare})
		r.Allow("400", "409", "412", "503")
		var width int
		r.Eval("innerWidth", &width)
		if width != 390 {
			t.Fatalf("The window is %d wide.", width)
		}
		return r
	}
	t.Run("chat-apps", func(t *testing.T) {
		n := msgIRC(t)
		r := phone(t, "chat-apps/irc", nil)
		r.msgArrivedAt("the form", `shown('.stepped input')`)
		r.Reach("Server")
		r.Type(n.Host)
		r.Reach("Nick")
		r.Type("icebot")
		r.Reach("Port")
		r.Clear()
		r.Type("99999")
		r.Press("Enter")
		r.Until("the refusal in sight", `document.activeElement.getAttribute('aria-invalid') === 'true' && (b => b.top > 0 && b.bottom < innerHeight)(document.activeElement.getBoundingClientRect())`)
		r.Clear()
		r.Type(n.Port)
		r.Reach("Encrypted")
		r.Press("Space")
		r.Reach("Save")
		r.Press("Enter")
		r.msgConfirms("Messages and passwords then travel unencrypted.")
		r.Eventually("the port", func() bool { return value(r, "gateway.irc.port") == n.Port })
		if msgApp(r, "irc").GetState() == gatewayv1.State_STATE_OFF {
			r.Reach("Turn on IRC")
			r.Press("Enter")
			r.msgConfirms("Turn on IRC?")
		}
		r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
		r.msgTabTo("About IRC", "Send")
		r.Reach("Chat")
		r.Type("alice")
		r.Reach("Message")
		r.Type("Hello from a phone")
		r.Reach("Send it")
		r.Press("Enter")
		r.Eventually("the message", func() bool {
			return slices.ContainsFunc(n.Said(), func(l string) bool { return strings.Contains(l, "Hello from a phone") })
		})
		r.Shot("phone-app-sent")
	})
	t.Run("people", func(t *testing.T) {
		n := msgIRC(t)
		r := phone(t, "people", n.connect)
		r.msgArrivedAt("the page", `document.body.innerText.includes('Nobody asks for access')`)
		r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
		n.Write("alice", "Hello?")
		r.Until("the request", `shown('section.ask')`)
		r.Reach("Allow")
		r.Press("Enter")
		r.msgConfirms("Allow alice?")
		r.Eventually("alice", func() bool {
			return msgListed(msgPeople(r).GetApproved(), "alice").GetOrigin() == accessv1.Origin_ORIGIN_APPROVED
		})
		r.msgTabTo("People", "Allowed")
		r.Reach("Remove alice")
		r.Press("Enter")
		r.msgConfirms("Remove the access of alice?")
		r.Eventually("nobody", func() bool { return msgListed(msgPeople(r).GetApproved(), "alice") == nil })
	})
	t.Run("bots", func(t *testing.T) {
		m := newModel(t)
		r := phone(t, "bots", func(r *rig) { m.Connect(t, r.Conn); msgProfiles(r, "reviewer") })
		r.msgArrivedAt("the page", `shown('.empty, .split')`)
		r.Press("n")
		r.Until("the form", inDialog+`?.querySelector('select')`)
		r.Type("reviewer")
		r.Reach("Add it")
		r.Press("Enter")
		r.Eventually("the bot", func() bool { return msgBot(r, "reviewer") != nil })
		r.Until("it on the page", `shown('.dh h2')?.innerText === '@reviewer' && !`+inDialog)
		r.Reach("Message @reviewer")
		r.Type("Hello")
		r.Press("Enter")
		r.Within(4*patience, "the answer", `shown('.msg .answer')?.innerText.includes('Understood.')`)
		r.Shot("phone-bot")
	})
	t.Run("peers", func(t *testing.T) {
		r := phone(t, "peers", nil)
		r.msgArrivedAt("the page", `document.body.innerText.includes('No other icebath yet')`)
		other := r.msgSecond(t)
		other.tab = newTab(t)
		other.Size(390, 844)
		other.Go(other.LaunchURL(nil))
		other.Until("the window", "document.querySelector('.app .page:not([hidden])')")
		other.Visit("peers")
		other.msgArrivedAt("the page", `document.body.innerText.includes('No other icebath yet')`)
		line := other.msgPairingLine()
		r.Press("n")
		r.Until("the form", inDialog+` && document.activeElement.type === 'password'`)
		r.Type(line)
		r.Reach("Name here")
		r.Type("studio")
		r.Press("Enter")
		r.Eventually("the pairing", func() bool { return len(msgPaired(r)) == 1 })
		r.Within(2*patience, "an answer", `!`+inDialog+` && shown('.dh .st')?.innerText === 'answers'`)
		r.Reach("Unpair")
		r.Press("Enter")
		r.msgConfirms("Unpair studio?")
		r.Eventually("no pairing", func() bool { return len(msgPaired(r)) == 0 })
	})
	t.Run("rooms", func(t *testing.T) {
		m := newModel(t)
		r := phone(t, "rooms", func(r *rig) { m.Connect(t, r.Conn); msgProfiles(r, "reviewer") })
		r.msgArrivedAt("the button", `document.body.innerText.includes('No room yet') && !shownAll('.ph .btn').at(-1).disabled`)
		r.Press("n")
		r.Until("the form", inDialog+` && document.activeElement.labels?.[0]?.innerText === 'Name'`)
		r.Type("On the way")
		r.Press("Enter")
		r.Eventually("the room", func() bool { return len(msgRooms(r, false)) == 1 })
		r.Until("it on the page", `!`+inDialog+` && shown('.composer textarea')`)
		// The list of handles floats over the page. The keyboard takes from it with the arrows and Tab, and a finger by touching one.
		r.Reach("Message On the way")
		r.Type("@rev")
		r.msgTap("the handle", `shown('.handles .m')`)
		r.Until("it in the message, and the focus still there", `document.activeElement.matches('.composer textarea') && document.activeElement.value === '@reviewer '`)
		r.Type("hello")
		r.msgTap("the button that sends", `shownAll('.composer .btn').at(-1)`)
		r.Within(4*patience, "the reply", `shownAll('.r-reply').some(e => e.innerText.includes('@reviewer'))`)
		r.Shot("phone-room")
	})
}
