// The server that the clients of a profile use on the server's computer: this one, or another icebath whose address they were given.

import { h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { RemoteService } from '../gen/remote.js'
import { act } from '../link/act.js'
import { here } from '../link/here.js'
import { live } from '../link/live.js'
import { did, failed } from '../link/outcome.js'
import { goTo } from '../shell/windows.js'
import { form, input } from '../ui/fields.js'
import { button, facts, note, outcome, show, st } from '../ui/parts.js'
import { block, sheet } from './common.js'

export function savedPart() {
  const now = live(() => RemoteService.Watch({}), { name: 'The saved server' })
  const address = signal(''), password = signal('')
  const checked = (/** @type {import('../gen/remote.js').CheckResponse} */ a) => (a.answers ? did(`${a.address} answers and takes the password.`) : failed(a.problem || (a.rejected ? 'It refused the password.' : 'It does not answer.'), { field: a.rejected ? 'password' : 'address' }))
  const check = act('Check the server', (/** @type {boolean} */ typed) => RemoteService.Check(typed ? { address: address.peek().trim(), password: password.peek() } : {}), (a, typed) => { const o = checked(a); return typed ? o : { ...o, field: '' } })
  const set = act('Use the other server', () => RemoteService.Set({ address: address.peek().trim(), password: password.peek() }), (a) => { address.value = password.value = ''; return did(a.note) }, {
    confirm: () => ({ title: 'Use that server?', text: `The terminal and every other client of the profile ${here.profile.peek()} on the server's computer then send their work and their credentials to ${hostOf(address.peek())}. This browser stays where it is.`, yes: 'Use it', danger: true }) })
  const clear = act('Use this server again', () => RemoteService.Set({ clear: true }), (a) => did(a.note), { confirm: () => ({ title: 'Go back to this server?', text: 'The clients of the profile use the server on their own computer again. The saved password is deleted.', yes: 'Go back', danger: true }) })
  const bad = (/** @type {string} */ field) => () => { for (const a of [set, check]) if (a.outcome.value?.tone === 'bad' && a.outcome.value.field === field) return a.outcome.value.said; return '' }
  return sheet(
    block('The server the clients of this profile use', null, show(now, (r) => [
      when(() => !!r().problem, () => note('need', () => r().problem)),
      when(() => !!r().shown, () => facts([['They use', h('code', () => r().shown)], ['Password', () => (r().hasPassword ? 'saved' : 'none saved')]]), () => h('div.pad', st(r().problem ? 'off' : 'ok', r().problem ? 'none that can be read' : 'This server'))),
      when(() => r().cleartext, () => note('warn', 'It is reached over plain HTTP, so the password and everything else cross the network unencrypted.')),
      when(() => !!r().shown, () => h('div.pad.row', button({ title: 'Check it', key: 'c', run: () => { check.run(false) } }, { action: check }), button({ title: 'Open its web client', run: () => { goTo(r().shown) } }, {}), button({ title: 'Use this server again', key: 'Delete', run: () => { clear.run() } }, { kind: 'no', action: clear }))), outcome(clear), when(() => !check.outcome.value?.field, () => outcome(check)),
    ], { what: 'The saved server' })),
    block('Use another server', null, h('div.pad.stack', h('p.help', 'For the clients on the server\'s computer, in the profile ', h('code', () => here.profile.value), '. The connection link of the other server holds its address and its password. This page is about them and not about this browser, which stays on the server it opened.'),
      form({ action: set, submit: 'Use it', ready: () => !!address.value.trim(), run: () => { check.clear(); set.run() } },
        input({ label: 'Address or connection link', value: address, placeholder: 'http://192.168.1.20:7433', error: bad('address'), type: 'text' }), input({ label: 'Password', value: password, type: 'password', complete: 'new-password', help: 'Leave it empty when the link has it.', error: bad('password') }),
        h('div', button({ title: 'Check it first', run: () => { set.clear(); check.run(true) } }, { small: true, action: check, disabled: () => !address.value.trim() })), when(() => check.outcome.value?.tone === 'good', () => outcome(check))))))
}

/** An address without the password in it. @param {string} text */
function hostOf(text) {
  try { return new URL(/^https?:\/\//i.test(text.trim()) ? text.trim() : `http://${text.trim()}`).host } catch { return 'that server' }
}
