package web

import (
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	guidancev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1/securityguidancev1connect"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1/securityv1connect"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
)

// TestSafetySandbox reads where commands run, prepares a place that is not set up, and switches to another one and back.
func TestSafetySandbox(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "sandbox", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400", "412")
	r.Press("Escape")
	places := terminalv1connect.NewBackendServiceClient(r.Conn)
	inUse := func() string {
		for _, b := range ask(r, places.Backends, &terminalv1.BackendsRequest{}).GetBackends() {
			if b.GetSelected() {
				return b.GetName()
			}
		}
		return ""
	}
	r.Until("the places", safetyShows(`$.querySelector('.d h2')?.innerText === 'This computer' && $.querySelector('.srv .st.on')?.innerText === 'in use'`))
	r.Until("what the place means", safetyShows(`$.querySelector('.d .facts').innerText.includes('No')`))
	r.Shot("sandbox")

	// One that lacks a key says so in the server's words, with the way to the setting, and a preparation fails with its reason.
	r.Visit("sandbox/modal")
	r.Until("what is missing", safetyShows(`$.querySelector('.d h2')?.innerText === 'Modal' && $.innerText.includes('No Modal token is set in settings')`))
	r.Reach("Prepare it")
	r.Press("Enter")
	r.Until("the failure", safetyShows(`$.querySelector('.d .outcome.bad')?.innerText.includes('Modal')`))
	r.Shot("sandbox-prepare-failed")
	r.Reach("Set it")
	r.Press("Enter")
	r.Until("the setting", `document.activeElement === `+row("terminal.modal.token_id")+`?.querySelector('.l')`)

	// The one that is not set up either is chosen all the same or refused: the page shows which, as the server says it.
	r.Visit("sandbox/ssh")
	r.Until("the place", safetyShows(`$.querySelector('.d h2')?.innerText === 'SSH' && $.querySelector('.check-line') && !$.querySelector('.skel')`))
	r.Reach("Use it")
	r.Press("Enter")
	r.safetyAsks("Run commands on SSH?", "Run them there")
	r.Shot("sandbox-question")
	r.Press("Enter")
	r.Until("the question gone", `!document.querySelector('.dialog')`)
	if now := inUse(); now != "local" {
		t.Fatalf("Enter alone moved the commands to %q.", now)
	}
	r.Reach("Use it")
	r.Press("Enter")
	r.safetyAsks("Run commands on SSH?", "Run them there")
	r.safetyAnswer("Run them there")
	r.Until("the answer", safetyShows(`$.querySelector('.d .outcome')?.innerText.length > 10`))
	r.Shot("sandbox-used")
	var bad bool
	r.Eval(safetyShows(`!!$.querySelector('.d .outcome.bad')`), &bad)
	if now := inUse(); bad != (now == "local") {
		t.Fatalf("The page says it failed: %v. The server uses %q.", bad, now)
	}
	if !bad {
		r.Until("the mark on the page", safetyShows(`$.querySelector('.srv[aria-current] .st').innerText === 'in use'`))
		r.Visit("sandbox/local")
		r.Until("the place", safetyShows(`$.querySelector('.d h2')?.innerText === 'This computer' && !$.querySelector('.skel')`))
		r.Reach("Use it")
		r.Press("Enter")
		r.safetyAsks("Run commands on This computer?", "Run them there")
		r.safetyAnswer("Run them there")
		r.Eventually("the first place again", func() bool { return inUse() == "local" })
	}
	r.safetyTab("Profiles")
	r.Until("what each profile uses", safetyShows(`$.querySelector('tr[data-row]')?.innerText.includes('This computer')`))
	r.Shot("sandbox-profiles")
}

