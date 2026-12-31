// The door: signing in with the server's password, for a browser that was not opened from a terminal.

import { choose, h } from '../core/dom.js'
import { effect, onCleanup, signal } from '../core/signal.js'
import { choice } from '../core/store.js'
import { here } from '../link/here.js'
import { signIn, standing } from '../link/host.js'
import { enter } from '../link/server.js'
import { toggle } from '../ui/fields.js'
import { word } from '../ui/icons.js'
import { button, st } from '../ui/parts.js'
import { goTo } from './windows.js'

/** @param {import('../core/signal.js').Signal<string>} why Why the person is here, such as a link that was used already. */
export function door(why) {
  const server = signal(location.origin), password = signal(''), problem = signal(''), busy = signal(false)
  const stay = choice('stay signed in', true)
  /** @type {import('../core/signal.js').Signal<{ signedIn: boolean, password: boolean, off: boolean } | null | undefined>} */
  const at = signal(/** @type {any} */ (undefined))
  const answers = signal('')
  const look = async () => {
    const began = performance.now()
    at.value = await standing()
    answers.value = at.peek() ? `${location.hostname} answers, ${Math.round(performance.now() - began)} ms` : ''
  }
  look()
  // A server that did not answer, or that took no password, is asked again: somebody may start it or turn the web client on meanwhile.
  const again = setInterval(() => { if (!at.peek()?.password && !document.hidden) look() }, 3000)
  onCleanup(() => clearInterval(again))
  effect(() => { document.title = 'Sign in · icebath' })
  /** @type {HTMLInputElement} */
  let field
  const elsewhere = () => { try { return new URL(/^https?:/i.test(server.value.trim()) ? server.value.trim() : `http://${server.value.trim()}`).origin !== location.origin } catch { return true } }
  const send = async () => {
    problem.value = ''
    if (elsewhere()) { if (!goTo(server.peek())) problem.value = 'That is not the address of a server. An address looks like https://server.example:7433.'; return }
    if (!password.peek() || busy.peek()) return
    busy.value = true
    const entry = await signIn(password.peek(), stay.peek())
    busy.value = false
    if (entry.ok) { password.value = ''; why.value = ''; enter(); return }
    problem.value = entry.said
    if (entry.code === 'password_off' || entry.code === 'off') look()
    queueMicrotask(() => { field?.focus(); field?.select() })
  }
  const locked = () => at.value !== undefined && at.value !== null && !at.value.password
  return h('div.door', { data: { theme: 'dark' } }, h('div.art'), h('div.fade'),
    h('form', { novalidate: true, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); send() } }, h('div.word', word()),
      h('div.card-in.brackets',
        () => (why.value || here.why.value ? h('p.why-here', { role: 'status' }, why.value || here.why.value) : null),
        h('div.f', h('label', { htmlFor: 'door-server' }, 'Server'), h('input.in', { id: 'door-server', type: 'text', value: server, spellcheck: false, autocapitalize: 'off', autocomplete: 'url', oninput: (/** @type {any} */ e) => { server.value = e.target.value } })),
        choose(() => (elsewhere() ? 'away' : locked() ? 'locked' : 'open'), (now) => (now === 'open' ? [
          h('div.f', h('label', { htmlFor: 'door-password' }, 'Password'), h('input.in', { ref: (/** @type {any} */ x) => { field = x }, id: 'door-password', type: 'password', autocomplete: 'current-password', value: password, class: () => (problem.value ? 'bad' : ''), 'aria-describedby': 'door-e', 'aria-invalid': () => (problem.value ? 'true' : null), 'data-focus': true,
            oninput: (/** @type {any} */ e) => { password.value = e.target.value; problem.value = '' } }), h('div', { id: 'door-e' }, () => (problem.value ? h('p.e', { role: 'alert' }, problem.value) : null))),
          h('div.row.apart.enter', button({ title: 'Sign in', run: () => {} }, { type: 'submit', kind: 'go', label: [() => (busy.value ? 'Signing in' : 'Sign in'), h('kbd', 'Enter')], disabled: () => busy.value }),
            h('span.row', toggle({ label: 'Stay signed in', bare: true, on: () => stay.value, run: (on) => { stay.value = on } }), h('span.t2.stay', 'Stay signed in'))),
        ] : now === 'locked' ? h('div.locked-door', h('p.t2', () => (at.value?.off ? 'The web client is turned off on this server.' : 'The web client of this server is open for one visit, so it takes no password.')), h('p.help', 'On the server\'s own computer, run ', h('code', 'icebath'), ' and choose ', h('b', 'Open in browser'), '. To sign in from here with the password, turn the web client on there.'), button({ title: 'Look again', run: look }))
          : [h('div', () => (problem.value ? h('p.e', { role: 'alert' }, problem.value) : null)), h('div.row.enter', button({ title: 'Go there', run: () => {} }, { type: 'submit', kind: 'go' }))]))),
      h('p.help.below', { hidden: locked }, 'At the server\'s own computer you do not need the password. Run ', h('code', 'icebath'), ' there and choose ', h('b', 'Open in browser'), '.')),
    h('div.foot', () => (at.value === undefined ? st('run', 'Looking for the server') : at.value ? st('ok', answers.value) : st('fail', 'The server does not answer')), h('span', () => (isSecureContext ? '' : 'This connection is not encrypted. Anyone on the way can read the password.'))))
}
