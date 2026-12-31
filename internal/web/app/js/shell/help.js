// The keys that work here, in the ? dialog. They come from the commands themselves, so the list is never wrong.

import { h } from '../core/dom.js'
import { commands, shownKey } from '../core/keys.js'
import { untrack } from '../core/signal.js'
import { dialog, overlays } from '../ui/overlay.js'
import { label } from '../ui/parts.js'
import { places } from './registry.js'
import { title } from './layout.js'

export function help() {
  if (overlays.peek().length) return
  const all = untrack(commands)
  /** @type {Map<string, [string, string][]>} */
  const groups = new Map()
  const add = (/** @type {string} */ g, /** @type {string} */ key, /** @type {string} */ what) => {
    const list = groups.get(g) ?? []
    if (!list.some(([k]) => k === key)) list.push([key, what])
    groups.set(g, list)
  }
  for (const c of all) if (c.key) add(c.group ?? (title.peek() || 'This page'), shownKey(c.key), c.title)
  const first = places[0]
  add('Anywhere', `g ${first.letter}`, `Go to ${first.title}. ${places.slice(1).map((p) => p.letter).join(' ')} go to the rest`)
  add('In a list', '↑ ↓', 'Move')
  add('In a list', 'Enter', 'Open or edit')
  add('In a list', 'Home End', 'First, last')
  const order = [...groups].sort(([a], [b]) => Number(b === 'Anywhere') - Number(a === 'Anywhere') || Number(a === 'In a list') - Number(b === 'In a list'))
  dialog('Keys', () => [h('div.keyhelp', order.map(([g, list]) => h('section', label(g), list.map(([key, what]) => h('div', h('kbd', key), h('span.sans', what)))))), h('p.help.after', 'The terminal client uses the same keys.')], { focus: 'self' })
}
