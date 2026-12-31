// Deleting conversations: the server finds the ones that fit, the page lists every one of them, and what is deleted is that list.

import { h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, signal, untrack } from '../core/signal.js'
import { FilterUse, SessionService } from '../gen/sessions.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { openChat, settingLink } from '../shell/nav.js'
import { input, segments } from '../ui/fields.js'
import { ago, bytes, number } from '../ui/format.js'
import { table } from '../ui/list.js'
import { button, empty, note, outcome, show, st } from '../ui/parts.js'
import { block, oneLine, sheet } from './common.js'
import { conversationFilter } from './filter.js'

/** @typedef {import('../gen/sessions.js').Session} Session */
/** @typedef {{ filter: import('../gen/sessions.js').Filter | null, days: number, began: number, sessions: Session[], owned: number, pinned: number, skipped: number, estimate: import('../gen/sessions.js').PruneEstimate | null }} Found */

const DAY = 86_400_000
/** @param {number} n @param {string} one @param {string} many */
export const counted = (n, one, many) => (n === 1 ? one : many.replace('%', number(n)))
/** @param {number} n */
const talks = (n) => counted(n, 'one conversation', '% conversations')

/** The columns of a list of conversations. @type {import('../ui/list.js').Column<Session>[]} */
export const sessionColumns = [
  { title: 'Conversation', class: 'name', cell: (s) => () => oneLine(s().title || s().preview || s().id) }, { title: 'From', wide: true, cell: (s) => () => s().sourceTitle || s().source }, { title: 'Folder', class: 'desc', wide: true, cell: (s) => () => s().directory },
  { title: 'Messages', right: true, cell: (s) => () => number(s().messages) }, { title: 'Last used', right: true, cell: (s) => () => ago(s().updated ?? s().created) },
]

