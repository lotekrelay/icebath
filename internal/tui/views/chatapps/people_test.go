package chatapps

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/utility"

	icebath "github.com/lotekrelay/icebath-server/v2"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestPairing(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	w := open(t, env, "pairing", "", wide)
	w.see("Nobody is waiting for approval")

	// An unknown person writes and gets a code.
	topic.says("a1", "Hello")
	w.see("harbor")
	w.print()
	w.Press("d")
	w.see("The code stops working")
	w.print()
	w.Press("y")
	w.see("is denied")

	// A user is added by their ID, blocked and unblocked.
	w.Advance(20 * time.Second)
	w.goTo("pairing", "add telegram 4711 Ada")
	w.see("The user's ID in the chat app")
	w.print()
	w.press("Add")
	w.see("Ada is approved")
	w.see("Added by you")
	w.print()
	w.Click(w.Get(utility.Query{Role: "row", Text: "4711"}))
	w.see("Ada")
	w.Press("esc")
	w.Press("b")
	w.see("The agent ignores the user there")
	w.press("Block")
	w.see("Ada is blocked")
	w.tab("Blocked")
	w.see("4711")
	w.print()
	w.Advance(20 * time.Second)
	w.Press("u")
	w.see("They are unknown there again")
	w.Press("y")
	w.see("Nobody is blocked")

	// Revoking.
	w.goTo("pairing", "add telegram 4712 Grace")
	w.see("The user's ID in the chat app")
	w.press("Add")
	w.see("Grace is approved")
	w.Advance(20 * time.Second)
	w.Press("d")
	w.see("Revoke Grace's access")
	w.Press("y")
	w.see("no longer has access")
	w.tab("By chat app")
	w.see("Unknown senders")
	w.print()

	w.goTo("pairing", "approve WRONGCOD")
	w.see("Whoever received it")
	w.press("Approve")
	w.print()
}

func TestApprove(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	w := open(t, env, "pairing", "", wide)
	w.see("Nobody is waiting for approval")
	topic.says("a1", "Hello")
	w.see("harbor")
	code := topic.got(t, `\b[A-Z2-9]{8}\b`)
	w.Press("z")
	w.see("Choose which codes to clear")
	w.Press("esc")
	w.gone("Choose which codes to clear")
	w.Press("c")
	w.see("Whoever received it")
	w.write("Code", code)
	w.press("Approve")
	w.see("harbor is approved")
	w.tab("Approved")
	w.see("Approved with a code")
	w.print()
}

func TestApproveRow(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	w := open(t, env, "pairing", "", wide)
	w.see("Nobody is waiting for approval")
	topic.says("a1", "Hello")
	w.see("harbor")
	w.Press("a")
	w.see("Let harbor message the agent")
	w.Press("y")
	w.see("harbor is approved")
}

func TestClear(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	w := open(t, env, "pairing", "", wide)
	w.see("Nobody is waiting for approval")
	topic.says("a1", "Hello")
	w.see("harbor")
	w.Press("z")
	w.see("All chat apps")
	w.Press("enter")
	w.see("Drop all pending codes")
	w.press("Clear")
	w.see("1 code is cleared")
	w.see("Nobody is waiting for approval")
}

