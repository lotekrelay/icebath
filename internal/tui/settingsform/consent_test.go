package settingsform_test

import (
	"strings"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestTheServerAsks changes settings the server protects, each in the direction that takes the protection away: the question has the
// server's words, no keeps what the server had, and yes makes the change. The way back needs no question.
func TestTheServerAsks(t *testing.T) {
	open := func(t *testing.T, key, title, role string) (r *harness.Rig, words string) {
		r = start(t, harness.Options{})
		x := setting(t, r.Conn, key)
		if x.GetConsent() == "" {
			t.Fatalf("The server asks nothing about %s.", key)
		}
		find(r, key, title)
		r.Keys("enter")
		has(r, role)
		return r, x.GetConsent()[:min(len(x.GetConsent()), 28)]
	}
	keys := func(r *harness.Rig, all ...string) func() { return func() { r.T.Helper(); r.Keys(all...) } }
	// plain makes a change that needs no question.
	plain := func(r *harness.Rig, words string, change func(), changed func() bool) {
		r.T.Helper()
		change()
		r.Until("the change without a question", func() bool {
			if strings.Contains(r.Text(), words) {
				r.T.Fatalf("The way back asks:\n%s", r.Text())
			}
			return changed()
		})
	}
	t.Run("switch", func(t *testing.T) {
		const key = "approvals.destructive_slash_confirm"
		r, words := open(t, key, "Confirm", "switch")
		is := func(want string) func() bool {
			return func() bool { return setting(t, r.Conn, key).GetValue() == want }
		}
		r.Keys("space")
		r.See(words)
		r.See("Turn off: Approvals, Confirm?")
		r.Shot("consent-off")
		r.Keys("esc")
		r.Gone(words)
		asks(r, key, words, keys(r, "space"), nil, is("false"))
		plain(r, words, keys(r, "space"), is("true"))
	})
	t.Run("choice", func(t *testing.T) {
		const key = "approvals.mode"
		r, words := open(t, key, "Mode", "combobox")
		is := func(want string) func() bool {
			return func() bool { return icebath.ValueText(setting(t, r.Conn, key).GetValue()) == want }
		}
		pick := func(to string) func() {
			return func() { r.Keys("enter"); r.See("Skip approval requests"); r.Keys(to, "enter") }
		}
		asks(r, key, words, pick("end"), nil, is("off"))
		plain(r, words, pick("home"), is("manual"))
	})
	t.Run("text", func(t *testing.T) {
		const key = "approvals.smart_policy"
		r, words := open(t, key, "Policy", "textbox")
		asks(r, key, words, func() { r.Type("Ask about money."); r.Keys("enter") }, nil, func() bool {
			return icebath.ValueText(setting(t, r.Conn, key).GetValue()) == "Ask about money."
		})
	})
	t.Run("list that gets an item", func(t *testing.T) {
		const key = "terminal.env_passthrough"
		r, words := open(t, key, "Passthrough", "textbox")
		holds := func(n int) func() bool {
			return func() bool { return len(icebath.ValueList(setting(t, r.Conn, key).GetValue())) == n }
		}
		asks(r, key, words, func() { r.Type("GARDEN_KEY"); r.Keys("enter") }, nil, holds(1))
		r.TabTo("listbox", "Passthrough items")
		plain(r, words, keys(r, "home", "delete"), holds(0))
	})
	t.Run("list that loses one, and its default", func(t *testing.T) {
		const key = "approvals.deny"
		r, words := open(t, key, "Blocked", "textbox")
		holds := func(n int) func() bool {
			return func() bool { return len(icebath.ValueList(setting(t, r.Conn, key).GetValue())) == n }
		}
		plain(r, words, func() { r.Type("curl *"); r.Keys("enter") }, holds(1))
		plain(r, words, func() { r.Type("rm *"); r.Keys("enter") }, holds(2))
		r.TabTo("listbox", "Blocked items")
		asks(r, key, words, keys(r, "home", "delete"), nil, holds(1))
		asks(r, key, words, func() { r.TabTo("button", "Back to the default"); r.Keys("enter") }, nil, holds(0))
	})
	t.Run("entry that is removed", func(t *testing.T) {
		// Taking an entry out asks in the form's words, and in the server's alone where it has some.
		for key, entry := range map[string]string{"stt.providers": `{command: "cat {input_path}"}`, "peers.list": `{url: "http://127.0.0.1:1"}`} {
			r := start(t, harness.Options{})
			set(t, r.Conn, key+".mine", entry)
			find(r, key, "")
			r.Until("the entry", func() bool { return r.Shows("mine") })
			r.Keys("enter")
			has(r, "listbox")
			r.Keys("enter")
			r.See("/ mine")
			needs, own := lowers(t, r, key+".mine", "null"), "goes with it, its secrets included"
			words := own
			if needs != "" {
				words = needs[:28]
			}
			asks(r, key, "Remove mine?", func() {
				r.Keys("x")
				r.See(words)
				if needs != "" && r.Shows(own) {
					t.Fatalf("The form adds words of its own to the server's:\n%s", r.Text())
				}
			}, nil, func() bool { return len(table(r, key)) == 0 })
		}
	})
	t.Run("table", func(t *testing.T) {
		const key = "terminal.docker.env"
		r, words := open(t, key, "Variables", "button")
		r.Keys("enter")
		r.Until("the form", func() bool { return strings.HasPrefix(r.Focus(), "textbox") })
		r.Type("GARDEN")
		r.Keys("tab")
		r.Type("green")
		asks(r, key, words, keys(r, "enter"), nil, func() bool { return table(r, key)["GARDEN"] != nil })
		has(r, "listbox Variables entries")
		r.Keys("enter")
		r.See("/ GARDEN")
		r.Keys("e")
		r.See("Rename GARDEN")
		r.Keys("end", "ctrl+u")
		r.Type("YARD")
		asks(r, key, words, keys(r, "enter"), nil, func() bool { return table(r, key)["YARD"] != nil })
	})
	t.Run("field of an entry", func(t *testing.T) {
		const command = "stt.providers.mine.command"
		r := start(t, harness.Options{})
		set(t, r.Conn, "stt.providers.mine", `{command: "cat {input_path}"}`)
		words := setting(t, r.Conn, command).GetConsent()[:28]
		find(r, "stt.providers", "")
		r.Until("the entry", func() bool { return r.Shows("mine") })
		r.Keys("enter")
		has(r, "listbox")
		r.Keys("enter")
		r.See("/ mine")
		r.Until("the command under the cursor", func() bool {
			if r.Shows("Key") && r.Shows(command) {
				return true
			}
			r.Keys("down")
			return false
		})
		r.Keys("enter")
		has(r, "textbox")
		asks(r, command, words, func() { r.Keys("home"); r.Type("nice "); r.Keys("enter") }, nil, func() bool {
			return strings.HasPrefix(icebath.ValueText(setting(t, r.Conn, command).GetValue()), "nice ")
		})
	})
}

// lowers returns the server's words about a change that needs the person's consent, empty for one that needs none.
func lowers(t *testing.T, r *harness.Rig, key, value string) string {
	t.Helper()
	said, err := configv1connect.NewConfigServiceClient(r.Conn).Validate(background(t), &configv1.ValidateRequest{Key: key, Input: &configv1.ValidateRequest_Value{Value: value}})
	if err != nil {
		t.Fatal(err)
	}
	if said.GetRefusal() != icebath.DetailConfigConsent {
		return ""
	}
	return said.GetProblem()
}