// TestSafetySecurity runs the check to its end, applies a fix, dismisses a finding and restores it.
func TestSafetySecurity(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "security", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).SetAll, &configv1.SetAllRequest{Values: []*configv1.KeyValue{{Key: "approvals.cron_mode", Value: "approve"}, {Key: "approvals.unattended_mode", Value: "approve"}, {Key: "tools.redact_secrets", Value: "false"}}, Consented: true})
	}})
	r.Press("Escape")
	audit := securityv1connect.NewSecurityServiceClient(r.Conn)
	report := func() *securityv1.Report {
		return ask(r, audit.Report, &securityv1.ReportRequest{}).GetReport()
	}
	r.See("This profile was never checked")
	r.Shot("security-never")
	r.Reach("Stay offline")
	r.Press("Space")
	r.Press("r")
	r.Within(2*time.Minute, "the findings", safetyShows(`$.querySelectorAll('.srv').length > 1 && $.querySelector('.outcome')`))
	r.Shot("security")
	if len(report().GetFindings()) < 2 || len(report().GetChecks()) < 50 {
		t.Fatalf("The server's report has %d findings of %d checks.", len(report().GetFindings()), len(report().GetChecks()))
	}
	r.See("were left out")

	var id string
	for _, f := range report().GetFindings() {
		if strings.HasPrefix(f.GetId(), "approvals.unattended") {
			id = f.GetId()
			break
		}
	}
	if id == "" {
		t.Fatalf("The check did not find the unattended runs: %v", report().GetFindings())
	}
	r.Visit("security/" + id)
	r.Until("the finding", safetyShows(`$.querySelector('.srv[aria-current] b') && $.querySelector('.d h2').innerText === $.querySelector('.srv[aria-current] b').innerText && $.querySelector('.d').innerText.includes('What icebath can do')`))
	r.Shot("security-finding")
	r.Reach("Fix it")
	r.Press("Enter")
	r.safetyAsks("Fix ", "Fix it")
	r.Until("what it does", inDialog+`.innerText.includes('to Deny.')`)
	r.Shot("security-fix-question")
	r.safetyAnswer("Fix it")
	r.Eventually("the fix", func() bool {
		for _, f := range report().GetFindings() {
			if f.GetId() == id {
				return false
			}
		}
		return true
	})
	r.Until("what the server did", safetyShows(`$.querySelector('.outcome.good')?.innerText.length > 5`))
	r.Shot("security-fixed")

	first := report().GetFindings()[0]
	r.Visit("security/" + first.GetId())
	r.Until("another finding", safetyShows(`$.querySelector('.d h2')?.innerText === `+quoted(first.GetTitle())))
	r.Reach("Dismiss it")
	r.Press("Enter")
	r.safetyAsks("Dismiss ", "Dismiss it")
	r.safetyAnswer("Dismiss it")
	dismissed := func() bool {
		for _, f := range report().GetFindings() {
			if f.GetId() == first.GetId() {
				return f.GetDismissed()
			}
		}
		return false
	}
	r.Eventually("the dismissal", dismissed)
	r.Until("the way back", safetyShows(`[...$.querySelectorAll('.d .btn')].some((b) => b.innerText.startsWith('Count it again'))`))
	r.Reach("Count it again")
	r.Press("Enter")
	r.Eventually("it counts", func() bool { return !dismissed() })
}

