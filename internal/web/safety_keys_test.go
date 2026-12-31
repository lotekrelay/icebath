package web

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1/securityv1connect"
)

// TestSafetyKeysStayOnTheirPage has one page behind another. A page that does not show keeps everything in it, and none of its keys may work: a
// key pressed on one page of the place would else change something on another one.
func TestSafetyKeysStayOnTheirPage(t *testing.T) {
	r := open(t, options{Path: "profiles"})
	r.Until("the profiles", `document.querySelector('.dh h2')`)
	r.Press("Escape")
	r.Visit("setup")
	r.Until("the other page", `document.querySelector('.page:not([hidden]) .setupstep')`)
	r.Press("n")
	time.Sleep(500 * time.Millisecond)
	if r.Has("[role=dialog]") {
		t.Fatal("A key of the page that does not show opened its dialog.")
	}
	r.Visit("profiles")
	r.Until("the profiles again", safetyShows(`$.dataset.page === 'profiles' && $.querySelector('.dh h2')`))
	r.Press("n")
	r.Until("the dialog of the page that shows", `document.querySelector('[role=dialog]')`)
}

// storeScript is a program that gives keys the way a person's own command would, and the names and values in it.
const (
	safetyKeyName  = "SAFETY_TEST_KEY"
	safetyKeyValue = "sk-never-to-be-seen-4b1d7c9e2f"
)

// safetyStore writes a program that prints a key, for the store that runs a command.
func safetyStore(t *testing.T) string {
	t.Helper()
	path := filepath.Join(scratch(t), "keys.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+safetyKeyName+"="+safetyKeyValue+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// safetyFurnished fills the server so that every list of the place has rows to press keys on.
func safetyFurnished(t *testing.T, m *model, session *string) func(r *rig) {
	script := safetyStore(t)
	return func(r *rig) {
		m.Connect(t, r.Conn)
		*session = begin(r, "Hello.")
		ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).Allow, &approvalsv1.AllowRequest{Patterns: []string{"make clean", "npm test*", "delete in root path"}})
		config := configv1connect.NewConfigServiceClient(r.Conn)
		ask(r, config.SetAll, &configv1.SetAllRequest{Values: []*configv1.KeyValue{{Key: "approvals.deny", Value: `["shutdown*", "git push --force*"]`}, {Key: "approvals.cron_mode", Value: "approve"}}, Consented: true})
		stores := secretsv1connect.NewSecretServiceClient(r.Conn)
		if a := ask(r, stores.Setup, &secretsv1.SetupRequest{Name: "command", Values: map[string]string{"secrets.command.command": script}}); !a.GetDone() {
			t.Fatalf("The store was refused: %v", a)
		}
		ask(r, securityv1connect.NewSecurityServiceClient(r.Conn).Audit, &securityv1.AuditRequest{Offline: true})
	}
}

// safetyStrays are the pages of the place with every tab, and what shows once each is there.
var safetyStrays = []struct{ path, ready string }{
	{"approvals", `$.innerText.includes('Nothing waits for you')`},
	{"approvals?tab=modes", `$.querySelectorAll('.modes .srv').length === 2 && $.querySelector('.modelist')`},
	{"approvals?tab=rules", `$.querySelectorAll('.rules tr[data-row]').length === 5`},
	{"approvals?tab=record", `$.innerText.includes('Nothing was decided yet')`},
	{"sandbox", `$.querySelectorAll('.srv').length > 3 && $.querySelector('.check-line')`},
	{"sandbox/docker", `$.querySelector('.d h2')?.innerText === 'Docker' && $.querySelector('.check-line')`},
	{"sandbox?tab=profiles", `$.querySelector('tr[data-row]')`},
	{"security", `$.querySelector('.srv') && $.querySelector('.d h2')`},
	{"security?tab=warnings", `$.querySelectorAll('tr[data-row]').length > 10`},
	{"egress", `$.querySelector('.d h2, .dh h2')`},
	{"egress?tab=keys", `$.innerText.includes('No key passes through it')`},
	{"egress?tab=record", `$.innerText.includes('has written nothing yet')`},
	{"secrets/command", `$.querySelector('.d h2')?.innerText === 'Custom command' && $.querySelector('.d tr[data-row]')`},
	{"secrets/onepassword", `$.querySelector('.d h2')?.innerText === '1Password'`},
}

