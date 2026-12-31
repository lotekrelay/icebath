package web

import (
	"strings"
	"testing"

	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
)

// looked are the pages TestLook goes over, with what shows once each is ready.
var looked = []struct{ name, path, ready string }{
	{"settings", "general/agent", `shownAll('.set').length > 20`},
	// A setting whose home is this page. The models to fall back on are at home with Models since that place is there.
	{"settings-open", "general?setting=agent.orphan_end_grace", `shown('.set.open input, .set.open select, .set.open textarea')`},
	{"settings-changed", "general?show=changed", `shown('.ph h1').innerText === 'Changed' && shown('.set')`},
	{"settings-files", "general?view=files", `shown('.yaml-in')?.value.length > 20`},
	{"settings-variables", "general?view=variables", `shown('.grid tbody tr[data-row]')`},
	{"profiles", "profiles", `shown('.dh h2') && shown('.facts')`},
	{"voice", "voice", `shownAll('.srv').length > 5`},
	{"voice-wake", "voice/wake", `shownAll('.line').length > 2`},
	{"voice-sound", "voice/sound", `shown('.kv')`},
	{"setup", "setup", `shownAll('.setupstep').length > 1`},
	{"languages", "language", `shownAll('.grid tbody tr').length > 1`},
}

// faults are the names of what is wrong with how the page is drawn: something wider than the window, a control without a name, and text that
// is hard to read against what is behind it.
const faults = `(() => {
  const out = []
  if (document.documentElement.scrollWidth > innerWidth) out.push('The page is ' + document.documentElement.scrollWidth + ' wide in a window of ' + innerWidth)
  const seen = [...document.querySelectorAll('button,a[href],input,select,textarea,[role=button],[role=switch]')].filter(e => e.checkVisibility({ visibilityProperty: true }) && !e.closest('[inert]'))
  const nameOf = e => e.getAttribute('aria-label') || (e.getAttribute('aria-labelledby') && document.getElementById(e.getAttribute('aria-labelledby'))?.innerText) || e.labels?.[0]?.innerText || e.innerText || e.title || e.querySelector('svg[aria-label]')?.getAttribute('aria-label') || ''
  for (const e of seen) {
    if (!nameOf(e).trim()) out.push('No name: ' + e.outerHTML.slice(0, 160))
    const r = e.getBoundingClientRect()
    let clip = e.parentElement
    while (clip && !/(auto|scroll|hidden)/.test(getComputedStyle(clip).overflowX)) clip = clip.parentElement
    if (r.width && !clip && r.right > innerWidth + 1) out.push('Past the edge: ' + nameOf(e))
    // What a part of the page cuts off is just as far out of reach, and it makes nothing wider.
    if (r.width && clip) { const s = getComputedStyle(clip), c = clip.getBoundingClientRect(); if (s.overflowX === 'hidden' && s.textOverflow !== 'ellipsis' && r.right > c.right + 1) out.push('Out of reach: ' + nameOf(e)) }
  }
  // The Tab key goes from row to row of a table. A button in a row is for the pointer, and the keys of the row do the same.
  for (const e of document.querySelectorAll('.page:not([hidden]) .grid [data-row] button')) if (e.tabIndex >= 0 && e.checkVisibility()) { out.push('In the way of the Tab key: ' + nameOf(e)); break }
  // Text that is cut off at the edge of the window, with nothing to scroll it by.
  for (const e of document.querySelectorAll('dd,dt,p,h1,h2,h3,b,code,.ti,.va')) {
    if (!e.checkVisibility({ visibilityProperty: true }) || e.getBoundingClientRect().right <= innerWidth + 1) continue
    let up = e
    while (up && !/(auto|scroll)/.test(getComputedStyle(up).overflowX)) up = up.parentElement
    if (!up || up.scrollWidth <= up.clientWidth) out.push('Cut off: ' + e.className + ' "' + e.innerText.slice(0, 60) + '"')
  }
  const rgb = c => { const m = c.match(/[\d.]+/g)?.map(Number) ?? [0, 0, 0, 0]; return m.length < 4 ? [...m, 1] : m }
  const over = (a, b) => [0, 1, 2].map(i => a[i] * a[3] + b[i] * (1 - a[3])).concat(1)
  const lum = c => { const [r, g, b] = c.slice(0, 3).map(v => (v /= 255) <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4); return .2126 * r + .7152 * g + .0722 * b }
  const low = new Set()
  for (const walk = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT); walk.nextNode();) {
    const e = walk.currentNode.parentElement
    if (!walk.currentNode.data.trim() || !e.checkVisibility({ visibilityProperty: true }) || e.closest('[aria-hidden=true],[disabled],[aria-disabled=true],.sr,noscript,option,textarea,svg')) continue
    let back = [0, 0, 0, 0], picture = false
    const layers = []
    for (let p = e; p; p = p.parentElement) { const s = getComputedStyle(p); if (s.backgroundImage !== 'none') { picture = true; break } const c = rgb(s.backgroundColor); if (c[3]) layers.push(c); if (c[3] === 1) break }
    if (picture || !layers.length) continue
    back = layers.reverse().reduce((b, c) => over(c, b), [0, 0, 0, 1])
    const a = lum(over(rgb(getComputedStyle(e).color), back)), b = lum(back), ratio = (Math.max(a, b) + .05) / (Math.min(a, b) + .05)
    if (ratio < 4.5) low.add(ratio.toFixed(2) + ' ' + e.className + ' "' + walk.currentNode.data.trim().slice(0, 40) + '"')
  }
  for (const l of [...low].slice(0, 8)) out.push('Hard to read: ' + l)
  return out
})()`