// TestSafetyWarnings turns a pattern off and on, and scans a text.
func TestSafetyWarnings(t *testing.T) {
	r := open(t, options{Path: "security?tab=warnings"})
	r.Allow("400")
	r.Press("Escape")
	guidance := securityguidancev1connect.NewSecurityGuidanceServiceClient(r.Conn)
	first := func() *guidancev1.Rule {
		return ask(r, guidance.Status, &guidancev1.StatusRequest{}).GetRules()[0]
	}
	r.Until("the patterns", safetyShows(`$.querySelectorAll('tr[data-row]').length > 10`))
	r.Shot("warnings")
	for _, on := range []bool{false, true} {
		r.Eval(`document.querySelector('.page:not([hidden]) tr[data-row]').focus()`, nil)
		r.Until("the key of the row", `import('/webapp/js/core/keys.js').then((k) => k.commands().some((c) => c.key === 't'))`)
		r.Press("t")
		yes := map[bool]string{false: "Turn it off", true: "Turn it on"}[on]
		r.Until("the question", inDialog)
		if !on {
			r.safetyAsks("Turn ", yes)
			r.See("The agent is no longer warned about these patterns.")
		}
		r.safetyAnswer(yes)
		r.Eventually("the pattern", func() bool { return first().GetOn() == on })
		r.Until("the switch", safetyShows(`$.querySelector('tr[data-row] .sw').getAttribute('aria-checked') === '`+map[bool]string{false: "false", true: "true"}[on]+`'`))
	}
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("s")
	r.Until("the dialog", inDialog)
	r.Eval(`document.querySelector('.dialog [role=radio]').focus()`, nil)
	r.Press("ArrowRight", "Space")
	r.Until("the text field", `document.querySelector('.dialog textarea')`)
	r.Eval(`document.querySelector('.dialog textarea').focus()`, nil)
	r.Type("const { exec } = require('child_process'); exec('ls ' + name)")
	r.Eval(`document.querySelector('.dialog input.in').focus()`, nil)
	r.Type("app.js")
	r.Press("Enter")
	r.Until("what was found", inDialog+`.querySelector('.list .line')`)
	r.Shot("warnings-scan")
}

// TestSafetyEgress turns the key proxy on as far as a computer without the network goes: the server says why it stopped, and the page shows it.
func TestSafetyEgress(t *testing.T) {
	r := open(t, options{Path: "egress"})
	r.Allow("400", "412")
	r.Press("Escape")
	r.See("Sandboxes get your real keys")
	r.Shot("egress")
	r.Reach("Turn it on")
	r.Press("Enter")
	r.Until("the choices", `document.querySelector('.dialog h2')?.innerText === 'Turn the key proxy on'`)
	r.Shot("egress-on")
	r.Reach("Turn it on")
	r.Press("Enter")
	r.Within(time.Minute, "why it did not turn on", safetyShows(`$.querySelector('.outcome.bad')?.innerText.length > 30`))
	r.Shot("egress-refused")
	if value(r, "proxy.enabled") == "true" {
		t.Fatal("The page says it failed, and the server says it is on.")
	}
}

