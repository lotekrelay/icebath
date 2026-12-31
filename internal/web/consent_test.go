package web

import (
	"slices"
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

// consenting are the settings of the server that ask before a change of one kind, of those a person changes in a form.
func consenting(r *rig, kind configv1.Kind, when ...configv1.ConsentWhen) []*configv1.Setting {
	var out []*configv1.Setting
	for _, s := range ask(r, configv1connect.NewConfigServiceClient(r.Conn).List, &configv1.ListRequest{}).GetSettings() {
		if s.GetConsent() != "" && slices.Contains(when, s.GetConsentWhen()) && s.GetKind() == kind && !s.GetCustom() && !s.GetInternal() && !s.GetSecret() && s.GetLocked() == "" && s.GetCoveredBy() == "" && s.GetEntryOf() == "" {
			out = append(out, s)
		}
	}
	return out
}

// firstWords are enough of a consent to know it on the page, whatever breaks its lines.
func firstWords(s *configv1.Setting) string {
	return strings.Join(strings.Fields(s.GetConsent())[:3], " ")
}

// TestTheServerSaysWhatAsks turns switches the way that needs a yes, on and off, wherever they can be turned.
func TestTheServerSaysWhatAsks(t *testing.T) {
	r := open(t, options{Path: "general"})
	r.Allow("400", "412")
	r.Until("the settings", `shown('.set')`)
	r.Press("Escape")
	for _, way := range []struct {
		when          configv1.ConsentWhen
		from, to, yes string
	}{{configv1.ConsentWhen_CONSENT_WHEN_ON, "false", "true", "Turn on"}, {configv1.ConsentWhen_CONSENT_WHEN_OFF, "true", "false", "Turn off"}} {
		found := 0
		for _, s := range consenting(r, configv1.Kind_KIND_TOGGLE, way.when) {
			// Two of each direction show it. The server has dozens.
			if found == 2 || s.GetValue() != way.from {
				continue
			}
			found++
			key, title := s.GetKey(), way.yes+" "+s.GetTitle()+"?"
			still := func() bool { return value(r, key) == way.from }
			// On its row, and in its editor.
			r.setting(key)
			r.refusesFirst(func() { r.Press("Space") }, title, firstWords(s), still)
			r.Press("Tab")
			r.Until("the switch in the editor", `document.activeElement.closest('.ed')`)
			r.refusesFirst(func() { r.Press("Space") }, title, firstWords(s), still)
			r.Press("Space")
			r.Until("the question", inDialog)
			r.Reach(way.yes)
			r.Press("Enter")
			r.has(key, way.to)

			// The other way asks nothing. Taking that back is the way that asks again.
			r.setting(key)
			r.Press("Space")
			r.has(key, way.from)
			r.Until("the page with the answer", row(key)+`.querySelector('.sw').getAttribute('aria-checked') === '`+way.from+`'`)
			r.Press("Ctrl+Z")
			r.Until("the question of the undo", inDialog+`?.innerText.includes(`+"`"+title+"`"+`)`)
			r.Press("Escape")
			r.Until("no question", `!`+inDialog)
			if !still() {
				t.Errorf("%s was changed without a yes.", key)
			}
		}
		if found == 0 {
			t.Errorf("No switch of the server asks before it is turned to %s any more, so this shows nothing.", way.to)
		}
	}
}

// TestAFieldThatAsks types a value that needs a yes. A no puts the old value back into the field, so leaving the field asks nothing again.
func TestAFieldThatAsks(t *testing.T) {
	r := open(t, options{Path: "general"})
	r.Allow("400", "412")
	r.Until("the settings", `shown('.set')`)
	r.Press("Escape")
	fields := consenting(r, configv1.Kind_KIND_TEXT, configv1.ConsentWhen_CONSENT_WHEN_CHANGED, configv1.ConsentWhen_CONSENT_WHEN_FILLED)
	at := slices.IndexFunc(fields, func(s *configv1.Setting) bool {
		return s.GetPath() == nil && s.GetPicker() == nil && strings.Contains(s.GetConsent(), "address")
	})
	if at < 0 {
		t.Fatal("No address asks before it changes any more, so this shows nothing.")
	}
	s := fields[at]
	key, was, title := s.GetKey(), s.GetValue(), "Change "+s.GetTitle()+"?"
	const address = "https://updates.example/feed"
	r.setting(key)
	r.Press("Tab")
	r.Until("the field", `document.activeElement.matches('.ed input')`)
	r.refusesFirst(func() { r.Clear(); r.Type(address); r.Press("Enter") }, title, firstWords(s), func() bool { return value(r, key) == was })
	r.Until("the old value in the field", `document.activeElement.matches('.ed input') && !document.activeElement.value.includes('updates.example')`)
	r.Press("Tab")
	r.still()
	r.Until("no question for leaving it", `!`+inDialog)
	r.setting(key)
	r.Press("Tab")
	r.Clear()
	r.Type(address)
	r.Press("Enter")
	r.Until("the question", inDialog)
	r.Reach("Change it")
	r.Press("Enter")
	r.Eventually("the new address", func() bool { return strings.Contains(value(r, key), "updates.example") })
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
		ask(r, client.Set, &configv1.SetRequest{Key: "terminal.sudo_password", Value: "hunter22222", Consented: true})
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
