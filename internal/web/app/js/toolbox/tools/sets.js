// The toolsets: tools under one name, and what each is made of.

import { h, when } from '../../core/dom.js'
import { settingLink } from '../../shell/nav.js'
import { number } from '../../ui/format.js'
import { browse, commandButtons } from '../../ui/list.js'
import { empty, facts, label, note, show, st, tag } from '../../ui/parts.js'
import { tied } from '../tied.js'
import { turning } from './shared.js'

/** @typedef {import('../../gen/tools.js').Set} Toolset */

/** @param {import('../../shell/registry.js').Visit} visit @param {import('./shared.js').Source} list */
export function setsPart(visit, list) {
  const chosen = visit.param('set'), turn = turning(list), went = tied([[turn, (_, __, at) => at]])
  const now = () => /** @type {import('./shared.js').Listing} */ (list.value)
  const title = (/** @type {string} */ name) => now().tools.find((t) => t.name === name)?.title ?? now().sets.find((s) => s.name === name)?.title ?? name
  const on = (/** @type {Toolset} */ s) => s.tools.length - s.disabled.length
  /** @param {Toolset} s @returns {[import('../../ui/parts.js').Mark, string]} */
  const standing = (s) => (s.problems.length ? ['fail', 'has a mistake'] : !on(s) ? ['off', 'off'] : s.off ? ['off', 'off unless a place adds it'] : s.disabled.length ? ['warn', `${number(on(s))} of ${number(s.tools.length)} on`] : ['ok', 'on'])
  const commands = (/** @type {Toolset} */ s) => [{ title: 'Turn its tools on', when: () => s.disabled.length > 0, run: () => { turn.run([s.name], true, s.name) } }, { title: 'Turn its tools off', when: () => on(s) > 0, run: () => { turn.run([s.name], false, s.name) } }]
  return show(list, () => h('div.w-fill', h('div.set-h', h('p.help.grow', 'A toolset is a name for tools that go together. A place such as a chat app starts from one.'), h('a.btn.sm', { href: settingLink('tools.toolsets') ?? settingLink('tools') ?? '' }, 'Make one of your own')), browse({
    label: 'Toolsets', items: () => now().sets, key: (s) => s.name, chosen, focus: true, commands,
    row: (s) => [h('b.clip', () => s().title || s().name), st(() => standing(s())[0], () => standing(s())[1]), h('span.muted.clip', () => `${s().name}, ${number(s().tools.length)} ${s().tools.length === 1 ? 'tool' : 'tools'}`)],
    detail: (s) => h('div.scroll', h('div.dh', h('div.row.apart', h('div.row', h('h2', () => s().title || s().name), st(() => standing(s())[0], () => standing(s())[1]), when(() => s().own, () => tag('yours', { ice: true }))), commandButtons(() => commands(s()))), h('p.help', () => s().about)), went.shown(s().name),
      () => s().problems.map((p) => h('div.pad', note('warn', p))),
      () => facts([['Name', s().name], ['Tools', number(s().tools.length)], ['Adds to every request', `${number(s().tokens)} tokens`], ...(s().loose ? [/** @type {[string, any]} */ (['Where', 'in every place that takes new tools'])] : [])]),
      h('div.pad.stack', when(() => s().members.length > 0, () => [label('Made of'), h('div.row.w-cats', () => s().members.map((m) => tag(title(m), { title: m })))]), label('Its tools'),
        () => (s().tools.length ? s().tools.map((t) => h('div.line.row', st(s().disabled.includes(t) ? 'off' : 'ok', s().disabled.includes(t) ? 'off' : 'on'), h('b', title(t)), h('span.muted', t))) : empty('It has no tools', 'What it is made of brings none.')))),
    empty: () => empty('No toolset is there'),
  })), { what: 'The toolsets' })
}
