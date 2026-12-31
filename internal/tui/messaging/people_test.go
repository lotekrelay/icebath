package messaging_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/lotekrelay/matrix/style"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func access(t *testing.T, conn link.Conn) *accessv1.ListResponse {
	t.Helper()
	return ask(t, accessv1connect.NewAccessServiceClient(conn).List, &accessv1.ListRequest{})
}

func among(all []*accessv1.Person, user string) *accessv1.Person {
	for _, p := range all {
		if p.GetUser() == user {
			return p
		}
	}
	return nil
}

// TestPeopleAreLetInAndRefused has strangers write to the agent: one is let in with the rights that were shown, one refused, one blocked, and
// one gets in with the code the app gave them. The server is read back after each.
func TestPeopleAreLetInAndRefused(t *testing.T) {
	sizes(t, func(t *testing.T, name string, size style.Size) {
		n := newIRC(t)
		r := start(t, harness.Options{Size: size, Prepare: func(_ string, conn link.Conn) { n.connect(t, conn) }})
		r.Go("People")
		r.See("Nobody asks")
		r.Until("a connected app", func() bool { return chatApp(t, r.Conn, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
		for _, who := range []string{"alice", "bob", "mallory"} {
			n.Write(who, "Hello?")
		}
		r.Until("three requests", func() bool { return len(access(t, r.Conn).GetPending()) == 3 })
		r.See("alice")
		r.See("mallory")
		if name == "wide" {
			r.See("The request runs out in")
		}
		r.Shot("people-asking-" + name)
		open := func(who string) {
			t.Helper()
			r.Until("the list", func() bool { return r.Focus() == "listbox People who ask" })
			pick(r, who)
			if name == "small" {
				r.Keys("enter")
				r.See("If you let them in")
			}
		}
		open("alice")
		r.See("If you let them in")
		r.Shot("people-alice-" + name)
		can(r, "Let them in", "y")
		r.See("Let alice in?")
		r.See("Their ID there is alice.")
		r.Shot("people-question-" + name)
		r.Keys("enter") // The keyboard lands on the harmless answer.
		r.Gone("Let alice in?")
		if among(access(t, r.Conn).GetApproved(), "alice") != nil {
			t.Fatal("Enter by habit let the person in.")
		}
		can(r, "Let them in", "y")
		r.See("Let alice in?")
		r.Keys("y")
		r.Until("alice on the server", func() bool {
			p := among(access(t, r.Conn).GetApproved(), "alice")
			return p.GetOrigin() == accessv1.Origin_ORIGIN_APPROVED && p.GetPlatform() == "irc"
		})
		clearFilter := func() {
			t.Helper()
			r.Keys("/")
			for range 12 {
				r.Press("backspace")
			}
			r.Keys("enter")
		}
		clearFilter()
		open("bob")
		can(r, "Refuse", "n")
		r.See("Refuse bob?")
		r.Keys("y")
		r.Until("bob to be gone", func() bool {
			now := access(t, r.Conn)
			return len(now.GetPending()) == 1 && among(now.GetApproved(), "bob") == nil && among(now.GetBlocked(), "bob") == nil
		})
		clearFilter()
		open("mallory")
		can(r, "Refuse and block", "b")
		r.See("Block mallory?")
		r.Keys("y")
		r.Until("mallory to be blocked", func() bool { return among(access(t, r.Conn).GetBlocked(), "mallory") != nil })
		r.See("Nobody asks")

		// A code the app gave somebody. A wrong one is refused on the field and stays there.
		n.Write("carol", "May I?")
		code := ""
		found := regexp.MustCompile(`\b[A-Z0-9]{6,}\b`)
		r.Until("the code carol got", func() bool {
			for _, line := range n.Said() {
				if strings.HasPrefix(line, "carol ") && found.MatchString(line) {
					code = found.FindString(line)
				}
			}
			return code != ""
		})
		clearFilter()
		r.See("carol")
		can(r, "Somebody gave me their code", "c")
		r.See("Let somebody in by their code")
		r.Type("WRONG123")
		r.Keys("enter")
		r.Until("the refusal at the field", func() bool {
			return r.Shows("WRONG123") && r.Shows("No pairing request matches that code.")
		})
		r.Shot("people-wrong-code-" + name)
		fill(r, "Pairing code", code)
		r.Keys("enter")
		r.Until("carol on the server", func() bool { return among(access(t, r.Conn).GetApproved(), "carol") != nil })
		r.Gone("Let somebody in by their code")

		r.Keys("2")
		r.See("You approved their request")
		r.Shot("people-allowed-" + name)
		pick(r, "alice")
		if name == "small" {
			r.Keys("enter")
		}
		can(r, "Remove the access", "x")
		r.See("Remove the access of alice?")
		r.Keys("y")
		r.Until("alice to be gone", func() bool { return among(access(t, r.Conn).GetApproved(), "alice") == nil })
		r.Keys("a")
		r.See("Their ID there")
		r.Type("dave")
		r.TabTo("combobox", "Chat app")
		r.Shot("people-add-" + name)
		r.TabTo("textbox", "Name")
		r.Type("Dave")
		r.Keys("enter")
		r.Until("dave on the server", func() bool {
			return among(access(t, r.Conn).GetApproved(), "dave").GetOrigin() == accessv1.Origin_ORIGIN_ADDED
		})
		r.Keys("/")
		for range 12 {
			r.Press("backspace")
		}
		r.Keys("enter", "3")
		r.See("mallory")
		if name == "small" {
			r.Keys("enter")
		}
		can(r, "Unblock", "u")
		r.See("Unblock mallory?")
		r.Keys("y")
		r.Until("mallory to be unblocked", func() bool { return among(access(t, r.Conn).GetBlocked(), "mallory") == nil })
	})
}

// TestAnAccountIsLinkedWithACode links an account through a relay connector on loopback: a code is made, shown with when it runs out, and used.
func TestAnAccountIsLinkedWithACode(t *testing.T) {
	sizes(t, func(t *testing.T, name string, size style.Size) {
		at := newRelay(t)
		r := start(t, harness.Options{Size: size, Prepare: func(_ string, conn link.Conn) {
			set(t, conn, "gateway.connector.url", at.URL, "gateway.connector.gateway_id", "atlas", "gateway.connector.secret", "0123456789abcdef0123456789abcdef", "gateway.connector.platforms", "[telegram]", "gateway.connector.enabled", "true")
		}})
		r.Go("People")
		r.Keys("4")
		r.See("Relay connector:")
		r.See("no accounts")
		if name == "small" {
			r.Keys("enter")
			r.See("No account is linked yet.")
		}
		can(r, "Link an account", "i")
		r.See("Make a link code?")
		r.Keys("y")
		r.See(linkedCode)
		r.See("The code runs out in")
		r.See("It waits for the message.")
		r.Shot("people-link-code-" + name)
		at.Use(linkedCode, "88120")
		r.See("The code was used")
		r.Until("the linked account", func() bool {
			return among(access(t, r.Conn).GetApproved(), "88120").GetOrigin() == accessv1.Origin_ORIGIN_LINKED
		})
		press(r, "Close")
		r.See("Robin")
		r.Shot("people-linked-" + name)
		press(r, "Unlink")
		r.See("Remove the access of Robin?")
		r.Keys("y")
		r.Until("no linked account", func() bool { return among(access(t, r.Conn).GetApproved(), "88120") == nil })
	})
}
