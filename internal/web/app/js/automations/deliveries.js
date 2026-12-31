// Where results go: what waits to be delivered, what arrived and what did not, the places a result can go to, and those that are gone.

import { h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { signal } from '../core/signal.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { input, segments } from '../ui/fields.js'
import { table } from '../ui/list.js'
import { button, empty, note, outcome, show, st } from '../ui/parts.js'
import { dropping, resending, runs } from './feed.js'
import { away, markOf, time, wordOf } from './parts.js'

/** @typedef {import('../gen/runner.js').Queued} Queued */

/** The states the server keeps a delivery in. */
const states = ['waiting', 'sending', 'delivered', 'failed', 'unknown']

/** @param {import('../shell/registry.js').Visit} visit */
export function deliveries(visit) {
  const which = visit.param('state'), run = visit.param('run')
  // A delivery that moves changes the runs too, which are followed, so the list is read again then.
  const list = load(() => { runs.value; return RunnerService.Deliveries({ run: run.value, states: which.value ? [which.value] : [], limit: 500 }) }, { name: 'The deliveries' })
  const resend = resending(), drop = dropping()
  const after = (/** @type {Promise<any>} */ done) => { done.then(() => list.reload()) }
  return h('div.viewfill',
    h('div.set-h.flat', segments({ label: 'Which deliveries', value: which, options: [{ value: '', title: 'All' }, ...states.map((s) => ({ value: s, title: s[0].toUpperCase() + s.slice(1) }))] }), h('span.grow'),
      when(() => !!run.value, () => button({ title: 'Those of every run', run: () => { run.value = '' } }, { small: true, kind: 'ghost' }))),
    outcome(resend), outcome(drop),
    h('div.scroll', show(list, (now) => table({
      label: 'Deliveries', items: () => now().deliveries, key: (q) => q.id,
      columns: [
        { title: 'State', width: '150px', cell: (q) => st(() => markOf(q().state), () => wordOf(q().state)) },
        { title: 'What', class: 'name', cell: (q) => [() => q().title, () => (q().failure ? h('span.muted', ' about the failure') : null)] },
        { title: 'Where', cell: (q) => h('span', { title: q().address }, () => q().shown || q().address) },
        { title: 'About it', class: 'desc', wide: true, cell: (q) => () => [q().error || q().held, q().next ? h('span.muted', ' next try ', away(() => q().next)) : null] },
        { title: 'Tries', right: true, wide: true, cell: (q) => () => String(q().tries) },
        { title: 'Changed', right: true, wide: true, cell: (q) => away(() => q().updated) },
        { title: '', right: true, cell: (q) => () => [q().resendable ? button({ title: 'Send again', run: () => after(resend.run(q().id)) }, { small: true, action: resend }) : null, q().droppable ? button({ title: 'Do not send', run: () => after(drop.run(q().id)) }, { small: true, kind: 'no', action: drop }) : null] },
      ],
      open: (q) => { if (q.run) visit.go(q.run) },
      commands: (q) => [{ title: 'Send again', key: 's', when: () => q.resendable, run: () => after(resend.run(q.id)) }, { title: 'Do not send', key: 'Delete', danger: true, when: () => q.droppable, run: () => after(drop.run(q.id)) }],
      empty: () => empty(which.value ? `No delivery is ${which.value}` : 'Nothing was delivered yet', 'A run that sends its result somewhere has a line here until it arrived, and for as long as the record is kept.'),
    }), { what: 'The deliveries' })))
}

/** The places a result can go to, and the ones that are gone. */
export function destinationsPart() {
  const targets = load(() => RunnerService.Targets({}), { name: 'The places' })
  const dead = load(() => RunnerService.DeadTargets({}), { name: 'The places that are gone', every: 30_000 })
  const revive = act('Try the place again', (/** @type {string} */ target) => RunnerService.Revive({ target }), (a) => { dead.reload(); return did(a.done) })
  const text = signal('')
  const asked = settled(() => text.value.trim(), 250)
  const read = load(() => (asked.value ? RunnerService.Check({ addresses: asked.value }) : null), { name: 'The check of the address' })
  return h('div.scroll.pad', h('div.stack.wideish',
    show(dead, (now) => when(() => now().targets.length > 0, () => h('section', h('div.label', 'Gone'), h('p.help', 'The place said it is gone, so nothing is sent there until you have it tried again, or the mark runs out.'),
      () => now().targets.map((d) => h('div.row.apart.line', h('div', h('b', d.address), h('div.help', d.reason), h('div.help', 'marked ', time(() => d.marked), ', tried again by itself ', time(() => d.expires))), button({ title: 'Try it again', run: () => { revive.run(d.key) } }, { small: true, action: revive }))))), { what: 'The places that are gone', loading: () => null }),
    outcome(revive),
    h('section', h('div.label', 'Try an address'), input({ label: 'Address', value: text, placeholder: 'file:~/digest.md', help: 'What a schedule or a webhook takes as the place its results go to. Several stand with a comma between them. Nothing is sent.' }),
      h('div', { 'aria-live': 'polite' }, () => (text.value.trim() && read.value ? read.value.addresses.map((a) => h('div.row.line', st(a.problem ? 'fail' : 'ok', a.problem ? 'cannot be used' : 'works'), h('b', a.shown || a.address), h('span.help', a.problem))) : read.state === 'broken' ? note('warn', read.error?.message ?? '') : null))),
    h('section', h('div.label', 'What there is'), show(targets, (now) => () => now().targets.map((t) => h('div.line', h('div.row', h('b', t.title), h('code', t.rest ? `${t.kind}:` : t.kind), t.rest ? h('span.muted', t.rest) : null), h('div.help', t.about))), { what: 'The places' }))))
}