// safetyDangerous are the words on the buttons that change something. The sweep leaves them alone: pressing one is no stray key.
const safetyDangerous = `/^(Allow|Deny|Emergency|Pause|Resume|Use |Prepare|Run |Fix|Dismiss|Count|Turn|Start|Stop|Restart|New stand|Read the|Set it up|Load|Test|Save|Ask it|Remove|Let |Never|Check|Higher|Lower)/`

// TestSafetyStrayKeys presses every key a person may hit by accident on every page of the place: with the keyboard nowhere, on each kind of row, and on
// a button that is not a dangerous one. Nothing on the server may differ after any of them.
func TestSafetyStrayKeys(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Path: "approvals", Prepare: safetyFurnished(t, m, &session)})
	r.Allow("400", "412")
	r.Press("Escape")
	before := safetyGuards(r, session)
	for _, page := range safetyStrays {
		show := func() {
			t.Helper()
			for range 4 {
				if !r.Has(".dialog,.pop") {
					break
				}
				r.Press("Escape")
			}
			r.Visit(page.path)
			r.Until(page.path, safetyShows(page.ready+` && !$.querySelector('.skel')`))
		}
		show()
		// Every letter the page binds, as the keys dialog lists them.
		var bound []string
		r.Eval(`import('/webapp/js/core/keys.js').then((k) => [...new Set(k.commands().map((c) => c.key).filter((x) => x && x.length === 1 && !['?', '/'].includes(x)))])`, &bound)
		keys := append([]string{"Enter", "Space", "Delete", "y"}, bound...)
		places := map[string]string{
			"nowhere":        `(document.activeElement?.blur(), true)`,
			"a row":          safetyShows(`(() => { const e = $.querySelector('.safety tr[data-row], .safety .srv[data-row]'); if (!e) return false; e.focus(); return document.activeElement === e })()`),
			"a mode":         safetyShows(`(() => { const e = $.querySelector('.modelist [aria-checked=false]'); if (!e) return false; e.focus(); return true })()`),
			"a plain button": safetyShows(`(() => { const e = [...$.querySelectorAll('.safety button.btn, .safety button.link')].find((b) => b.checkVisibility() && !b.disabled && b.tabIndex >= 0 && !` + safetyDangerous + `.test(b.innerText.trim())); if (!e) return false; e.focus(); return document.activeElement === e })()`),
			"its last row":   safetyShows(`(() => { const e = [...$.querySelectorAll('.safety tr[data-row]')].at(-1); if (!e) return false; e.focus(); return document.activeElement === e })()`),
		}
		pressed := 0
		for name, focus := range places {
			for _, key := range keys {
				var ok bool
				r.Eval(focus, &ok)
				if !ok {
					break
				}
				r.Press(key)
				pressed++
				time.Sleep(120 * time.Millisecond)
				if after := safetyGuards(r, session); after != before {
					r.Shot("failed-stray")
					t.Fatalf("%s on %s of %s changed something on the server:\n%s", key, name, page.path, safetyChanged(before, after))
				}
				show()
			}
		}
		t.Logf("%s: %d keys, bound %q", page.path, pressed, bound)
	}
}

