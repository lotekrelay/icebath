// Bringing every extension up to date: what can move, what is left out and why, and the review of each one that wants the person.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { ExtensionService } from '../../gen/extensions.js'
import { act } from '../../link/act.js'
import { did, failed, note as said, partly } from '../../link/outcome.js'
import { dialog } from '../../ui/overlay.js'
import { button, label, note, outcome, st } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { reviewExtension } from './review.js'
import { brief, loaded } from './shared.js'

/** @typedef {import('../../gen/extensions.js').UpdateAllResponse} Plan */

const marks = /** @type {Record<string, [import('../../ui/parts.js').Mark, string]>} */ ({ updated: ['done', 'updated'], current: ['ok', 'was up to date'], review: ['need', 'needs your review'], failed: ['fail', 'failed'] })

/** @param {(name: string) => string} titleOf */
export function updateAll(titleOf) {
  dialog('Update every extension', (close) => {
    const plan = signal(/** @type {Plan | null} */ (null))
    const look = act('Look for updates', () => ExtensionService.UpdateAll({ apply: false }), (a) => {
      plan.value = a
      return a.error ? partly('Not every source could be asked.', { detail: a.error }) : a.movable.length || a.skipped.length ? did() : said('Everything is up to date.')
    })
    const apply = act('Update them', () => ExtensionService.UpdateAll({ apply: true }), (a) => {
      plan.value = a
      const n = (/** @type {string} */ s) => a.outcomes.filter((o) => o.status === s).length
      const words = `${n('updated')} updated, ${n('review')} to review, ${n('failed')} failed, ${a.skipped.length} left out.`
      return n('failed') && !n('updated') ? failed(words, { detail: a.error }) : n('failed') || n('review') || a.skipped.length || a.error ? partly(words, { detail: a.error }) : did(words)
    })
    queueMicrotask(() => look.run())
    const review = (/** @type {string} */ name) => button({ title: 'Review it', run: () => { close(); reviewExtension({ update: name, title: titleOf(name) }) } }, { small: true })
    return h('div.confirm', when(() => look.pending.value, () => st('run', 'Asking where each one came from')), outcome(look), outcome(apply), terminalWay(() => [look.outcome.value?.error, apply.outcome.value?.error]),
      () => { const p = plan.value; return p ? [
        p.outcomes.length ? h('div.switches', p.outcomes.map((o) => h('div.switchline', h('div.row.apart', h('b', titleOf(o.name)), h('span.row', st(marks[o.status]?.[0] ?? 'off', marks[o.status]?.[1] ?? o.status), o.status === 'review' ? review(o.name) : null)), o.detail ? h('p.help', o.detail) : null,
          o.activation?.failed || o.activation?.servers.some((s) => !s.connected) ? note('warn', loaded(o.activation, '').detail) : null)))
          : p.movable.length ? [label('These can be updated now'), h('div.switches', p.movable.map((m) => h('div.row.apart.switchline', h('b', titleOf(m.name)), h('span.help', `${brief(m.from)} to ${brief(m.to)}, from ${m.source}`))))] : null,
        p.skipped.length ? [label('Left out'), h('div.switches', p.skipped.map((s) => h('div.switchline', h('div.row.apart', h('b', titleOf(s.name)), review(s.name)), h('p.help', s.reason))))] : null,
        p.current ? h('p.help', `${p.current} ${p.current === 1 ? 'is' : 'are'} up to date.`) : null] : null },
      h('div.row.acts', when(() => !!plan.value?.movable.length && !plan.value.outcomes.length, () => button({ title: 'Update these', run: () => { apply.run() } }, { kind: 'go', action: apply, focus: true })), when(() => look.outcome.value?.tone === 'bad', () => button({ title: 'Try again', run: () => { look.run() } })), button({ title: 'Close', run: close }, { focus: true })))
  }, { wide: true })
}
