package web

import (
	"strings"
	"testing"
	"time"
)

// safetyLooked are the pages of the place as TestLook lists those of Settings.
var safetyLooked = []struct{ name, path, ready string }{
	{"approvals", "approvals", `$.querySelector('.ask')`},
	{"modes", "approvals?tab=modes", `$.querySelectorAll('.modes .srv').length > 1 && $.querySelector('.modelist')`},
	{"rules", "approvals?tab=rules", `$.querySelectorAll('.rules tr[data-row]').length > 3`},
	{"record", "approvals?tab=record", `$.querySelector('.record tr[data-row]')`},
	{"approvals-settings", "approvals?tab=settings", `$.querySelectorAll('.set').length > 5`},
	{"sandbox", "sandbox/docker", `$.querySelector('.check-line')`},
	{"sandbox-profiles", "sandbox?tab=profiles", `$.querySelector('tr[data-row]')`},
	{"security", "security", `$.querySelector('.reportline')`},
	{"warnings", "security?tab=warnings", `$.querySelectorAll('tr[data-row]').length > 10`},
	{"egress", "egress", `$.querySelector('.dh h2')`},
	{"egress-settings", "egress?tab=settings", `$.querySelectorAll('.set').length > 5`},
	{"secrets", "secrets/command", `$.querySelector('.d tr[data-row]')`},
}

// TestSafetyLook draws every page of the place in the dark, in the light and on a phone, and looks for what is wrong with each.
func TestSafetyLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m := newModel(t)
			var session string
			as.Path = "approvals"
			as.Prepare = safetyFurnished(t, m, &session)
			r := open(t, as.options)
			r.Press("Escape")
			safetyRisky(r, m, "sweep up", "rm -rf ./leftovers && rm -rf ./dist")
			r.Until("the request", safetyShows(`$.querySelector('.ask')`))
			time.Sleep(safetyPause)
			r.Reach("Request in")
			r.Reach("Deny")
			r.Press("Enter")
			r.Eventually("the denial", func() bool { return !waits(r) })
			safetyRisky(r, m, "clean up", "find . -name '*.orig' -delete && rm -rf ./captures")
			for _, page := range safetyLooked {
				r.Visit(page.path)
				r.Until(page.name, safetyShows(page.ready+` && !$.querySelector('.skel')`))
				r.Shot("look-" + as.name + "-" + page.name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", page.name, strings.Join(wrong, "\n  "))
				}
				if len(far) > 0 {
					t.Errorf("%s: the keyboard does not reach\n  %s", page.name, strings.Join(far, "\n  "))
				}
			}
		})
	}
}

