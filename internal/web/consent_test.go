package web

import (
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// refusesFirst waits for the question about a setting, sees that it has the words of the server, and that neither Enter nor Esc says yes.
func (r *rig) refusesFirst(again func(), title, words string, unchanged func() bool) {
	r.t.Helper()
	for _, key := range []string{"Escape", "Enter"} {
		again()
		r.Until("the question", inDialog+`?.innerText.includes(`+"`"+title+"`"+`) && document.activeElement.innerText.startsWith('Cancel')`)
		if !r.Shows(words) {
			r.t.Errorf("The question does not have the server's words: %s", words)
		}
		r.Press(key)
		r.Until("no question", `!`+inDialog)
		r.still()
		if !unchanged() {
			r.t.Fatalf("%s on the question changed the setting.", key)
		}
	}
}

// TestTheServerSaysWhatAsks turns every switch on whose turning on needs a yes, wherever it can be turned.
func TestTheServerSaysWhatAsks(t *testing.T) {
	r := open(t, options{Path: "general"})
	r.Allow("400", "412")
	r.Until("the settings", `shown('.set')`)
	r.Press("Escape")
	asking := 0
	for _, s := range ask(r, configv1connect.NewConfigServiceClient(r.Conn).List, &configv1.ListRequest{}).GetSettings() {
		if s.GetConsent() == "" || s.GetCustom() || s.GetInternal() {
			continue
		}
		asking++
		key, words := s.GetKey(), strings.Fields(s.GetConsent())
		off := func() bool { return value(r, key) == "false" }
		title := "Turn on " + s.GetTitle() + "?"
		// On its row, and in its editor.
		r.setting(key)
		r.refusesFirst(func() { r.Press("Space") }, title, strings.Join(words[:3], " "), off)
		r.Press("Tab")
		r.Until("the switch in the editor", `document.activeElement.closest('.ed')`)
		r.refusesFirst(func() { r.Press("Space") }, title, strings.Join(words[:3], " "), off)
		r.Press("Space")
		r.Until("the question", inDialog)
		r.Reach("Turn on")
		r.Press("Enter")
		r.has(key, "true")

		// Turning it off asks nothing. Taking that back turns it on, so it asks.
		r.setting(key)
		r.Press("Space")
		r.has(key, "false")
		r.Until("the page with the answer", row(key)+`.querySelector('.sw').getAttribute('aria-checked') === 'false'`)
		r.Press("Ctrl+Z")
		r.Until("the question of the undo", inDialog+`?.innerText.includes(`+"`"+title+"`"+`)`)
		r.Press("Escape")
		r.Until("no question", `!`+inDialog)
		if !off() {
			t.Errorf("%s was turned on without a yes.", key)
		}
	}
	if asking == 0 {
		t.Fatal("No setting of the server asks any more, so this shows nothing.")
	}
}

// TestASwitchThatAsksWhenItIsTurnedOff answers a save the way the server does for a switch whose turning off takes a protection away.
func TestASwitchThatAsksWhenItIsTurnedOff(t *testing.T) {
	const key = "gateway.slack.reactions"
	r := open(t, options{Path: "general"})
	r.Allow("400", "412")
	r.Eval(`(() => {
		const real = window.fetch
		window.fetch = (url, init) => {
			if (!String(url).endsWith('ConfigService/SetAll')) return real(url, init)
			const { values, consented } = JSON.parse(init.body)
			if (consented || !values.some(v => v.key === '`+key+`' && v.value === 'false')) return real(url, init)
			return Promise.resolve(new Response(JSON.stringify({ code: 'failed_precondition', message: 'Nobody checks it any more.', details: [{ type: 'config_consent', value: '' }] }), { status: 400, headers: { 'Content-Type': 'application/json' } }))
		}
	})()`, nil)
	r.setting(key)
	r.refusesFirst(func() { r.Press("Space") }, "Turn off Reactions?", "Nobody checks it any more.", func() bool { return value(r, key) == "true" })
	r.Press("Space")
	r.Until("the question", inDialog)
	r.Reach("Turn off")
	r.Press("Enter")
	r.has(key, "false")
	// The other way asks nothing.
	r.Press("Space")
	r.has(key, "true")
}

// TestDeleteAsksBeforeASecretGoes takes a secret and a table back to their defaults with the key on their rows.
func TestDeleteAsksBeforeASecretGoes(t *testing.T) {
	r := open(t, options{Path: "general", Prepare: func(r *rig) {
		client := configv1connect.NewConfigServiceClient(r.Conn)
		ask(r, client.Set, &configv1.SetRequest{Key: "terminal.sudo_password", Value: "hunter22222"})
		ask(r, client.Set, &configv1.SetRequest{Key: "agent.reasoning_overrides", Value: `{"model-a": "high"}`})
	}})
	for _, s := range []struct{ key, words, yes string }{
		{"terminal.sudo_password", "cannot be shown or brought back", "Remove"},
		{"agent.reasoning_overrides", "The entry in it is removed.", "Put it back"},
	} {
		r.setting(s.key)
		was := value(r, s.key)
		r.refusesFirst(func() { r.Press("Delete") }, "?", s.words, func() bool { return value(r, s.key) == was })
		r.Press("Delete")
		r.Until("the question", inDialog)
		r.Reach(s.yes)
		r.Press("Enter")
		r.Eventually("the default of "+s.key, func() bool { return value(r, s.key) != was })
	}
}
