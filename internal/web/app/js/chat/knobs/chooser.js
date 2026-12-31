// A filter over a list of choices. The arrows walk the list while the person types, and Enter takes the marked one.

import { each, h } from '../../core/dom.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { growing } from '../../ui/list.js'
import { st } from '../../ui/parts.js'
import { keyOf } from './choices.js'

/** @typedef {import('./choices.js').Choice} Choice */

let count = 0

/**
 * @param {object} o
 * @param {string} o.name
 * @param {() => Choice[]} o.items What the filter leaves.
 * @param {(c: Choice) => boolean} o.inForce
 * @param {(c: Choice | undefined) => void} o.take
 * @param {import('../../core/signal.js').Signal<string>} o.query
 * @param {() => boolean} o.ready Whether the choices are here.
 * @param {() => boolean} o.busy
 * @param {string} [o.nothing] Why there are no choices.
 * @param {boolean} [o.plain] The way back to the default stays in its group.
 */
export function chooser({ name, items, inForce, take, query, ready, busy, nothing, plain }) {
  const { some, end, reach, reset } = growing(items)
  const marked = signal('')
  const present = computed(() => {
    const all = items()
    if (all.some((c) => keyOf(c) === marked.value)) return marked.value
    const now = query.value ? all[0] : all.find(inForce)
    return now ? keyOf(now) : ''
  })
  const id = `picker${++count}`
  const idOf = (/** @type {string} */ key) => `${id}-${key.replace(/\s/g, '-')}`
  /** @type {HTMLElement} */
  let box
  const inView = () => queueMicrotask(() => box?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }))
  const mark = (/** @type {string} */ key) => {
    marked.value = key
    const i = items().findIndex((c) => keyOf(c) === key)
    if (i >= 0) reach(i)
    inView()
  }
  const move = (/** @type {number} */ by) => {
    const all = items(), i = all.findIndex((c) => keyOf(c) === present.value)
    if (all.length) mark(keyOf(all[Math.min(all.length - 1, Math.max(0, i + by))]))
  }
  // Enter that came before the list did takes the first one that fits once it is here.
  const early = signal(false)
  effect(() => { if (early.value && ready()) untrack(() => { early.value = false; take(items().find((c) => keyOf(c) === present.value)) }) })
  /** @param {KeyboardEvent} e */
  const keys = (e) => {
    const step = { ArrowDown: 1, ArrowUp: -1, PageDown: 10, PageUp: -10 }[e.key]
    if (step) move(step)
    else if (e.key === 'Enter' && !e.isComposing) { if (!e.repeat) early.value = true }
    else return
    e.preventDefault()
  }

  const row = (/** @type {{ readonly value: Choice, peek(): Choice }} */ c) => {
    const key = keyOf(c.peek())
    return h('div.pick', {
      id: idOf(key), role: 'option', 'aria-selected': () => String(present.value === key), 'aria-disabled': () => (c.value.off ? 'true' : null), 'aria-current': () => (inForce(c.value) ? 'true' : null),
      onclick: () => { take(c.peek()) },
    }, h('span.at', () => (inForce(c.value) ? st('done', 'In use', { bare: true }) : null)), h('b', () => c.value.title), h('span.end.num', () => c.value.end),
    () => (c.value.off || c.value.about ? h('span.help', { class: { wrong: () => !!c.value.warn } }, c.value.off || c.value.about) : null))
  }
  const rows = () => {
    let last = ''
    return some.value.flatMap((c) => {
      const line = { key: keyOf(c), c, head: '' }, group = c.pick.clear && !plain ? '' : c.group
      if (!group || group === last) return [line]
      last = group
      return [{ key: `head ${group}`, c, head: group }, line]
    })
  }
  const list = () => h('div.picks', { id, role: 'listbox', 'aria-label': name, ref: (/** @type {HTMLElement} */ el) => { box = el; inView() } },
    each(rows, (r) => r.key, (r) => (r.peek().head ? h('div.label.plain', { role: 'presentation' }, r.peek().head) : row({ get value() { return r.value.c }, peek: () => r.peek().c })),
      () => h('p.help.none', () => (query.value ? `Nothing here has “${query.value}” in it.` : nothing ?? 'The server offers no choice here.'))), end)
  const filter = h('div.filter', h('input.in', {
    type: 'text', role: 'combobox', 'aria-label': `Find in ${name}`, placeholder: 'Type to filter', autocomplete: 'off', spellcheck: false, 'data-focus': true, value: query,
    'aria-expanded': 'true', 'aria-controls': id, 'aria-autocomplete': 'list', 'aria-activedescendant': () => (present.value ? idOf(present.value) : null),
    oninput: (/** @type {any} */ e) => { query.value = e.target.value; marked.value = ''; reset() }, onkeydown: keys,
  }), () => (busy() || early.value ? st('run', 'Working') : null))
  return { filter, list: list }
}