export function prunePart() {
  const kind = signal('fitting'), days = signal('7')
  const form = conversationFilter(FilterUse.DELETE)
  const age = settled(() => days.value, 300)
  const usable = () => days.value.trim() !== '' && Number(days.value) >= 0
  /** @type {import('../link/load.js').Source<Found>} */
  const found = /** @type {any} */ (load((call) => {
    const unused = kind.value === 'unused', filter = unused ? null : form.filter(), old = Number(age.value)
    if (!unused && !filter || unused && !usable()) return null
    return (async () => {
      const began = Date.now(), asked = unused ? { neverActiveDays: old } : { filter: /** @type {any} */ (filter) }
      const a = await call(SessionService.Prune({ ...asked, dryRun: true }))
      const ids = a.sessions.map((s) => s.id)
      const measured = ids.length && filter ? await call(SessionService.Prune({ filter: { ...filter, ids }, estimate: true, whole: true })) : null
      return { filter, days: old, began, sessions: a.sessions, owned: a.owned, pinned: a.pinned, skipped: a.skipped.length, estimate: measured?.estimate ?? a.estimate }
    })()
  }, { name: 'The conversations that fit', topics: ['sessions'] }))
  // What is listed is about the form only once both agree.
  const current = () => found.state === 'ready' && !found.busy && (kind.value === 'unused' ? found.value?.filter === null && age.value === days.value : form.settled() && !!found.value?.filter)
  const remove = act('Delete the conversations', (/** @type {Found} */ f) => (f.filter
    ? SessionService.Prune({ filter: { ...f.filter, ids: f.sessions.map((s) => s.id) } })
    // The server takes no IDs here. The age it takes grows with the time since the list was made, so only what the list has can fit.
    : SessionService.Prune({ neverActiveDays: f.days + (Date.now() - f.began) / DAY })), (a, f) => {
    found.reload()
    const n = a.sessions.length, detail = [
      a.vacuumed ? 'The database was compacted.' : '', a.routes ? counted(a.routes, 'One chat app route went with them.', '% chat app routes went with them.') : '']
    const left = [
      a.skipped.length ? counted(a.skipped.length, 'One stayed, because it works on something now.', '% stayed, because they work on something now.') : '',
      a.pinned ? counted(a.pinned, 'One stayed, because it is pinned.', '% stayed, because they are pinned.') : '',
      a.owned > a.skipped.length ? counted(a.owned - a.skipped.length, 'One stayed, because another process has it open.', '% stayed, because another process has them open.') : '',
      a.stoppedEarly ? 'It stopped early, because another process kept writing to the store. Delete the rest once that is over.' : ''].filter(Boolean)
    if (!n) return failed('Nothing was deleted.', { detail: left })
    const said = `Deleted ${talks(n)}${a.deleted > n ? `, which ${counted(a.deleted, 'one stored session', '% stored sessions')} held` : ''}.`
    return left.length || n < f.sessions.length ? partly(said, { detail: [...detail, ...left] }) : did(said, { detail })
  }, {
    confirm: (f) => ({ title: `Delete ${talks(f.sessions.length)}?`, yes: `Delete ${talks(f.sessions.length)}`, danger: true,
      text: [f.estimate ? `They hold ${bytes(f.estimate.prunableBytes)} of messages${f.estimate.prunable > f.sessions.length ? ` in ${counted(f.estimate.prunable, 'one stored session', '% stored sessions')}, with their earlier parts and subagents` : ''}.` : '', 'What they hold cannot be brought back, unless you exported it first.'].filter(Boolean).join('\n'),
      body: () => h('ul.sys-plain', f.sessions.slice(0, 5).map((s) => h('li', h('span', oneLine(s.title || s.preview || s.id)))), f.sessions.length > 5 ? h('li.muted', `and ${number(f.sessions.length - 5)} more, all of them in the list behind this`) : null) }) })
  const auto = settingLink('sessions.auto_prune')
  const count = computed(() => (current() ? found.value?.sessions.length ?? 0 : 0))

  return sheet(
    block('Which conversations', auto ? h('a.btn.sm', { href: auto }, 'Delete old ones by itself') : null, h('div.pad.sys-wide',
      segments({ label: 'What to look for', value: kind, options: [{ value: 'fitting', title: 'That fit a filter' }, { value: 'unused', title: 'Chats nobody used' }], onpick: () => remove.clear() }),
      when(() => kind.value === 'unused', () => h('div.narrow.sys-gap', input({ label: 'Opened this many days ago, and never used', value: days, inputmode: 'decimal', error: () => (usable() ? '' : 'A number of days, 0 for every one.') })), () => h('div.sys-gap', form.view())))),
    block(['What would be deleted ', when(() => !!found.value && current(), () => h('span.muted', () => `${talks(count.value)}${found.value?.estimate ? `, ${bytes(found.value.estimate.prunableBytes)} of messages` : ''}`))],
      button({ title: 'Delete them', key: 'Delete', run: () => { const f = found.peek(); if (f && untrack(current)) remove.run(f) } }, { small: true, kind: 'no', action: remove, disabled: () => !count.value, label: () => (count.value ? `Delete ${counted(count.value, 'this one', 'these %')}` : 'Delete') }),
      outcome(remove),
      when(() => kind.value === 'fitting' && !!form.summary(), () => h('p.help.pad', 'Conversations ', () => form.summary(), '.')),
      when(() => found.busy, () => h('p.pad', st('run', 'Looking'))),
      show(found, (now) => [
        when(() => now().skipped + now().pinned + now().owned > 0, () => note('', () => [now().skipped ? `${counted(now().skipped, 'One stays', '% stay')} because of work that runs.` : '', now().pinned ? `${counted(now().pinned, 'One stays', '% stay')} because of a pin.` : '', now().owned - now().skipped > 0 ? `${counted(now().owned - now().skipped, 'One stays', '% stay')} because a window has it open.` : ''].filter(Boolean).join(' '))),
        table({ label: 'What would be deleted', items: () => now().sessions, key: (s) => s.id, columns: sessionColumns, open: (s) => { openChat({ session: s.id, profile: s.profile }) }, empty: () => empty('Nothing fits', 'No conversation would be deleted.') }),
      ], { what: 'The conversations that fit', idle: () => h('p.help.pad', 'The conversations that fit show here once the filter can be read.') })))
}