// TestSafetySecrets sets up a store and reads what it holds. The names are there, and the value is nowhere: not in the page, its source, its fields or
// what the browser keeps.
func TestSafetySecrets(t *testing.T) {
	script := safetyStore(t)
	r := open(t, options{Path: "secrets"})
	r.Allow("400", "412")
	r.Press("Escape")
	stores := secretsv1connect.NewSecretServiceClient(r.Conn)
	source := func(name string) *secretsv1.Source {
		for _, s := range ask(r, stores.Sources, &secretsv1.SourcesRequest{}).GetSources() {
			if s.GetName() == name {
				return s
			}
		}
		return nil
	}
	clean := func(when string) {
		t.Helper()
		var found bool
		r.Eval(`(() => { const v = `+quoted(safetyKeyValue)+`; const kept = JSON.stringify([{ ...localStorage }, { ...sessionStorage }]); return document.documentElement.outerHTML.includes(v) || document.body.innerText.includes(v) || kept.includes(v) || [...document.querySelectorAll('input,textarea')].some((e) => e.value.includes(v)) })()`, &found)
		if found {
			t.Fatalf("The value of a key is in the page %s.", when)
		}
	}
	r.Until("the stores", safetyShows(`$.querySelectorAll('.srv').length === 3`))
	r.Shot("secrets")
	r.Visit("secrets/command")
	r.Until("the store", safetyShows(`$.querySelector('.d h2')?.innerText === 'Custom command'`))

	// A command that fails is refused with the dialog open and what was typed in it.
	r.Reach("Set it up")
	r.Press("Enter")
	r.Until("its form", inDialog+`?.querySelector('input.in')`)
	r.Eval(`document.querySelector('.dialog input.in').focus()`, nil)
	r.Type("exit 3")
	r.Press("Enter")
	r.safetyAsks("Turn Custom command on with this?", "Set it up")
	r.safetyAnswer("Set it up")
	r.Within(time.Minute, "the refusal", `document.querySelector('.dialog .outcome.bad')?.innerText.length > 10 && document.querySelector('.dialog input.in').value === 'exit 3'`)
	r.Shot("secrets-refused")
	if source("command").GetEnabled() {
		t.Fatal("A store that was refused is on.")
	}
	r.Eval(`document.querySelector('.dialog input.in').focus()`, nil)
	r.Clear()
	r.Type(script)
	r.Press("Enter")
	r.safetyAsks("Turn Custom command on with this?", "Set it up")
	r.safetyAnswer("Set it up")
	r.Eventually("the store", func() bool { return source("command").GetEnabled() })
	r.Until("the key by its name", safetyShows(`$.querySelector('.d tr[data-row]')?.innerText.includes(`+quoted(safetyKeyName)+`)`))
	clean("after the store was set up")
	r.Shot("secrets-connected")

	r.Reach("Test it")
	r.Press("Enter")
	r.Until("the result of the test", safetyShows(`$.querySelector('.d .outcome')?.innerText.length > 5`))
	r.Reach("See what the next load does")
	r.Press("Enter")
	r.Until("the next load", inDialog+`?.innerText.includes(`+quoted(safetyKeyName)+`)`)
	clean("in what the next load does")
	r.Shot("secrets-next")
	r.Press("Escape")
	r.Until("the dialog gone", `!document.querySelector('.dialog')`)

	// Bitwarden and the command are asked in an order of the person's own.
	names := func() (out []string) {
		for _, s := range ask(r, stores.Sources, &secretsv1.SourcesRequest{Bare: true}).GetSources() {
			out = append(out, s.GetName())
		}
		return out
	}
	was := strings.Join(names(), " ")
	r.Reach("Ask it earlier")
	r.Press("Enter")
	r.safetyAsks("Ask the stores in this order?", "Use this order")
	r.safetyAnswer("Use this order")
	r.Eventually("the order", func() bool {
		return strings.Join(names(), " ") != was && strings.HasSuffix(strings.Join(names(), " "), "command bitwarden")
	})

	// A key of a store that maps each one is refused with the server's reason while its program is missing.
	r.Visit("secrets/onepassword")
	r.Until("the other store", safetyShows(`$.querySelector('.d h2')?.innerText === '1Password'`))
	r.Reach("Add a key")
	r.Press("Enter")
	r.Until("its fields", `document.activeElement.matches('.dialog input.in')`)
	r.Type("OPENAI_API_KEY")
	r.Press("Tab")
	r.Type("op://Private/OpenAI/credential")
	r.Press("Enter")
	r.safetyAsks("Load OPENAI_API_KEY from 1Password?", "Load it")
	r.safetyAnswer("Load it")
	r.Within(time.Minute, "the answer", `document.querySelector('.dialog .outcome.bad')?.innerText.length > 10 || !document.querySelector('.dialog')`)
	r.Shot("secrets-bind")
	var refused bool
	r.Eval(`!!document.querySelector('.dialog .outcome.bad')`, &refused)
	if refused == (len(source("onepassword").GetBindings()) == 1) {
		t.Fatalf("The page says it was refused: %v. The server has %v.", refused, source("onepassword").GetBindings())
	}
	r.Press("Escape")

	r.Visit("secrets/command")
	r.Until("the store again", safetyShows(`$.querySelector('.d h2')?.innerText === 'Custom command'`))
	r.Reach("Turn it off")
	r.Press("Enter")
	r.safetyAsks("Turn Custom command off?", "Turn it off")
	r.safetyAnswer("Turn it off")
	r.Eventually("the store off", func() bool { return !source("command").GetEnabled() })
	clean("at the end")
}
