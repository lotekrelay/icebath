package messaging_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/messaging"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// raw reads a value as the server keeps it, secrets included.
func raw(t *testing.T, conn link.Conn, key string) string {
	t.Helper()
	return ask(t, configv1connect.NewConfigServiceClient(conn).Value, &configv1.ValueRequest{Key: key, Raw: true}).GetJson()
}

// TestChatAppIsSetUp takes a chat app from nothing to connected with the keyboard: a value the server refuses, the ones it takes, a secret
// that never shows, the connection to a stand-in on loopback, a test message that arrives, and the app turned off and taken away again.
func TestChatAppIsSetUp(t *testing.T) {
	sizes(t, func(t *testing.T, name string, size style.Size) {
		n := newIRC(t)
		r := start(t, harness.Options{Size: size})
		r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Chat apps" })
		r.Shot("apps-" + name)
		pick(r, "IRC")
		if state := chatApp(t, r.Conn, "irc").GetState(); state != gatewayv1.State_STATE_OFF {
			t.Fatalf("The app begins as %v.", state)
		}
		r.Keys("u")
		r.See("IRC needs Server and Nick filled in")
		r.Until("the first field to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
		r.Shot("setup-" + name)
		fill(r, "Server", n.Host)
		fill(r, "Port", "99999")
		fill(r, "Nick", "icebot")
		r.Keys("enter")
		r.See("Port takes 1 to 65,535.")
		r.Until("the refused field to have the keyboard", func() bool { return r.Focus() == "textbox Port" })
		r.See("99999")
		r.Shot("setup-refused-" + name)
		if got := setting(t, r.Conn, "gateway.irc.server"); strings.Contains(got, "127") {
			t.Fatalf("A form with a refused value saved the server as %s.", got)
		}
		fill(r, "Port", n.Port)
		r.TabTo("checkbox", "Encrypted")
		r.Keys("space")
		fill(r, "NickServ", "swordfish77")
		if r.Shows("swordfish77") {
			t.Fatal("The secret shows while it is typed.")
		}
		r.Keys("enter")
		// The server asks before the connection loses its encryption. No keeps everything that was typed and saves none of it.
		r.See("Messages and passwords then travel unencrypted.")
		r.Shot("setup-consent-" + name)
		r.Keys("n")
		r.Gone("Messages and passwords then travel unencrypted.")
		if got := strings.Trim(setting(t, r.Conn, "gateway.irc.port"), `"`); got == n.Port || !r.Shows("•••") {
			t.Fatalf("Without the person's word the port is %s:\n%s", got, r.Text())
		}
		r.TabTo("textbox", "NickServ")
		r.Keys("enter")
		r.See("Messages and passwords then travel unencrypted.")
		r.Keys("y")
		r.Until("the values on the server", func() bool { return strings.Trim(setting(t, r.Conn, "gateway.irc.port"), `"`) == n.Port })
		if !strings.Contains(raw(t, r.Conn, "gateway.irc.nickserv_password"), "swordfish77") {
			t.Fatal("The server does not keep the secret.")
		}
		r.See("Set. Type to replace it")
		if r.Shows("swordfish77") {
			t.Fatal("The secret shows after it was saved.")
		}
		if chatApp(t, r.Conn, "irc").GetState() == gatewayv1.State_STATE_OFF {
			press(r, "Turn on IRC")
			r.See("can then give the agent orders in IRC.")
			r.Keys("y")
		}
		r.Until("a connected app", func() bool { return chatApp(t, r.Conn, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
		r.See("Connected")
		r.Shot("setup-done-" + name)
		r.Keys("esc")
		r.Until("the list to have the keyboard again", func() bool { return r.Focus() == "listbox Chat apps" })
		if name == "small" {
			r.Keys("enter")
			r.See("Send a message")
		}
		r.Shot("app-connected-" + name)

		can(r, "Send a message", "m")
		r.See("Send a message in IRC")
		r.See("Another chat")
		r.TabTo("textbox", "Chat")
		r.Type("alice")
		r.TabTo("textbox", "Message")
		r.Type("Hello from the terminal")
		r.Keys("enter")
		r.Until("the message in the app", func() bool {
			return slices.ContainsFunc(n.Said(), func(line string) bool {
				return strings.HasPrefix(line, "alice ") && strings.Contains(line, "Hello from the terminal")
			})
		})
		r.See("It is sent to irc:alice")
		r.Shot("app-sent-" + name)
		press(r, "React to a message there")
		r.TabTo("textbox", "Message ID")
		r.Type("m-4821")
		r.Keys("enter")
		r.See("The reaction is there.")
		if !slices.ContainsFunc(n.Said(), func(line string) bool { return strings.HasPrefix(line, "@") && strings.Contains(line, "m-4821") }) {
			t.Fatalf("The app got no reaction: %q", n.Said())
		}
		r.Keys("esc")
		r.Gone("Send a message in IRC")

		can(r, "Turn off", "o")
		r.See("Turn off IRC?")
		r.Keys("n")
		r.Gone("Turn off IRC?")
		if chatApp(t, r.Conn, "irc").GetState() == gatewayv1.State_STATE_OFF {
			t.Fatal("It was turned off although the person said no.")
		}
		can(r, "Turn off", "o")
		r.See("Turn off IRC?")
		r.Keys("y")
		r.Until("the app to be off", func() bool { return chatApp(t, r.Conn, "irc").GetState() == gatewayv1.State_STATE_OFF })
		if got := strings.Trim(setting(t, r.Conn, "gateway.irc.port"), `"`); got != n.Port {
			t.Fatalf("Turning the app off lost its port: %s", got)
		}
		can(r, "Remove the set-up", "x")
		r.See("Remove the set-up of IRC?")
		r.Keys("y")
		r.Until("the values to go", func() bool { return !strings.Contains(raw(t, r.Conn, "gateway.irc.nickserv_password"), "swordfish77") })
		r.Until("the port to be the default", func() bool { return strings.Trim(setting(t, r.Conn, "gateway.irc.port"), `"`) != n.Port })
	})
}

// TestChatAppFails has an app point at an address where nothing listens: the page says why in the server's words, stops trying and goes on
// as it is told, and the rail counts it.
func TestChatAppFails(t *testing.T) {
	n := &ircNetwork{Host: "127.0.0.1", Port: "1"}
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { n.connect(t, conn) }})
	r.Until("the failure", func() bool { return chatApp(t, r.Conn, "irc").GetState() == gatewayv1.State_STATE_FAILED })
	r.See("Needs you")
	r.See("127.0.0.1:1")
	r.Shot("app-failed")
	can(r, "Stop trying", "p")
	r.Until("no more tries", func() bool { return chatApp(t, r.Conn, "irc").GetPaused() })
	r.See("Not by itself")
	can(r, "Try by itself again", "p")
	r.Until("tries again", func() bool { return !chatApp(t, r.Conn, "irc").GetPaused() })
	can(r, "Reconnect", "r")
	r.See("IRC connects again.")
	r.Until("the count in the rail", func() bool { return regexp.MustCompile(`Chat apps +1`).MatchString(r.Text()) })
	r.See("Connections:")
	can(r, "Restart the connections", "g")
	r.See("Every chat app is disconnected and connects again.")
	r.Keys("y")
	r.Gone("Every chat app is disconnected")
}

// TestChatAppBotIsMade follows the server's steps for making a bot, changes what goes into it and saves its files, and gives its token, which
// is never shown again.
func TestChatAppBotIsMade(t *testing.T) {
	sizes(t, func(t *testing.T, name string, size style.Size) {
		r := start(t, harness.Options{Size: size})
		r.Go("Bots")
		r.Keys("2")
		r.See("Filter Bots in chat apps")
		r.Shot("bots-in-apps-" + name)
		pick(r, "Telegram")
		r.Keys("b")
		r.See("Steps")
		r.See("1.")
		r.Shot("bot-steps-" + name)
		press(r, "Fill in what it gave you")
		r.Until("the field for the token", func() bool { return r.Focus() == "textbox Token" })
		r.Type("123456:not-a-real-token-of-telegram")
		r.Keys("enter")
		r.Until("the token", func() bool { return strings.Contains(raw(t, r.Conn, "gateway.telegram.token"), "not-a-real-token") })
		r.See("Set. Type to replace it")
		if r.Shows("not-a-real-token") {
			t.Fatal("The token shows after it was saved.")
		}
		r.Keys("esc", "esc")
		r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Chat apps" })
		pick(r, "Telegram")
		r.Keys("u")
		r.See("Set. Type to replace it")
		if r.Shows("not-a-real-token") {
			t.Fatal("The token shows again.")
		}
	})
}

// TestChatsAreMutedAndMadeHome silences a chat for a while, makes it the home chat and opens the conversation it is.
func TestChatsAreMutedAndMadeHome(t *testing.T) {
	n, m := newIRC(t), harness.NewModel(t)
	// A place that takes conversations stands in for Chat and says which one opened.
	talks := shell.Place{ID: "talks", Title: "Talks", Letter: "t", Pages: []shell.Page{{ID: "talks", Title: "Talks", Console: true, View: func(v shell.Visit) element.Node { return component.Text("The conversation " + v.Session) }}}}
	r := harness.Start(t, harness.Options{Places: []shell.Place{messaging.Place(), talks}, Prepare: func(_ string, conn link.Conn) {
		m.Connect(t, conn)
		n.connect(t, conn)
		set(t, conn, "gateway.irc.allow_all_users", "true")
	}})
	r.Until("a connected app", func() bool { return chatApp(t, r.Conn, "irc").GetState() == gatewayv1.State_STATE_CONNECTED })
	n.Write("alice", "Hello?")
	chats := func() []*gatewayv1.Chat {
		return ask(t, gatewayv1connect.NewGatewayServiceClient(r.Conn).Chats, &gatewayv1.ChatsRequest{App: "irc"}).GetChats()
	}
	r.Until("the chat of alice", func() bool { return len(chats()) == 1 })
	pick(r, "IRC")
	can(r, "Its chats", "c")
	r.See("alice")
	r.See("Show every app")
	r.Shot("chats")
	can(r, "Mute", "m")
	r.See("Mute alice?")
	press(r, "For an hour")
	r.Until("the silence", func() bool { return chats()[0].GetMuted() && chats()[0].GetMutedUntil() != nil })
	can(r, "Answer there again", "m")
	r.Until("the end of the silence", func() bool { return !chats()[0].GetMuted() })
	can(r, "Make it the home chat", "h")
	r.Until("the home chat", func() bool { return chats()[0].GetHome() })
	r.See("Results of jobs and")
	r.Shot("chats-home")
	can(r, "Open the conversation", "o")
	r.See("The conversation ")
	id := regexp.MustCompile(`The conversation (\S+)`).FindStringSubmatch(r.Text())[1]
	if peer := ask(t, sessionsv1connect.NewSessionServiceClient(r.Conn).Get, &sessionsv1.GetRequest{Id: id}).GetSession().GetPeer(); peer.GetChatId() != "alice" {
		t.Fatalf("The conversation that opened is of %v.", peer)
	}
	r.Keys("esc")
	can(r, "Go on with a conversation there", "b")
	r.See("the home chat, and goes on there")
	r.Shot("chats-handoff")
}
