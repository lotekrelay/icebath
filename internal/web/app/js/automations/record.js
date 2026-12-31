// The whole record of the runs and of the tries to deliver, as far back as the server keeps it, a page at a time.

import { h, when } from '../core/dom.js'
import { address } from '../core/router.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did, note as said } from '../link/outcome.js'
import { choices, form, input, segments } from '../ui/fields.js'
import { money, number, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, kv, show, st } from '../ui/parts.js'
import { originLink, runs } from './feed.js'
import { away, conversationButton, markOf, runTime, wordOf } from './parts.js'

/** @typedef {import('../gen/runner.js').Attempt} Attempt */

const PAGE = 100
/** The states the server books an attempt with. */
const states = ['claimed', 'running', 'completed', 'failed', 'cancelled', 'interrupted', 'unknown', 'missed']

/** @param {Attempt} a */
const at = (a) => a.started ?? a.scheduled ?? a.claimed
/** @param {Attempt} a */
const took = (a) => (a.started && a.finished ? span(a.finished.getTime() - a.started.getTime()) : '')

/** @param {import('../shell/registry.js').Visit} visit */
export function record(visit) {
  const kind = visit.param('kind'), status = visit.param('status'), offset = signal(0), words = signal('')
  const session = settled(() => words.value.trim(), 300)
  effect(() => { kind.value; status.value; session.value; untrack(() => { offset.value = 0 }) })
  const list = load(() => { runs.value; return RunnerService.Attempts({ kind: kind.value, status: status.value, session: session.value ?? '', limit: PAGE, offset: offset.value }) }, { name: 'The record', every: 10_000 })
  const total = computed(() => list.value?.total ?? 0)
  const find = act('Find the run', (/** @type {string} */ id) => RunnerService.RunOf({ session: id }), (a) => { if (a.found && a.attempt) { if (stayed()) opened(a.attempt); return did() } return said('No run made that conversation.') })
  return h('div.viewfill',
    h('div.set-h.flat', segments({ label: 'What it lists', value: kind, options: [{ value: '', title: 'All' }, { value: 'run', title: 'Runs' }, { value: 'delivery', title: 'Deliveries' }] }),
      h('div.pickone', choices({ label: 'How it ended', value: status, options: () => [{ value: '', title: 'However it ended' }, ...states.map((s) => ({ value: s, title: s[0].toUpperCase() + s.slice(1) }))] })),
      button({ title: 'Which run made a conversation', run: () => asking(find) }, { small: true, kind: 'ghost' }),
      h('span.grow'), h('span.muted.num.count', () => (total.value ? `${number(offset.value + 1)} to ${number(Math.min(total.value, offset.value + PAGE))} of ${number(total.value)}` : '')),
      when(() => total.value > PAGE, () => h('div.row', button({ title: 'Newer', run: () => { offset.update((n) => Math.max(0, n - PAGE)) } }, { small: true, disabled: () => offset.value === 0 }), button({ title: 'Older', run: () => { offset.update((n) => n + PAGE) } }, { small: true, disabled: () => offset.value + PAGE >= total.value })))),
    h('div.scroll', show(list, (now) => table({
      label: 'The record', items: () => now().attempts, key: (a) => a.id, open: opened,
      columns: [
        { title: 'When', width: '170px', cell: (a) => h('span', { title: at(a())?.toISOString() }, () => { const t = at(a()); return t ? runTime(t) : '' }) },
        { title: 'How it went', width: '150px', cell: (a) => st(() => markOf(a().status), () => wordOf(a().status)) },
        { title: 'What', class: 'name', cell: (a) => () => a().title || a().source },
        { title: 'About it', class: 'desc', wide: true, cell: (a) => () => (a().kind === 'delivery' ? `Delivery to ${a().address}${a().error ? `. ${a().error}` : ''}` : a().error || (a().outcome ? wordOf(a().outcome) : '')) },
        { title: 'Try', right: true, wide: true, cell: (a) => () => String(a().number) },
        { title: 'Took', right: true, wide: true, cell: (a) => () => took(a()) },
        { title: 'Cost', right: true, wide: true, cell: (a) => () => (a().cost ? money(a().cost) : '') },
      ],
      empty: () => empty('Nothing is on record here', kind.value || status.value ? 'No entry fits what is chosen above.' : 'Each run and each try to deliver leaves an entry.'),
    }), { what: 'The record' })))
}

/** @param {import('../link/act.js').Action<any, any>} find */
function asking(find) {
  const id = signal('')
  dialog('Which run made a conversation', (close) => h('div.confirm', form({ action: find, submit: 'Find it', cancel: close, ready: () => !!id.value.trim(), run: async () => { const o = await find.run(id.peek().trim()); if (o.tone === 'good') close() } },
    input({ label: 'The ID of the conversation', value: id, focus: true, help: 'It works for a conversation that was deleted since, too.' }))))
}

/** Whether the list of runs still has a run. @param {string} id */
const shown = (id) => !!id && [...(runs.peek()?.live ?? []), ...(runs.peek()?.recent ?? [])].some((r) => r.id === id)

/** Everything the record has about one attempt. @param {Attempt} a */
export function opened(a) {
  const to = originLink(a.source, a.origin)
  dialog(a.title || a.source, (close) => h('div.confirm', st(markOf(a.status), wordOf(a.status)), a.error ? h('p.prose', a.error) : null, kv([
    ['Kind', a.kind], ['Started by', to ? h('a', { href: to, onclick: close }, a.source) : a.source], ['Try', String(a.number)],
    ['Was due', a.scheduled ? runTime(a.scheduled) : ''], ['Started', a.started ? runTime(a.started) : ''], ['Ended', a.finished ? runTime(a.finished) : ''], ['Took', took(a)], ['Last sign of life', !a.finished && a.progress ? [away(() => a.progress)] : ''],
    ['Result', wordOf(a.outcome)], ['Went to', a.address], ['Stopped by', wordOf(a.halt)], ['Why', wordOf(a.cause)], ['Reason', wordOf(a.reason)], ['Program ended with', a.exited ? String(a.exit) : ''],
    ['Tokens', a.inputTokens || a.outputTokens ? `${number(a.inputTokens)} in, ${number(a.outputTokens)} out` : ''], ['Cost', a.cost ? money(a.cost) : ''], ['Conversation', a.session], ['Run', a.run], ['Process', a.pid ? String(a.pid) : ''],
  ]), h('div.row.acts', shown(a.run) ? h('a.btn', { href: address('runs', a.run), onclick: close }, 'Show the run') : null, conversationButton(() => a.session), button({ title: 'Close', run: close }, { kind: 'ghost' }))), { wide: true, focus: 'self' })
}