// safetyCalls are the calls of the place's services that a browser signed in with the password makes, one for each kind of standing the server asks for.
const safetyCalls = `(async () => {
  const { send } = await import('/webapp/js/link/call.js')
  const g = async (name) => import('/webapp/js/gen/' + name + '.js')
  const { ApprovalsService } = await g('approvals'), { PauseService } = await g('pause'), { BackendService } = await g('terminal'), { SecurityService } = await g('security')
  const { SecurityGuidanceService } = await g('plugins_securityguidance'), { EgressService } = await g('plugins_egress'), { SecretService } = await g('secrets')
  const calls = {
    'Approvals.List': ApprovalsService.List({}), 'Approvals.Test': ApprovalsService.Test({ command: 'rm -rf build' }), 'Approvals.Suggest': ApprovalsService.Suggest({}),
    'Approvals.Allow': ApprovalsService.Allow({ patterns: ['make standing'] }), 'Approvals.Change': ApprovalsService.Change({ old: 'make standing', new: 'make sitting' }), 'Approvals.Disallow': ApprovalsService.Disallow({ patterns: ['make sitting'] }),
    'Approvals.Mode': ApprovalsService.Mode({ mode: 'manual' }), 'Approvals.Skip': ApprovalsService.Skip({ session: SESSION, on: false }),
    'Pause.Pause': PauseService.Pause({ everything: true }), 'Pause.Unpause': PauseService.Unpause({ everything: true }),
    'Backend.Backends': BackendService.Backends({}), 'Backend.Use': BackendService.Use({ backend: 'local' }),
    'Security.Audit': SecurityService.Audit({ offline: true }), 'Security.Report': SecurityService.Report({}), 'Security.Repair': SecurityService.Repair({ ids: ['approvals.mode'] }), 'Security.Dismiss': SecurityService.Dismiss({ ids: ['approvals.mode'], restore: true }),
    'Guidance.Status': SecurityGuidanceService.Status({}), 'Guidance.Scan': SecurityGuidanceService.Scan({ path: 'a.js', text: 'eval(x)', cwd: '/' }),
    'Egress.Status': EgressService.Status({}), 'Egress.Reload': EgressService.Reload({}),
    'Secret.Sources': SecretService.Sources({}), 'Secret.Reload': SecretService.Reload({}), 'Secret.Switch': SecretService.Switch({ name: 'command', on: false }), 'Secret.SetupForm': SecretService.SetupForm({ name: 'command' }),
    'Secret.SetupFormValues': SecretService.SetupForm({ name: 'command', values: { 'secrets.command.command': 'true' } }), 'Secret.Setup': SecretService.Setup({ name: 'command', values: { 'secrets.command.command': 'exit 3' } }),
    'Secret.Check': SecretService.Check({ name: 'command' }), 'Secret.Preview': SecretService.Preview({ name: 'command' }), 'Secret.Reorder': SecretService.Reorder({ names: ['bitwarden', 'command'] }),
    'Secret.Bind': SecretService.Bind({ name: 'onepassword', variable: 'A_KEY', reference: 'op://a/b/c' }), 'Secret.Rename': SecretService.Rename({ name: 'onepassword', variable: 'NONE', to: 'OTHER' }), 'Secret.Unbind': SecretService.Unbind({ name: 'onepassword', variable: 'NONE' }),
    'Secret.SaveToken': SecretService.SaveToken({ name: 'bitwarden', token: '0.not-a-token', verify: true }), 'Secret.Forget': SecretService.Forget({ name: 'bitwarden' }),
  }
  const out = {}
  for (const [name, call] of Object.entries(calls)) out[name] = await send(call).then(() => 'ok', (e) => e.code + ': ' + e.message)
  return out
})()`

// TestSafetyBothBrowsers makes the calls of the place from a browser the terminal opened and from one that signed in with the password. Where only one of
// them is refused, the pages have to say so. The password browser then uses the pages.
func TestSafetyBothBrowsers(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Path: "approvals", Prepare: func(r *rig) { m.Connect(t, r.Conn); session = begin(r, "Hello.") }})
	r.Allow("")
	r.Press("Escape")
	turnOn(r)
	owner := newTab(t)
	owner.Allow("")
	owner.Size(1440, 900)
	owner.Go("http://" + r.Address + "/webapp/approvals")
	owner.Until("the door", `document.activeElement?.id === 'door-password'`)
	owner.Type(password(r))
	owner.Press("Enter")
	owner.See("Nothing waits for you")
	sweep := func(p *tab) map[string]string {
		t.Helper()
		p.Eval(`void `+strings.Replace(safetyCalls, "SESSION", quoted(session), 1)+`.then((out) => { window.swept = out }, (e) => { window.swept = { failed: String(e.stack ?? e) } })`, nil)
		p.Within(4*patience, "the calls", "window.swept")
		var out map[string]string
		p.Eval("window.swept", &out)
		return out
	}
	byLink, byPassword := sweep(r.tab), sweep(owner)
	if len(byLink) < 30 {
		t.Fatalf("The calls broke: %v", byLink)
	}
	for name, link := range byLink {
		t.Logf("%s\t%s\t%s", name, link, byPassword[name])
		denied := func(said string) bool { return strings.HasPrefix(said, "permission_denied") }
		if denied(link) || denied(byPassword[name]) {
			t.Errorf("%s is refused: with a link %q, with the password %q. Its page has to say so.", name, link, byPassword[name])
		}
	}
	for _, page := range safetyLooked[1:] {
		if page.name == "record" || page.name == "secrets" || page.name == "rules" {
			continue
		}
		owner.Eval("import('/webapp/js/core/router.js').then(m => { m.go('/webapp/"+page.path+"') })", nil)
		owner.Until(page.name+" with the password", safetyShows(page.ready+` && !$.querySelector('.skel') && !$.querySelector('.broken')`))
	}
	owner.Shot("password-browser")
}
