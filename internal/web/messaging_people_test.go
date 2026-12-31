package web

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
)

// msgPeople reads who has access.
func msgPeople(r *rig) *accessv1.ListResponse {
	r.t.Helper()
	return ask(r, accessv1connect.NewAccessServiceClient(r.Conn).List, &accessv1.ListRequest{})
}

// msgListed reports whether a person is in a list of the server.
func msgListed(all []*accessv1.Person, user string) *accessv1.Person {
	for _, p := range all {
		if p.GetUser() == user {
			return p
		}
	}
	return nil
}

// TestMessagingPeople has strangers write to the agent through a chat app: one is allowed, one refused, one blocked, and one gets in with the code the
// app gave them. The server is read back after each.
func TestMessagingPeople(t *testing.T) {
	n := msgIRC(t)
	r := open(t, options{Path: "people", Prepare: n.connect})
	r.Allow("400")
	r.See("Nobody asks for access")
	r.Press("Escape")
	r.Eventually("a connected app", func() bool { return msgApp(r, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
	for _, name := range []string{"alice", "bob", "mallory"} {
		n.Write(name, "Hello?")
	}
	r.Eventually("three requests", func() bool { return len(msgPeople(r).GetPending()) == 3 })
	// They show up by themselves, each with when it runs out.
	r.Until("the requests", `document.querySelectorAll('.page:not([hidden]) section.ask').length === 3 && [...document.querySelectorAll('.page:not([hidden]) section.ask header')].every(h => /runs out in \d+m/.test(h.innerText))`)
	r.Until("the number at the place", `[...document.querySelectorAll('.places a')].find(a => a.innerText.startsWith('Messaging')).querySelector('b.need')?.innerText === '3'`)
	r.Shot("people-asking")
	press := func(who, what string) {
		t.Helper()
		r.Eval(`document.activeElement.blur()`, nil)
		for range 100 {
			var there bool
			r.Eval(`document.activeElement.innerText?.startsWith(`+quoted(what)+`) && document.activeElement.closest('section.ask')?.getAttribute('aria-label').startsWith(`+quoted(who)+`)`, &there)
			if there {
				r.Press("Enter")
				return
			}
			r.Press("Tab")
		}
		t.Fatalf("The keyboard never reached %s for %s.", what, who)
	}
	press("alice", "Allow")
	r.Until("the question", inDialog+`?.innerText.includes('Allow alice?')`)
	r.Shot("people-allow")
	r.msgConfirms("They can message the agent in IRC")
	r.Eventually("alice", func() bool {
		p := msgListed(msgPeople(r).GetApproved(), "alice")
		return p.GetOrigin() == accessv1.Origin_ORIGIN_APPROVED && p.GetPlatform() == "irc"
	})
	press("bob", "Refuse")
	r.msgConfirms("Refuse bob?")
	r.Eventually("no request of bob", func() bool {
		now := msgPeople(r)
		return len(now.GetPending()) == 1 && msgListed(now.GetApproved(), "bob") == nil && msgListed(now.GetBlocked(), "bob") == nil
	})
	press("mallory", "Refuse and block")
	r.msgConfirms("Block mallory?")
	r.Eventually("mallory blocked", func() bool {
		return msgListed(msgPeople(r).GetBlocked(), "mallory") != nil && len(msgPeople(r).GetPending()) == 0
	})

	// A code the app gave somebody. A wrong one is refused on the field and stays there.
	n.Write("carol", "May I?")
	r.Eventually("the request of carol", func() bool { return len(msgPeople(r).GetPending()) == 1 })
	var code string
	found := regexp.MustCompile(`\b[A-Z0-9]{6,}\b`)
	r.Eventually("the code that carol got", func() bool {
		for _, line := range n.Said() {
			if strings.HasPrefix(line, "carol ") && found.MatchString(line) {
				code = found.FindString(line)
			}
		}
		return code != ""
	})
	r.Reach("Pairing code")
	r.Type("WRONG123")
	r.Press("Enter")
	r.Until("the refusal at the field", `document.activeElement.value === 'WRONG123' && document.activeElement.getAttribute('aria-invalid') === 'true' && document.activeElement.closest('.f').querySelector('.e').innerText.length > 5`)
	r.Shot("people-wrong-code")
	r.Clear()
	r.Type(code)
	r.Press("Enter")
	r.Eventually("carol", func() bool { return msgListed(msgPeople(r).GetApproved(), "carol") != nil })
	r.Until("an empty field", `document.activeElement.value === ''`)

	// The list shows them with why they may, and taking the access away tells where it was taken from.
	r.msgTabTo("People", "Allowed")
	r.Until("both", `document.querySelectorAll('table[aria-label="Allowed people"] tbody tr[data-row]').length === 2`)
	r.See("you approved them")
	r.Shot("people-allowed")
	r.Reach("Remove alice")
	r.Press("Enter")
	r.msgConfirms("Remove the access of alice?")
	r.Eventually("alice gone", func() bool { return msgListed(msgPeople(r).GetApproved(), "alice") == nil })

	// Somebody is added by their ID, and somebody is unblocked.
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.labels[0].innerText === 'Their ID there'`)
	r.ReachBack("Chat app")
	r.Type("IRC")
	r.Until("the app", `document.activeElement.value === 'irc'`)
	r.Reach("Their ID there")
	r.Type("dave")
	r.Press("Enter")
	r.Eventually("dave", func() bool {
		return msgListed(msgPeople(r).GetApproved(), "dave").GetOrigin() == accessv1.Origin_ORIGIN_ADDED
	})
	r.Until("the form to go", `!`+inDialog)
	r.msgTabTo("People", "Blocked")
	r.Reach("Unblock mallory")
	r.Press("Enter")
	r.msgConfirms("Unblock mallory?")
	r.Eventually("mallory unblocked", func() bool { return msgListed(msgPeople(r).GetBlocked(), "mallory") == nil })
	if left := msgPeople(r).GetPending(); slices.ContainsFunc(left, func(p *accessv1.Pairing) bool { return p.GetUser() == "alice" }) {
		t.Fatalf("Somebody still waits: %v", left)
	}
}

// TestMessagingSharedBot links an account through a relay connector on loopback: a code is made, shown with when it runs out, and used.
func TestMessagingSharedBot(t *testing.T) {
	c := msgConnector(t)
	r := open(t, options{Path: "people?tab=linked", Prepare: func(r *rig) {
		msgSet(r, "gateway.connector.url", c.URL, "gateway.connector.gateway_id", "atlas", "gateway.connector.secret", "0123456789abcdef0123456789abcdef", "gateway.connector.platforms", "[telegram]", "gateway.connector.enabled", "true")
	}})
	r.Allow("503", "502", "412")
	r.Until("the shared bot", `document.querySelector('.page:not([hidden]) .sharedbot')`)
	r.Press("Escape")
	r.Reach("Link an account")
	r.Press("Enter")
	r.msgConfirms("Make a link code?")
	r.Until("the code with its expiry", `/LINK-4821/.test(document.querySelector('.sharedbot .ask')?.innerText) && /runs out in \d+m/.test(document.querySelector('.sharedbot .ask header').innerText)`)
	r.See("waits for the message")
	r.Shot("people-link-code")
	c.Use("LINK-4821", "88120")
	r.See("used or run out")
	r.Eventually("the linked account", func() bool {
		return msgListed(msgPeople(r).GetApproved(), "88120").GetOrigin() == accessv1.Origin_ORIGIN_LINKED
	})
	r.Until("it on the page", `[...document.querySelectorAll('.sharedbot .line')].some(l => l.innerText.includes('Robin'))`)
	r.Shot("people-linked")
	r.ReachBack("Unlink")
	r.Press("Enter")
	r.msgConfirms("Unlink the account?")
	r.Eventually("no linked account", func() bool { return msgListed(msgPeople(r).GetApproved(), "88120") == nil })
}
