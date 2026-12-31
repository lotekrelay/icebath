// What the agent learned over time: its notes and the skills it made, by day or week and one by one.

import { choose, h, when } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { MemoryService } from '../../gen/memory.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { chart } from '../../ui/chart.js'
import { area, form, search, segments } from '../../ui/fields.js'
import { ago, moment, number } from '../../ui/format.js'
import { browse, intoList } from '../../ui/list.js'
import { button, empty, facts, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { verbatim, written } from '../parts.js'

/** @typedef {import('../../gen/memory.js').Node} Node */
/** @typedef {import('../../gen/memory.js').JourneyResponse} Journey */

const DAY = 86400_000
/** @param {string} title @param {any} value @returns {[string, any]} */
const fact = (title, value) => [title, value]

/** @param {import('../../shell/registry.js').Visit} visit @param {() => void} changed Called after a note or a skill changed here. */
export function journey(visit, changed) {
  const kind = visit.param('kind'), query = visit.param('q'), chosen = visit.param('node')
  const words = settled(() => query.value.trim(), 200)
  const all = load(() => MemoryService.Journey({ kind: kind.value, query: words.value ?? '' }), { name: 'What it learned' })
  const reload = () => { all.reload(); changed() }
  // A note goes by its text, so a corrected one is another note for the server. The page goes along to it.
  const corrected = signal('')
  effect(() => {
    const now = all.value, text = corrected.value
    const it = text && now?.nodes.find((n) => n.kind === 'memory' && n.detail === text)
    if (it) untrack(() => { corrected.value = ''; chosen.value = it.id })
  })
  /** @type {HTMLElement} */
  let el
  return h('div', { ref: (/** @type {any} */ x) => { el = x } }, show(all, (now) => [
    h('div.set-h', search({ value: query, label: 'Find what it learned', ondown: () => intoList(el.querySelector('.split')) }),
      segments({ label: 'What to show', value: kind, options: () => [{ value: '', title: 'Everything' }, ...now().nodeKinds.map((k) => ({ value: k.kind, title: k.title }))] }), h('span.grow'),
      h('span.muted.count', () => `${number(now().nodes.length)} with ${number(now().edges)} links between them`)),
    when(() => now().events.length > 0, () => h('div.pad', timeline(now))),
    when(() => now().categories.length > 0, () => h('div.pad.row.w-cats', () => now().categories.map((c) => tag(`${c.title} ${number(c.count)}`)))),
    h('div.w-within', browse({
      label: 'What it learned', items: () => now().nodes, key: (n) => n.id, chosen,
      row: (n) => [h('b.clip', () => n().name), h('span.muted', () => ago(n().when)), h('span.muted.clip', () => [n().kindTitle, n().pinned ? 'pinned' : '', n().state && n().state !== 'active' ? n().state : ''].filter(Boolean).join(', '))],
      detail: (n) => node(n, now, reload, (id) => { chosen.value = id }, (text) => { corrected.value = text }),
      empty: () => (query.value || kind.value ? empty('Nothing it learned has that in it', null, button({ title: 'Show everything', run: () => { query.value = ''; kind.value = '' } })) : empty('It has not learned anything yet', 'What the agent writes down and the skills it makes show here with the day they came.')),
    })),
    when(() => now().events.length > 0, () => h('div.pad.stack', label('What happened, newest first'), () => now().events.slice(-60).reverse().map((e) => h('div.line.w-happened', h('time.muted', moment(e.at)), e.node && now().nodes.some((n) => n.id === e.node) ? h('button.link', { type: 'button', onclick: () => { chosen.value = e.node } }, e.name) : h('b', e.name), h('span.help', e.what))))),
  ], { what: 'What it learned' }))
}

/** The events by day, or by week when they lie further apart. @param {() => Journey} now */
function timeline(now) {
  const span = computed(() => {
    const first = Math.min(...now().events.map((e) => e.at?.getTime() ?? Infinity)), last = Date.now()
    const size = (last - first) / DAY > 45 ? 7 * DAY : DAY
    const midnight = new Date(last)
    midnight.setHours(24, 0, 0, 0)
    const end = midnight.getTime()
    return { size, end, n: Math.min(104, Math.max(14, Math.ceil((end - first) / size))) }
  })
  const points = () => { const { size, end, n } = span.value; return Array.from({ length: n }, (_, i) => new Date(end - (n - i) * size).toLocaleDateString(document.documentElement.lang || undefined, { day: 'numeric', month: 'short' })) }
  const series = () => {
    const { size, end, n } = span.value
    return now().happenings.map((k) => {
      const values = Array.from({ length: n }, () => 0)
      for (const e of now().events) if (e.kind === k.kind && e.at) { const i = n - 1 - Math.floor((end - 1 - e.at.getTime()) / size); if (i >= 0) values[i]++ }
      return { name: k.title, values }
    })
  }
  return chart({ label: 'What it learned over time', points, series, format: number })
}

/** @param {() => Node} n @param {() => Journey} now @param {() => void} reload @param {(id: string) => void} go @param {(text: string) => void} moved */
function node(n, now, reload, go, moved) {
  const id = n().id, editing = signal(false), skill = n().kind === 'skill'
  const whole = load(() => MemoryService.Node({ id }), { name: 'Its text' })
  const remove = act(skill ? 'Archive the skill' : 'Forget it', () => MemoryService.DeleteNode({ id }), (a) => { reload(); return did(a.message) }, {
    confirm: () => (skill ? { title: `Archive ${n().name}?`, text: 'The agent no longer uses it. It is kept in the archive of its skills.', yes: 'Archive it', danger: true } : { title: 'Forget this?', text: whole.peek()?.text ?? n().name, yes: 'Forget it', danger: true }) })
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => n().name), h('span.tag', () => n().kindTitle), when(() => n().pinned, () => tag('pinned', { ice: true }))),
      h('div.row', button({ title: 'Correct', run: () => { editing.value = true } }, { disabled: () => !whole.value || editing.value }), button({ title: skill ? 'Archive' : 'Forget', run: () => { remove.run() } }, { kind: 'no', action: remove, disabled: () => n().pinned })))),
    outcome(remove),
    () => facts([fact('Since', moment(n().when)), ...(skill ? [fact('Used', `${number(n().uses)} times`), fact('State', st(n().state === 'active' ? 'ok' : 'off', n().state))] : []), ...(n().path ? [fact('Kept in', n().path)] : [])]),
    when(() => n().pinned, () => h('div.pad', note('', 'It is pinned, so it stays until you unpin it on the page of the skills.'))),
    when(() => n().related.length > 0, () => h('div.pad.row.w-cats', h('span.muted', 'Goes with'), () => n().related.map((name) => { const other = now().nodes.find((x) => x.kind === 'skill' && x.name === name); return other ? h('button.link', { type: 'button', onclick: () => go(other.id) }, name) : h('span', name) }))),
    h('div.pad', show(whole, (w) => choose(() => editing.value, (on) => (on ? edit(id, w().text, (saved) => { editing.value = false; if (saved === undefined) return; if (skill) whole.reload(); else moved(saved); reload() }) : skill ? verbatim(() => w().text) : written(() => w().text))), { what: 'Its text' })),
  ]
}

/** @param {string} id @param {string} was @param {(saved?: string) => void} done */
function edit(id, was, done) {
  const text = signal(was)
  const save = act('Save the text', () => MemoryService.EditNode({ id, text: text.peek() }), (a) => did(a.message))
  return form({ action: save, submit: 'Save it', cancel: () => done(), ready: () => !!text.value.trim() && text.value !== was, run: async () => { if ((await save.run()).tone !== 'bad') done(text.peek().trim()) } }, area({ label: 'Its text', value: text, rows: 12 }))
}
