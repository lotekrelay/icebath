// The other sides of a board: who works on it now, what the board warns of, everything that happened on it, and keeping its files in order.

import { each, h } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { computed, signal, untrack } from '../core/signal.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { act, did, failed, load, note as noted, partly } from '../link/link.js'
import { choices, input } from '../ui/fields.js'
import { ago, moment, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { button, empty, facts, inline, kv, label, outcome, show, st } from '../ui/parts.js'
import { stopping } from './card.js'
import { wordsOf } from './desk.js'
import { holder, numberOf, talkLink } from './parts.js'

/** @typedef {import('./desk.js').BoardDesk} BoardDesk */
/** @typedef {import('../shell/registry.js').Visit} Visit */

/** @param {BoardDesk} desk @param {Visit} visit */
export function workersView(desk, visit) {
  const stop = stopping(desk, desk.touch)
  const now = clock()
  const stats = load(() => { desk.turn.value; return KanbanService.Stats({ board: desk.slug.value }) }, { name: 'The numbers of the board' })
  const people = load(() => { desk.turn.value; return KanbanService.Assignees({ board: desk.slug.value }) }, { name: 'The assignees' })
  const columns = () => (desk.tasks.value?.columns ?? []).filter((c) => c.key !== 'archived')
  const card = (/** @type {string} */ id) => visit.link(id, { board: desk.slug.peek() })
  return h('div.scroll', { 'data-focus': '' },
    show(desk.workers, (w) => table({
      label: 'Workers', items: () => w().workers, key: (x) => String(x.run?.id), open: (x) => visit.go(x.run?.task ?? '', { board: desk.slug.peek() }),
      columns: [
        { title: 'Card', class: 'name', cell: (x) => h('a', { href: card(x().run?.task ?? '') }, () => x().title) }, { title: 'Profile', cell: (x) => () => `@${x().run?.profile || x().assignee}` },
        { title: 'Does now', class: 'desc', wide: true, cell: (x) => () => desk.doing(x().run?.task ?? '') || (x().run?.claim ? `${holder(x().run?.claim)} works on it by hand` : x().live ? '' : 'Another icebath runs it') }, { title: 'For', right: true, cell: (x) => () => span(now.value - (x().run?.started?.getTime() ?? now.value)) },
        { title: '', right: true, cell: (x) => h('span.row.end', talkLink(() => x().run?.session ?? '', 'Conversation'), button({ title: 'Stop', run: () => { stop.run(untrack(x).run?.id ?? 0) } }, { small: true, kind: 'no', action: stop })) },
      ],
      empty: () => empty('No worker is busy', () => (desk.tasks.value?.waits.length ? desk.tasks.value.waits.join(' ') : 'A worker starts by itself when a card in Ready has an assignee.')),
    }), { what: 'The workers' }), h('div.pad', outcome(stop)),
    h('div.pad', label('The cards of each profile'), show(stats, (s) => () => (s().oldestReadySeconds ? h('p.help', `The oldest card in ${desk.label('ready')} waits for ${span(s().oldestReadySeconds * 1000)}.`) : null), { what: 'The numbers of the board' })),
    show(people, (p) => table({ label: 'The cards of each profile', items: () => p().assignees, key: (a) => a.name, columns: [
      { title: 'Profile', class: 'name', cell: (a) => [() => `@${a().name}`, () => (a().onDisk ? null : h('span.muted', ' not on this computer'))] }, ...columns().map((c) => ({ title: c.label, right: true, wide: !['ready', 'running', 'blocked'].includes(c.key), cell: (/** @type {() => import('../gen/plugins_kanban.js').Assignee} */ a) => () => a().counts[c.key] || h('span.muted', '0') })),
    ] }), { what: 'The assignees' }))
}

/** @param {BoardDesk} desk @param {import('./moves.js').Desk} talk @param {Visit} visit */
export function warningsView(desk, talk, visit) {
  const least = signal('')
  const list = load(() => { desk.turn.value; return KanbanService.Diagnostics({ board: desk.slug.value, severity: least.value }) }, { name: 'The warnings' })
  return h('div.scroll.pad', { 'data-focus': '' }, h('div.row', h('span.help', 'How serious'), h('span.narrow', choices({ label: 'How serious', value: least, options: () => [{ value: '', title: 'Every warning' }, { value: 'error', title: 'Errors and worse' }, { value: 'critical', title: 'Only critical' }] }))),
    show(list, (now) => [each(() => now().tasks.filter((t) => t.warnings.length), (t) => t.task, (t) => h('section.warned', h('header.row', h('a', { href: visit.link(t.peek().task, { board: desk.slug.peek() }) }, () => t.value.title), h('span.muted', () => `${desk.label(t.value.status)}${t.value.assignee ? `, @${t.value.assignee}` : ''}`)),
      each(() => t.value.warnings, (w) => `${w.kind} ${w.run}`, (w) => h('div.warnline', st(() => (w.value.severity === 'warning' ? 'warn' : 'fail'), () => w.value.title), h('p.help', () => inline(w.value.detail)), h('span.muted', () => [w.value.count > 1 ? `${w.value.count} times` : '', w.value.last ? ago(w.value.last) : ''].filter(Boolean).join(', '))))), () => empty('Nothing to warn of', 'The board looks for cards that wait too long, workers that got lost and attempts that keep failing.')),
    h('p.help', () => (now().allowed && now().allowed !== 'any' ? `Only these profiles may take cards: ${now().allowed}` : ''))], { what: 'The warnings' }))
}

/** @param {BoardDesk} desk @param {Visit} visit */
export function activityView(desk, visit) {
  const kind = signal(''), who = signal('')
  const now = clock(30_000)
  /** Pages from before what the stream has, asked for one by one. */
  const chosen = load(() => { desk.turn.value; return kind.value || who.value ? KanbanService.Events({ board: desk.slug.value, kinds: kind.value ? [kind.value] : [], assignee: who.value, limit: 400 }) : null }, { name: 'The activity' })
  const events = computed(() => [...((kind.value || who.value ? chosen.value?.events : desk.heard.value?.list) ?? [])].reverse())
  const what = (/** @type {string} */ k) => desk.kinds.value?.kinds.find((x) => x.kind === k)?.about ?? ''
  return h('div.scroll.pad', { 'data-focus': '' }, h('div.row.wrap', h('span.narrow', choices({ label: 'What happened', value: kind, options: () => [{ value: '', title: 'Everything' }, ...(desk.kinds.value?.kinds ?? []).map((k) => ({ value: k.kind, title: k.title }))] })), h('span.narrow', choices({ label: 'Whose cards', value: who, options: () => [{ value: '', title: 'Every profile' }, ...desk.assignees().map((a) => ({ value: a, title: `@${a}` }))] }))),
    () => (kind.value ? h('p.help', what(kind.value)) : null),
    show(desk.heard, () => [show(chosen, () => null, { what: 'The activity', loading: () => null }), h('div.log.broad', each(events, (e) => String(e.id), (e) => h('div', h('time', { title: () => moment(e.value.at) }, () => ago(e.value.at, now.value)), h('p', h('b', () => `${desk.titleOf(e.value.kind)} `), h('a', { href: visit.link(e.peek().task, { board: desk.slug.peek() }) }, () => e.value.title || e.value.task), () => (e.value.assignee ? h('span.muted', ` @${e.value.assignee}`) : null), () => { const said = wordsOf(e.value); return said ? h('span.t2', ` ${said}`) : null })), () => empty('Nothing happened yet', 'What the workers and the people do on the board shows here as it happens.')))], { what: 'The activity' }))
}

/** @param {BoardDesk} desk @param {Visit} visit */
export function upkeepView(desk, visit) {
  const board = () => desk.slug.peek()
  const whole = load(() => { desk.turn.value; return KanbanService.ShowBoard({ slug: desk.slug.value }) }, { name: 'The board' })
  const all = load(() => { desk.turn.value; return KanbanService.Subscriptions({ board: desk.slug.value }) }, { name: 'Who follows cards' })
  const events = signal('30'), logs = signal('30')
  const clean = act('Clean the board up', () => KanbanService.Gc({ board: board(), eventDays: numberOf(events.peek()) ?? 30, logDays: numberOf(logs.peek()) ?? 30 }), (a) => { desk.touch(); return did(a.message) }, { confirm: () => ({ title: 'Clean the board up?', text: 'The folders of archived cards are deleted, and events and logs older than the days you chose. The cards stay.', yes: 'Clean it up', danger: true }) })
  const repair = act('Check the file of the board', () => KanbanService.Repair({ board: board() }), (a) => { desk.touch(); const detail = [...(a.after.length ? a.after : a.messages), a.backup ? `A copy from before is in ${a.backup}` : '']; return a.status === 'ok' ? noted(a.message) : a.status === 'repaired' ? partly(a.message, { detail }) : failed(a.message, { detail }) })
  const bad = (/** @type {{ value: string }} */ s) => () => ((numberOf(s.value) ?? -1) < 0 ? 'Write a whole number.' : '')
  return h('div.scroll.pad', { 'data-focus': '' }, h('div.stack',
    show(whole, (now) => [() => facts(desk.tally(now().counts)), kv(() => [['Kept in', h('code', now().board?.file ?? '')]])], { what: 'The board' }),
    label('Clean up'), h('div.trio', input({ label: 'Keep events of finished cards, in days', value: events, inputmode: 'numeric', error: bad(events) }), input({ label: 'Keep logs, in days', value: logs, inputmode: 'numeric', error: bad(logs) })), h('p.help', '0 keeps them all.'), h('div.row', button({ title: 'Clean it up', run: () => { clean.run() } }, { action: clean, disabled: () => !!bad(events)() || !!bad(logs)() })), outcome(clean),
    label('The file of the board'), h('p.help', 'It is checked, and damage that can be repaired is repaired after a copy was made.'), h('div.row', button({ title: 'Check it', run: () => { repair.run() } }, { action: repair })), outcome(repair),
    label('Who follows cards'), show(all, (now) => each(() => now().subscriptions, (s) => `${s.task} ${s.app} ${s.chat} ${s.thread}`, (s) => h('div.row.apart.line', h('div', h('b', () => (s.value.app === 'session' ? 'A conversation' : s.value.app)), h('div.help', () => `${s.value.chat}, about ${desk.task(s.value.task)?.title ?? s.value.task}`)), h('a.btn.sm.ghost', { href: visit.link(s.peek().task, { board: desk.slug.peek(), tab: 'tell' }) }, 'Open the card')), () => h('p.help', 'Nobody follows a card. An agent that adds one follows it by itself.')), { what: 'Who follows cards' })))
}