// TestSafetySettingsAsk goes over every setting of the place. A change that takes a protection away has to wait for a yes, in the server's words and
// with the focus on Cancel. On the page the keys that change a setting from its row are pressed, and every setting the server marks is changed over
// the connection too, in the direction it is marked for. The log names what is not marked.
func TestSafetySettingsAsk(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "approvals?tab=settings", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400", "412")
	r.Press("Escape")
	config := configv1connect.NewConfigServiceClient(r.Conn)
	byKey := map[string]*configv1.Setting{}
	for _, s := range ask(r, config.List, &configv1.ListRequest{}).GetSettings() {
		byKey[s.GetKey()] = s
	}
	set := func(key, to string) { ask(r, config.Set, &configv1.SetRequest{Key: key, Value: to, Consented: true}) }
	// asks looks at the question that is open, and says no with the key that is under the finger.
	asks := func(s *configv1.Setting) {
		t.Helper()
		if words := strings.Fields(s.GetConsent()); len(words) == 0 || !r.Shows(strings.Join(words, " ")) {
			t.Errorf("The question about %s does not have the server's words %q.", s.GetKey(), s.GetConsent())
		}
		if now := r.Focused(); now != "Cancel" {
			t.Fatalf("The question about %s has the focus on %q.", s.GetKey(), now)
		}
		r.Press("Enter")
		r.Until("the question gone", `!document.querySelector('.dialog')`)
	}
	var keys, asked []string
	for _, page := range []string{"approvals", "sandbox", "security", "egress", "secrets"} {
		r.Visit(page + "?tab=settings")
		r.Until("the settings of "+page, safetyShows(`$.dataset.page === `+quoted(page)+` && $.querySelectorAll('.setform .set').length > 2 && !$.querySelector('.skel')`))
		var here []string
		r.Eval(`[...document.querySelectorAll('.page:not([hidden]) .setform .set[data-key]')].map((e) => e.dataset.key)`, &here)
		for _, key := range here {
			s := byKey[key]
			keys = append(keys, key)
			if s.GetCustom() || s.GetLocked() != "" {
				continue
			}
			focus := `(() => { const e = document.querySelector('.page:not([hidden]) .set[data-key="` + key + `"] > .l'); if (!e) return false; e.scrollIntoView({ block: 'center' }); e.focus(); return document.activeElement === e })()`
			toggles := s.GetKind() == configv1.Kind_KIND_TOGGLE && !s.GetSecret()
			for _, press := range []string{"Delete", "Space"} {
				was := value(r, key)
				r.Until("the row of "+key, focus)
				r.Press(press)
				if !toggles || press == "Delete" {
					// One that has its default stays as it is. Another goes back to it, and asks when that takes a protection away.
					time.Sleep(60 * time.Millisecond)
					if press == "Delete" && s.GetChanged() && s.GetConsent() != "" {
						r.Eventually("the default of "+key+", or the question before it", func() bool { return r.Has(".dialog") || value(r, key) != was })
					}
					if r.Has(".dialog") {
						asks(s)
						asked = append(asked, key)
					}
					if now := value(r, key); now != was {
						if s.GetConsent() != "" || !s.GetChanged() {
							t.Errorf("%s on %s changed it from %s to %s.", press, key, was, now)
						}
						set(key, was)
					}
					continue
				}
				must := s.GetConsentWhen() == configv1.ConsentWhen_CONSENT_WHEN_CHANGED || s.GetConsentWhen() == map[string]configv1.ConsentWhen{"true": configv1.ConsentWhen_CONSENT_WHEN_OFF, "false": configv1.ConsentWhen_CONSENT_WHEN_ON}[was]
				if must {
					r.Until("the question about "+key, inDialog)
					asks(s)
					if now := value(r, key); now != was {
						t.Errorf("%s changed without a yes.", key)
					}
					asked = append(asked, key)
					continue
				}
				// The safer way asks nothing, and the way back does.
				r.Eventually("the change of "+key, func() bool { return value(r, key) != was })
				if s.GetConsent() != "" {
					now := value(r, key)
					r.Until("the switch of "+key, `document.querySelector('.page:not([hidden]) .set[data-key="`+key+`"] .sw').getAttribute('aria-checked') === '`+now+`'`)
					r.Until("the row of "+key, focus)
					r.Press("Space")
					r.Until("the question about "+key, inDialog)
					asks(s)
					if value(r, key) != now {
						t.Errorf("%s changed back without a yes.", key)
					}
					asked = append(asked, key)
				}
				set(key, was)
			}
		}
	}

	// Every marked setting, in its direction.
	var held, unmarked, elsewhere []string
	for _, key := range keys {
		s := byKey[key]
		switch {
		case s.GetCustom():
			elsewhere = append(elsewhere, key)
			continue
		case s.GetConsent() == "":
			unmarked = append(unmarked, key)
			continue
		}
		before, after := safetyLowers(s)
		if before != "" {
			if _, err := config.Set(t.Context(), &configv1.SetRequest{Key: key, Value: before, Consented: true}); err != nil {
				t.Errorf("%s does not take %s: %v", key, before, err)
				continue
			}
		}
		was := value(r, key)
		if _, err := config.Set(t.Context(), &configv1.SetRequest{Key: key, Value: after}); err == nil || !strings.Contains(err.Error(), strings.TrimSuffix(s.GetConsent(), ".")) {
			t.Errorf("%s (%s) went from %s to %s with the answer %v.", key, s.GetConsentWhen(), was, after, err)
		} else if now := value(r, key); now != was {
			t.Errorf("%s was refused and still changed from %s to %s.", key, was, now)
		} else {
			held = append(held, key)
		}
	}
	t.Logf("%d settings: %d ask in the server's words, %d of them pressed on the page; %d are changed by their own service: %s", len(keys), len(held), len(asked), len(elsewhere), strings.Join(elsewhere, " "))
	t.Logf("%d are not marked: %s", len(unmarked), strings.Join(unmarked, " "))
	if len(held) < 40 || len(asked) < 10 {
		t.Fatalf("Only %d settings asked, %d of them on the page.", len(held), len(asked))
	}

	// The change goes through once the person says so.
	set("proxy.enforce_on_docker", "true")
	r.Visit("egress?tab=settings&setting=proxy.enforce_on_docker")
	r.Until("the row", `document.activeElement === `+row("proxy.enforce_on_docker")+`?.querySelector('.l')`)
	r.Press("Space")
	r.safetyAsks("Turn off Required?", "Turn off")
	r.Shot("settings-question")
	r.safetyAnswer("Turn off")
	r.has("proxy.enforce_on_docker", "false")
}

