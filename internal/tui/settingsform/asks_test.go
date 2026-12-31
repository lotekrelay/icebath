package settingsform_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// asking opens a window whose page asks before every change of the settings with these keys, and of what they hold.
func asking(t *testing.T, o harness.Options, keys ...string) *harness.Rig {
	ask := func(x *configv1.Setting, value any) *link.Question {
		for _, key := range keys {
			if x.GetKey() == key {
				return &link.Question{Title: "Lower " + key + "?", Text: fmt.Sprintf("The page asks. It becomes %v.", value), Yes: "Go on"}
			}
		}
		return nil
	}
	o.Places = []shell.Place{{ID: "settings", Title: "Settings", Letter: "e", Pages: []shell.Page{{ID: "general", Title: "General", Areas: []string{"*"},
		View: func(v shell.Visit) element.Node {
			return element.Provide(settingsform.Asks, ask, settingsform.Everything("general", v))
		}}}}}
	r := harness.Start(t, o)
	r.See("Filter ")
	return r
}

// asks makes a change twice. The first time the person says no and the server keeps what it had. The second time they say yes, and
// changed waits until the server has the change. again is what makes it the second time, where that differs.
func asks(r *harness.Rig, key, question string, change, again func(), changed func() bool) {
	r.T.Helper()
	before := setting(r.T, r.Conn, key).GetValue()
	same := func(when string) {
		r.T.Helper()
		r.Advance(300 * time.Millisecond)
		if got := setting(r.T, r.Conn, key).GetValue(); got != before {
			r.T.Fatalf("%s: %s changed from %s to %s.\n%s", when, key, before, got, r.Text())
		}
	}
	change()
	r.See(question)
	same("While the question stands")
	r.Keys("esc")
	r.Gone(question)
	same("After no")
	if again == nil {
		again = change
	}
	again()
	r.See(question)
	r.Keys("y")
	r.Until("the server to change "+key, changed)
	r.Gone(question)
}