// unreached presses nothing: it lists the controls the keyboard cannot get to, which are neither a stop of the Tab key nor a row the arrows
// move over. A row that is a control of its own, such as a setting, has the controls inside it on keys of its own.
const unreached = `(() => {
  const stop = e => e.tabIndex >= 0
  return [...document.querySelectorAll('button,a[href],input,select,textarea,[role=button],[role=switch],[role=option]')]
    .filter(e => e.checkVisibility({ visibilityProperty: true }) && !e.disabled && !e.closest('[inert]') && !stop(e))
    .filter(e => { const list = e.closest('[data-rows]'); return !(e.closest('[data-row]') && list && [...list.querySelectorAll('[data-row]')].some(stop)) })
    .filter(e => !e.closest('[role=listbox][id]') && !['Less', 'More'].includes(e.getAttribute('aria-label')))
    .map(e => e.outerHTML.slice(0, 160))
})()`

// headActions lists the buttons of a page's head that a phone neither shows nor has in the menu of the head.
const headActions = `[...document.querySelectorAll('.page:not([hidden]) .ph button')].filter(b => !b.checkVisibility() && !b.matches('.head-more,.only-mid,.btn.sm'))
  .concat([...document.querySelectorAll('.page:not([hidden]) .ph .btn.sm:not(.head-more,.only-mid)')].filter(b => !b.checkVisibility() && !b.closest('.ph').querySelector('.head-more')?.checkVisibility()))
  .map(b => b.innerText || b.getAttribute('aria-label') || b.textContent)`

// TestLook draws every page of the Settings place in the dark, in the light and on a phone, and looks for what is wrong with each. The
// pictures it saves are for a person to compare with the design.
func TestLook(t *testing.T) {
	for _, as := range []struct {
		name string
		options
	}{{"dark", options{}}, {"light", options{Light: true}}, {"phone", options{Phone: true}}} {
		t.Run(as.name, func(t *testing.T) {
			m := newModel(t)
			as.Path = "general"
			as.Prepare = func(r *rig) {
				m.Connect(t, r.Conn)
				c := configv1connect.NewConfigServiceClient(r.Conn)
				ask(r, c.SetAll, &configv1.SetAllRequest{Values: []*configv1.KeyValue{{Key: "agent.goals.max_turns", Value: "40"}, {Key: "agent.orphan_end_grace", Value: "600"}, {Key: "terminal.env_passthrough", Value: "[GOPRIVATE, CGO_ENABLED]"}}, Consented: true})
			}
			r := open(t, as.options)
			r.Until("the settings", `shown('.set')`)
			r.Press("Escape")
			for _, page := range looked {
				r.Visit(page.path)
				r.Until(page.name, page.ready+` && !document.querySelector('.page:not([hidden]) .skel')`)
				r.Shot("look-" + as.name + "-" + page.name)
				var wrong, far []string
				r.Eval(faults, &wrong)
				r.Eval(unreached, &far)
				if as.Phone {
					var gone []string
					r.Eval(headActions, &gone)
					if len(gone) > 0 {
						t.Errorf("%s: a phone has no way to %s", page.name, strings.Join(gone, ", "))
					}
				}
				if len(wrong) > 0 {
					t.Errorf("%s:\n  %s", page.name, strings.Join(wrong, "\n  "))
				}
				if len(far) > 0 {
					t.Errorf("%s: the keyboard does not reach\n  %s", page.name, strings.Join(far, "\n  "))
				}
			}
			// The same keys work whatever the window looks like.
			r.setting("agent.save_model_switches")
			r.Press("Space")
			r.has("agent.save_model_switches", "true")
			if as.Phone {
				r.Press("Escape")
				r.Reach("Places and pages")
				r.Press("Enter")
				r.Until("the drawer", `document.querySelector('.app.side-open .page:not([hidden]) .side').checkVisibility()`)
				r.Until("the focus in it", `document.activeElement.closest('.side') && document.activeElement.innerText.startsWith('Languages')`)
				r.Shot("look-phone-menu")
				r.Press("Escape")
				r.Until("the focus back on the button", `document.activeElement.getAttribute('aria-label') === 'Places and pages' && !document.querySelector('.side-open')`)
				r.Press("Enter")
				r.Until("the focus in it", `document.activeElement.closest('.side')`)
				r.Press("ArrowUp", "ArrowUp")
				r.Until("the row", `document.activeElement.innerText === 'Voice'`)
				r.Press("Enter")
				r.Until("the page from the drawer", `location.pathname === '/webapp/voice' && !document.querySelector('.side-open')`)
			}
		})
	}
}