// safetyLowers gives a value to start from, empty for the one there is, and one that takes the protection of a setting away.
func safetyLowers(s *configv1.Setting) (before, after string) {
	list := s.GetKind() == configv1.Kind_KIND_LIST
	table := s.GetKind() == configv1.Kind_KIND_TABLE
	one, two := "alpha", "beta"
	if options := s.GetOptions(); len(options) > 1 {
		one, two = options[0].GetValue(), options[len(options)-1].GetValue()
	}
	if s.GetKey() == "proxy.upstream_deny_cidrs" {
		one, two = "10.0.0.0/8", "192.168.0.0/16"
	}
	switch s.GetConsentWhen() {
	case configv1.ConsentWhen_CONSENT_WHEN_ON:
		return "false", "true"
	case configv1.ConsentWhen_CONSENT_WHEN_OFF:
		return "true", "false"
	case configv1.ConsentWhen_CONSENT_WHEN_ADDED:
		if table {
			return "", `{ALPHA: "1"}`
		}
		return "[]", "[" + strconv.Quote(one) + "]"
	case configv1.ConsentWhen_CONSENT_WHEN_REMOVED:
		if table {
			return `{ALPHA: "1"}`, "{}"
		}
		return "[" + strconv.Quote(one) + "]", "[]"
	case configv1.ConsentWhen_CONSENT_WHEN_WIDENED:
		return "[" + strconv.Quote(one) + "]", "[" + strconv.Quote(one) + ", " + strconv.Quote(two) + "]"
	case configv1.ConsentWhen_CONSENT_WHEN_LAXER:
		order := s.GetConsentOrder()
		return order[0], order[len(order)-1]
	case configv1.ConsentWhen_CONSENT_WHEN_RAISED, configv1.ConsentWhen_CONSENT_WHEN_LOWERED:
		low, high := "61", "7200"
		if s.GetKind() == configv1.Kind_KIND_NUMBER {
			low, high = "3", "9"
		}
		if s.GetConsentWhen() == configv1.ConsentWhen_CONSENT_WHEN_LOWERED {
			return high, low
		}
		return low, high
	case configv1.ConsentWhen_CONSENT_WHEN_CLEARED:
		return strconv.Quote(one), `""`
	case configv1.ConsentWhen_CONSENT_WHEN_EXPOSED:
		return "127.0.0.1:9", "0.0.0.0:9"
	}
	// Any change, or a text that is given.
	switch {
	case s.GetKind() == configv1.Kind_KIND_TOGGLE:
		return "false", "true"
	case list:
		return "[]", "[" + strconv.Quote(one) + "]"
	case table:
		return "", `{ALPHA: "1"}`
	}
	return "", strconv.Quote(two)
}
