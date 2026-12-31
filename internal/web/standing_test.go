package web

import (
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// sweep calls every read-only method of the server once with an empty request, over the client's own link, and returns what each answered:
// "ok", or the code and the sentence of the refusal. A stream counts as ok once the server took it, and is canceled then.
const sweep = `(async (modules) => {
  const { send, open } = await import('/webapp/js/link/call.js')
  const calls = []
  for (const name of modules) for (const [service, methods] of Object.entries(await import('/webapp/js/gen/' + name))) {
    if (!service.endsWith('Service') || !Object.isFrozen(methods)) continue
    for (const make of Object.values(methods)) { const call = make({}); if (call.method.reads && ['unary', 'stream'].includes(call.method.shape)) calls.push(call) }
  }
  const said = (e) => e.code + ': ' + e.message
  const stream = (call) => new Promise((resolve) => {
    let opened
    const timer = setTimeout(() => { s.cancel(); resolve('ok') }, 5000)
    const s = open(call, { opened: () => { opened = setTimeout(() => { clearTimeout(timer); s.cancel(); resolve('ok') }, 250) }, message: () => {}, end: (e) => { clearTimeout(timer); clearTimeout(opened); resolve(e ? said(e) : 'ok') } })
  })
  // What an answer holds: the fields that are filled, without what is in them.
  const filled = (v, at = '') => (Array.isArray(v) ? (v.length ? [at + '[]', ...new Set(v.slice(0, 20).flatMap((x) => filled(x, at + '[]')))] : []) : v instanceof Date || v instanceof Uint8Array ? [at] : v && typeof v === 'object' ? Object.entries(v).flatMap(([k, x]) => filled(x, at + '.' + k)) : v ? [at] : [])
  const out = {}
  const work = async () => { for (let c; (c = calls.shift());) out[c.method.path.slice(1)] = await (c.method.shape === 'stream' ? stream(c).catch(said) : send(c, { wait: 8000 }).then((v) => 'ok ' + [...new Set(filled(v))].sort().join(' '), said)) }
  await Promise.all(Array.from({ length: 6 }, work))
  return out
})`

// TestBothKindsOfBrowserRead compares what a browser signed in with a link from the terminal may read with what one signed in with the
// password may. The server gives a link the standing of the window that asked for it, which is on the server's computer, so it is refused no read
// the password gives. The other way round the server refuses the password what only a client on its computer may see. Run with -v it lists what each
// method answered: a refusal, or ok with the fields the answer fills.
func TestBothKindsOfBrowserRead(t *testing.T) {
	r := open(t, options{Fixtures: true, Launch: url.Values{"to": {"health"}}})
	r.Allow("")
	r.See("Health is here.")
	entries, err := os.ReadDir("app/js/gen")
	if err != nil {
		t.Fatal(err)
	}
	var modules []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".js") {
			modules = append(modules, quoted(entry.Name()))
		}
	}
	ask := func(p *tab) map[string]string {
		t.Helper()
		// A sweep takes longer than one answer of the browser may, so the page keeps what it found.
		p.Eval(`void `+sweep+`([`+strings.Join(modules, ",")+`]).then(out => { window.swept = out }, e => { window.swept = { failed: String(e.stack ?? e) } })`, nil)
		p.Within(4*time.Minute, "the sweep", "window.swept")
		var out map[string]string
		p.Eval("window.swept", &out)
		return out
	}
	turnOn(r)
	owner := newTab(t)
	owner.Allow("")
	owner.Size(1440, 900)
	owner.Go("http://" + r.Address + "/webapp/health")
	owner.Until("the door", `document.activeElement?.id === 'door-password'`)
	owner.Type(password(r))
	owner.Press("Enter")
	owner.See("Health is here.")
	byLink, byPassword := ask(r.tab), ask(owner)
	if len(byLink) < 2 {
		t.Fatalf("The sweep broke: %v", byLink)
	}
	if len(byLink) < 200 || len(byLink) != len(byPassword) {
		t.Fatalf("The sweep reached %d methods with a link and %d with the password.", len(byLink), len(byPassword))
	}
	code := func(said string) string { return strings.TrimSuffix(strings.Fields(said)[0], ":") }
	for method, link := range byLink {
		t.Logf("read\t%s\t%s\t%s", method, link, byPassword[method])
		if code(link) == "permission_denied" && code(byPassword[method]) != "permission_denied" {
			t.Errorf("%s answers a link browser %q and a password browser %q.", method, link, byPassword[method])
		}
	}
}