// TestAPageAsksFirst takes each way a setting changes on a page that asks: a switch, a choice, text, a number, a list, a table with its
// entries, a secret, and the way back to the default.
func TestAPageAsksFirst(t *testing.T) {
	keys := func(r *harness.Rig, all ...string) func() { return func() { r.T.Helper(); r.Keys(all...) } }
	is := func(r *harness.Rig, key, want string) func() bool {
		return func() bool { return icebath.ValueText(setting(r.T, r.Conn, key).GetValue()) == want }
	}
	for name, run := range map[string]func(t *testing.T){
		"switch": func(t *testing.T) {
			const key = "widgets.weather.enabled"
			r := asking(t, harness.Options{}, key)
			find(r, key, "Weather")
			r.Keys("enter")
			has(r, "switch")
			asks(r, key, "Lower "+key, keys(r, "space"), nil, is(r, key, "true"))
			r.Shot("asks")
		},
		"switch in the list": func(t *testing.T) {
			const key = "widgets.weather.enabled"
			r := asking(t, harness.Options{Size: harness.Small}, key)
			find(r, key, "Weather")
			r.Keys("enter")
			has(r, "switch")
			r.Keys("esc")
			has(r, "listbox")
			r.Keys("/", "end", "ctrl+u")
			r.TabTo("listbox", "Settings")
			asks(r, key, "Lower "+key, keys(r, "space"), nil, is(r, key, "true"))
		},
		"choice": func(t *testing.T) {
			const key = "approvals.mode"
			r := asking(t, harness.Options{}, key)
			find(r, key, "Mode")
			r.Keys("enter")
			has(r, "combobox")
			pick := func() {
				r.Keys("enter")
				r.See("Skip approval requests")
				r.Keys("home", "enter")
			}
			asks(r, key, "Lower "+key, pick, nil, is(r, key, "manual"))
		},
		"text": func(t *testing.T) {
			const key = "api.model_name"
			r := asking(t, harness.Options{}, key)
			find(r, key, "Model name")
			r.Keys("enter")
			has(r, "textbox")
			asks(r, key, "Lower "+key, func() { r.Type("house"); r.Keys("enter") }, func() {
				// No put back what was there, so nothing waits to be saved.
				if r.Shows("house") || r.Shows("not saved") {
					t.Fatalf("What the person said no to is still in the field:\n%s", r.Text())
				}
				has(r, "textbox")
				r.Type("house")
				r.Keys("enter")
			}, is(r, key, "house"))
			asks(r, key, "Lower "+key, func() { r.TabTo("button", "Back to the default"); r.Keys("enter") }, nil, func() bool { return !setting(t, r.Conn, key).GetChanged() })
		},
		"number": func(t *testing.T) {
			const key = "widgets.weather.refresh"
			r := asking(t, harness.Options{}, key)
			find(r, key, "Weather refresh")
			r.Keys("enter", "end", "ctrl+u")
			// A value the server refuses is no question. Its reason is on the field.
			r.Type("1")
			r.Keys("enter")
			r.See("Weather refresh takes at least 5m.")
			if r.Shows("Lower ") {
				t.Fatalf("The page asks about a value the server refuses:\n%s", r.Text())
			}
			asks(r, key, "Lower "+key, func() { r.Keys("end", "ctrl+u"); r.Type("1h"); r.Keys("enter") }, nil, is(r, key, "60"))
		},
		"list": func(t *testing.T) {
			const key = "approvals.deny"
			r := asking(t, harness.Options{}, key)
			holds := func(n int) func() bool {
				return func() bool { return len(icebath.ValueList(setting(t, r.Conn, key).GetValue())) == n }
			}
			find(r, key, "Blocked")
			r.Keys("enter")
			has(r, "textbox")
			asks(r, key, "Lower "+key, func() { r.Type("curl *"); r.Keys("enter") }, nil, holds(1))
			r.TabTo("listbox", "Blocked items")
			// Taking an item out is what the server asks about itself.
			asks(r, key, setting(t, r.Conn, key).GetConsent()[:24], keys(r, "home", "delete"), nil, holds(0))
		},
		"table": func(t *testing.T) {
			const key = "peers.list"
			r := asking(t, harness.Options{}, key)
			find(r, key, "Connections")
			r.Keys("enter")
			has(r, "button")
			r.Keys("enter")
			r.See("Remote icebath server URL.")
			r.Type("home")
			r.Keys("tab")
			r.Type("http://127.0.0.1:1")
			asks(r, key, "Lower "+key, keys(r, "enter"), nil, func() bool { return len(table(r, key)) == 1 })
			r.Gone("Remote icebath server URL.")
			has(r, "listbox Connections entries")
			r.Keys("enter")
			has(r, "listbox home")
			r.Keys("e")
			r.See("Rename home")
			r.Keys("end", "ctrl+u")
			r.Type("cabin")
			asks(r, key, "Lower "+key, keys(r, "enter"), nil, func() bool { return table(r, key)["cabin"] != nil })
			r.Gone("Rename home")
			r.TabTo("listbox", "Connections entries")
			r.Until("the renamed entry", func() bool { return r.Shows("cabin") })
			r.Keys("enter")
			r.See("/ cabin")
			// The removal asks by itself, and what the page has to say is part of it.
			asks(r, key, "The page asks. It becomes map[]", keys(r, "x"), nil, func() bool { return len(table(r, key)) == 0 })
		},
		"secret": func(t *testing.T) {
			const key = "server.token"
			r := asking(t, harness.Options{}, key)
			find(r, key, "Password")
			r.Keys("enter")
			has(r, "textbox")
			set := func(want bool) func() bool {
				return func() bool { return (icebath.ValueText(setting(t, r.Conn, key).GetValue()) != "") == want }
			}
			asks(r, key, "Lower "+key, func() { r.Type("hunter22222"); r.Keys("enter") }, nil, set(true))
			asks(r, key, "Remove Password?", func() { r.TabTo("button", "Remove the saved value"); r.Keys("enter") }, nil, set(false))
		},
		"beside": func(t *testing.T) {
			// The page asks about the provider, which the choice of a model sets with it.
			const key = "auxiliary.vision.model"
			model := harness.NewModel(t)
			r := asking(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }}, "auxiliary.vision.provider")
			find(r, key, "Model")
			r.Keys("enter")
			has(r, "combobox")
			pick := func() {
				r.Keys("enter")
				r.Until("the models", func() bool { return r.Shows("Filter, or type a value") })
				r.Keys("down", "enter")
			}
			asks(r, key, "Lower auxiliary.vision.provider", pick, nil, func() bool { return icebath.ValueText(setting(t, r.Conn, key).GetValue()) != "" })
		},
		"the server's words win": func(t *testing.T) {
			const key = "relay.enabled"
			r := asking(t, harness.Options{}, key)
			words := setting(t, r.Conn, key).GetConsent()[:24]
			find(r, key, "Enabled")
			r.Keys("enter")
			has(r, "switch")
			ask := func() {
				r.Keys("space")
				r.See(words)
				if strings.Contains(r.Text(), "The page asks") {
					t.Fatalf("Two questions in one:\n%s", r.Text())
				}
			}
			asks(r, key, words, ask, nil, is(r, key, "true"))
			// Turning it off takes no consent of the server's, so the page asks.
			asks(r, key, "Lower "+key, keys(r, "space"), nil, is(r, key, "false"))
		},
	} {
		t.Run(name, run)
	}
}
