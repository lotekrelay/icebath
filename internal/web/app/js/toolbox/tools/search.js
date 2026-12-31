// Tool search as the agent uses it: what it finds for some words among the tools that are looked up when they are needed.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { ToolService } from '../../gen/tools.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { did, note as noted } from '../../link/outcome.js'
import { area, form } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { empty, facts, label, show, st } from '../../ui/parts.js'

/** @param {import('./shared.js').Source} list */
export function searchPart(list) {
  const text = signal(''), got = signal(/** @type {import('../../gen/tools.js').SearchResponse | null} */ (null))
  const words = { on: 'always', off: 'never', auto: 'when the tools take a lot of room' }
  const find = act('Search the tools', () => ToolService.Search({ queries: text.peek().split('\n').map((q) => q.trim()).filter(Boolean) }), (a) => { if (stayed()) got.value = a; return a.total ? did() : noted('No tool can be looked up now: every tool is in each request already.') })
  return show(list, (now) => [
    () => { const s = now().searching; return s ? [h('div.dh', h('div.row', h('h2', 'Tool search'), st(s.on ? 'ok' : 'off', s.on ? 'on for a new conversation' : 'off for a new conversation')), h('p.help', s.about)), facts([['Used', words[/** @type {keyof typeof words} */ (s.when)] ?? s.when], ['Tools it could find', number(s.found)], ['They weigh', `${number(s.tokens)} tokens`], ['It starts at', `${number(s.threshold)} tokens`], ['Lists their names', s.listing]])] : null },
    h('div.pad.stack', form({ action: find, submit: 'Search', run: () => find.run(), ready: () => !!text.value.trim() }, area({ label: 'What the agent looks for, one thing per line', value: text, rows: 3, placeholder: 'create an issue' })),
      when(() => !!got.value?.total, () => () => (got.value?.answers ?? []).map((a) => h('section.stack', label(a.query), a.tools.length ? a.tools.map((t) => h('div.line', h('div.row', h('b', t.title || t.name), h('span.muted', [t.name, t.group].filter(Boolean).join(', '))), h('p.help.w-lines', t.description))) : empty('Nothing fits', 'The agent would find no tool with these words.')))),
    )], { what: 'Tool search' })
}