// newRelay starts a relay connector that manages one agent's accounts. The agent cannot connect to it.
func newRelay(t *testing.T) (address string, use func()) {
	var used, unlinked atomic.Bool
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/manage/link":
			_, _ = io.WriteString(w, `{"code":"TIDE-42","expiresAt":"2030-01-01T00:00:00Z"}`)
		case "/manage/link/state":
			if used.Load() {
				_, _ = io.WriteString(w, `{"state":"inactive"}`)
				return
			}
			_, _ = io.WriteString(w, `{"state":"pending"}`)
		case "/manage/link-status":
			if !used.Load() || unlinked.Load() {
				_, _ = io.WriteString(w, `{"statuses":[]}`)
				return
			}
			_, _ = io.WriteString(w, `{"statuses":[{"platform":"telegram","accounts":[{"userId":"4711","name":"Ada","linkedAt":"2026-01-02T03:04:05Z"}]}]}`)
		case "/manage/unlink":
			unlinked.Store(true)
			_, _ = io.WriteString(w, `{}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(relay.Close)
	return relay.URL, func() { used.Store(true) }
}

func TestRelay(t *testing.T) {
	env := kittest.Start(t, Views()...)
	address, use := newRelay(t)
	save(t, env,
		icebath.SettingValue{Key: "gateway.connector.url", Value: address},
		icebath.SettingValue{Key: "gateway.connector.platforms", Value: []string{"telegram", "discord"}},
		icebath.SettingValue{Key: "gateway.connector.gateway_id", Value: "agent-1"},
		icebath.SettingValue{Key: "gateway.connector.secret", Value: "secret-1"},
		icebath.SettingValue{Key: "gateway.connector.bots", Value: map[string]any{"telegram": map[string]any{"username": "harborbot"}}},
		icebath.SettingValue{Key: "gateway.connector.enabled", Value: true})
	w := open(t, env, "connector", "", wide)
	w.see("The link to the connector is down")
	w.see("t.me/harborbot")
	w.print()
	w.Press("enter")
	w.see("Edits replies as they grow")
	w.print()
	w.Act(func() { env.Back() })
	w.see("Shared chat apps")

	w.Press("a")
	w.see("Choose where to link the account")
	w.Press("enter")
	w.see("TIDE-42")
	w.see("Waiting for the code")
	w.print()
	use()
	w.see("no longer active")
	w.press("Close")
	w.tab("Linked accounts")
	w.see("Ada")
	w.print()
	w.Press("d")
	w.see("Unlink Ada")
	w.Press("y")
	w.see("Ada is unlinked")
	w.see("No chat account is linked")

	w.Advance(20 * time.Second)
	w.Press("c")
	w.see("A code for linking an account")
	w.write("Code", "TIDE-42")
	w.press("Check")
	w.see("no longer active")
}

func TestConnector(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "connector", "", wide)
	w.see("No connector is set up")
	w.print()
	w.Press("a")
	w.see("Get a code")
	w.write("Chat app", "telegram")
	w.press("Get a code")
	w.see("No connector is set up for this agent")
	w.print()
}

func TestSend(t *testing.T) {
	env := kittest.Start(t, Views()...)
	topic := newTopic(t)
	atTopic(t, env, topic)
	save(t, env, icebath.SettingValue{Key: "gateway.ntfy.home_channel", Value: "harbor"},
		icebath.SettingValue{Key: "gateway.ntfy.enabled", Value: true})
	if err := os.WriteFile(filepath.Join(env.Folder, "the log.txt"), []byte("The tide is high"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "send", "list", wide)
	w.see("Write a message")
	w.print()
	w.Press("w")
	w.see("You can use Markdown")
	w.print()
	w.write("Message", "The ship is in.")
	w.write("Heading", "Harbor")
	w.press("Add a file")
	w.see("the log.txt")
	w.Click(w.Get(utility.Query{Role: "option", Text: "the log.txt"}))
	w.press("Choose")
	w.see("Remove")
	w.print()
	w.Press("ctrl+s")
	w.see("The message ID is")
	w.print()
	topic.got(t, "The ship is in")
	topic.got(t, "the log.txt The tide is high")
	w.press("Add a reaction")
	w.see("Remove the reaction")
	w.write("Emoji", "👍")
	w.Press("ctrl+s")
	w.see("does not support")
	w.print()
}

func TestParse(t *testing.T) {
	at := parse(`setup slack --set name="Harbor bot" --set=contents=app --save`)
	if !at.setup || !at.save || at.name != "slack" || at.set["name"] != "Harbor bot" || at.set["contents"] != "app" {
		t.Errorf("Slack's setup is read as %+v", at)
	}
	for arg, want := range map[string]place{
		"": {tab: tabApps}, "list": {tab: tabApps}, "catalog": {tab: tabCatalog}, "install gull": {tab: tabCatalog, name: "gull"},
		"resume ntfy": {tab: tabApps, name: "ntfy"}, "telegram": {tab: tabApps, name: "telegram"}, "handoff ntfy": {tab: tabHandoff, name: "ntfy"},
	} {
		if got := parse(arg); got.tab != want.tab || got.name != want.name || got.setup {
			t.Errorf("%q is read as %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]ask{
		"":                         {tab: tabWaiting},
		"@work ABCD 2345":          {profile: "work", tab: tabWaiting, verb: "approve", ref: "ABCD2345"},
		"deny 12ab":                {tab: tabWaiting, ref: "12ab"},
		"add telegram 4711 Ada L.": {tab: tabApproved, verb: "add", app: "telegram", user: "4711", name: "Ada L."},
		"unblock slack U1":         {tab: tabBlocked, app: "slack", user: "U1"},
	} {
		if got := parsePairing(arg); got != want {
			t.Errorf("%q is read as %+v, want %+v", arg, got, want)
		}
	}
	if tab, _, out := parseSend("telegram:42 It's in"); tab != tabMessage || out.target != "telegram:42" || out.message != "It's in" {
		t.Errorf("a message is read as %s, %+v", tab, out)
	}
	if got := withFiles("Look", []string{"/tmp/a b.png"}); got != "Look\nMEDIA:\"/tmp/a b.png\"" {
		t.Errorf("a message with a file is %q", got)
	}
}
