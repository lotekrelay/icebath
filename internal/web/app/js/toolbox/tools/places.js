// Which tools a conversation gets by where it takes place: here, in a chat app, in a schedule.

import { choose, h, when } from '../../core/dom.js'
import { ToolService } from '../../gen/tools.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { choices, toggle } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { browse, table } from '../../ui/list.js'
import { button, empty, facts, label, note, show, st } from '../../ui/parts.js'
import { tied } from '../tied.js'

/** @typedef {import('../../gen/tools.js').Place} Place */
/** @typedef {import('../../gen/tools.js').ArrangeRequest} Arrange */

/** @param {import('../../shell/registry.js').Visit} visit @param {import('./shared.js').Source} list */
export function placesPart(visit, list) {
  const chosen = visit.param('place'), now = () => /** @type {import('./shared.js').Listing} */ (list.value)
  const arrange = act('Change what the place gets', (/** @type {Partial<Arrange> & { place: string }} */ to) => ToolService.Arrange(to), (a) => { list.reload(); return did(a.said) }, {
    confirm: (/** @type {Partial<Arrange> & { place: string }} */ to) => (to.reset ? { title: 'Put the place back?', text: 'It gets the tools it came with. What you turned on and off here goes.', yes: 'Put it back', danger: true } : null) })
  const went = tied([[arrange, (to) => to.place]])
  const changed = (/** @type {Place} */ p) => p.base !== p.bundle || p.on.length > 0 || p.off.length > 0
  return show(list, () => h('div.w-fill', browse({
    label: 'Places', items: () => now().places, key: (p) => p.name, chosen, focus: true,
    row: (p) => [h('b.clip', () => p().title), st(() => (p().problems.length ? 'fail' : changed(p()) ? 'on' : 'off'), () => (p().problems.length ? 'has a mistake' : changed(p()) ? 'changed' : 'as it came')), h('span.muted.clip', () => `${number(p().tools.length)} ${p().tools.length === 1 ? 'tool' : 'tools'}`)],
    detail: (p) => place(p, now, arrange, changed, went), empty: () => empty('No place is there'),
  })), { what: 'The places' })
}

/** @param {() => Place} p @param {() => import('./shared.js').Listing} now @param {import('../../link/act.js').Action<any, any>} arrange @param {(p: Place) => boolean} changed @param {ReturnType<typeof tied>} went */
function place(p, now, arrange, changed, went) {
  const name = p().name
  // What a new conversation there is offered leaves out what cannot run.
  const offer = load(() => { p().tools; return ToolService.List({ place: name }) }, { name: 'What the place is offered' })
  const has = (/** @type {import('../../gen/tools.js').Set} */ s) => { if (p().off.includes(s.name)) return false; if (p().on.includes(s.name)) return true; const reached = new Set(p().tools.map((t) => t.tool)), mine = s.tools.filter((t) => !s.disabled.includes(t)); return mine.length > 0 && mine.every((t) => reached.has(t)) }
  const title = (/** @type {string} */ tool) => now().tools.find((t) => t.name === tool)?.title ?? tool
  const base = { get value() { return p().base }, set value(v) { if (v !== p().base) arrange.run({ place: name, base: v === p().bundle ? '' : v }) } }
  return h('div.scroll',
    h('div.dh', h('div.row.apart', h('h2', () => p().title), when(() => changed(p()), () => button({ title: 'Put it back', run: () => { arrange.run({ place: name, reset: true }) } }, { kind: 'no', action: arrange }))), h('p.help', () => p().about)), went.shown(name),
    () => p().problems.map((x) => h('div.pad', note('warn', x))),
    () => facts([['Tools', `${number(p().tools.length)}${offer.value ? `, ${number(offer.value.offered.length)} of them can run` : ''}`], ['Adds to every request', `${number(p().tokens)} tokens`], ['New tools of extensions and servers', p().open ? 'come in by themselves' : 'stay out']]),
    h('div.pad.stack', label('What it starts from'), h('div.narrow', choices({ label: 'What it starts from', value: base, options: () => now().sets.map((s) => ({ value: s.name, title: s.title || s.name, badge: s.name === p().bundle ? 'as it came' : undefined })), disabled: () => arrange.pending.value }))),
    h('div.pad', label('Toolsets')),
    table({
      label: `Toolsets of ${p().title}`, items: () => now().sets.filter((s) => s.name !== p().base), key: (s) => s.name, commands: (s) => [{ title: has(s) ? `Turn ${s.title || s.name} off here` : `Turn ${s.title || s.name} on here`, key: 'Space', run: () => { arrange.run({ place: name, turn: [s.name], on: !has(s) }) } }],
      columns: [{ title: 'On here', width: '80px', cell: (s) => toggle({ label: s().title || s().name, bare: true, tab: false, on: () => has(s()), run: (on) => { arrange.run({ place: name, turn: [s().name], on }) }, disabled: () => arrange.pending.value }) },
        { title: 'Toolset', class: 'name', cell: (s) => h('div.w-two', () => s().title || s().name, h('div.muted.w-toolname', () => s().name)) }, { title: 'What it holds', class: 'desc', wide: true, cell: (s) => () => s().about }, { title: 'Tokens', right: true, cell: (s) => () => number(s().tokens) }],
    }),
    h('details.pad', h('summary', () => `Every tool a conversation gets there, and why`), choose(() => p().tools, (all) => all.map((t) => h('div.line.row', offer.value && !offer.value.offered.includes(t.tool) ? st('warn', 'cannot run') : null, h('b', title(t.tool)), h('span.help', t.from))))))
}
