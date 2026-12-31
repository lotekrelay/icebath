// Lists: a table, and a list beside the detail of what is chosen in it.

import { choose, each, h, when } from '../core/dom.js'
import { SHOWN, useCommands } from '../core/keys.js'
import { computed, effect, inject, onCleanup, signal, untrack } from '../core/signal.js'
import { enter } from '../core/rows.js'
import { button, empty as nothing } from './parts.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../core/keys.js').Command} Command */

/**
 * The part of a long list that is on the page: it grows as the person scrolls or moves down, so ten thousand rows open as fast as fifty.
 * @template T
 * @param {() => readonly T[]} all @param {number} [step]
 */
export function growing(all, step = 100) {
  const most = signal(step)
  const some = computed(() => all().slice(0, most.value))
  const more = () => { if (most.peek() < untrack(all).length) most.update((n) => n + step) }
  const end = h('div.more', { 'aria-hidden': 'true', hidden: () => most.value >= all().length })
  // The list may scroll by itself or with the page, so the end is looked for ahead of either edge.
  const seen = new IntersectionObserver((entries) => { if (entries.some((x) => x.isIntersecting)) more() }, /** @type {any} */ ({ rootMargin: '800px', scrollMargin: '800px' }))
  seen.observe(end)
  onCleanup(() => seen.disconnect())
  return { some, end, more, /** Starts over at the top, such as for another filter. */ reset: () => { most.value = step }, /** Brings an item onto the page. @param {number} i */ reach: (/** @type {number} */ i) => { if (i >= most.peek()) most.value = i + step } }
}

/**
 * Scrolls a list to its chosen row when another one is chosen, such as by a link from another page: the focus that comes to a page moves
 * nothing, and the row may be far below the edge. A row in sight stays where it is, the focus stays where it is, and a person who scrolls away from the
 * chosen row is left alone.
 * @param {HTMLElement} list @param {() => string} chosen The key of the row, empty for none. @param {string} row Finds it in the list.
 */
function follow(list, chosen, row) {
  const page = inject(SHOWN)
  let last = ''
  effect(() => {
    const key = chosen()
    // A page that does not show has no layout to scroll in, so this waits until it does.
    if (!key || key === last || page?.value === false) return
    last = key
    queueMicrotask(() => list.querySelector(row)?.scrollIntoView({ block: 'nearest', inline: 'nearest' }))
  })
}

/**
 * @template T
 * @typedef {object} Column
 * @property {string} title
 * @property {(item: () => T) => Child} cell item is live: read it inside functions.
 * @property {boolean} [right] Numbers go to the right.
 * @property {string} [width]
 * @property {string} [class] name for the column that names the row, desc for prose.
 * @property {boolean} [wide] Left out on a phone.
 */

/**
 * A table whose rows the arrows move in. Enter opens a row, and commands of the row work on it by their keys.
 * @template T
 * @param {{ label: string, items: () => readonly T[], key: (item: T) => string, columns: Column<T>[], open?: (item: T) => void, commands?: (item: T) => Command[],
 *   group?: (item: T) => string, selected?: () => string, empty?: () => Child }} o
 */
export function table({ label, items, key, columns, open, commands, group, selected, empty = () => nothing('Nothing here') }) {
  const { some, end, reach } = growing(items)
  const at = signal(/** @type {string | null} */ (null))
  if (commands) useCommands(() => { const k = at.value; const item = k === null ? undefined : items().find((i) => key(i) === k); return item ? commands(item) : [] })
  /** Rows with a heading before the first of each group. @returns {{ k: string, head?: string, item?: T }[]} */
  const lines = () => {
    let last = ''
    return some.value.flatMap((item) => {
      const g = group?.(item) ?? ''
      const line = { k: key(item), item }
      if (!g || g === last) return [line]
      last = g
      return [{ k: `group ${g}`, head: g }, line]
    })
  }
  /** @param {any} el */
  const rows = (el) => {
    if (selected) follow(el, () => { const k = selected(), i = k ? items().findIndex((x) => key(x) === k) : -1; if (i >= 0) untrack(() => reach(i)); return i >= 0 ? k : '' }, '[aria-selected="true"]')
  }
  return [h('table.grid', { 'aria-label': label, 'data-keep': '' },
    h('thead', h('tr', columns.map((c) => h('th', { class: `${c.right ? 'r' : ''} ${c.wide ? 'wide' : ''}`, scope: 'col', style: c.width ? { width: c.width } : {} }, c.title)))),
    h('tbody', { ref: rows, 'data-rows': '', onfocusout: (/** @type {FocusEvent} */ e) => { if (!(/** @type {Element} */ (e.currentTarget)).contains(/** @type {Node | null} */ (e.relatedTarget)) && e.relatedTarget) at.value = null } },
      each(lines, (l) => l.k, (l) => (l.peek().head
        ? h('tr.group', h('td', { colspan: columns.length }, l.peek().head))
        : h('tr', {
          'data-row': '', tabindex: -1, 'aria-selected': () => (selected && selected() === l.value.k ? 'true' : null), onfocusin: () => { at.value = l.peek().k },
          onclick: (/** @type {MouseEvent} */ e) => { if (open && !(/** @type {Element} */ (e.target)).closest('button,a,input,select')) open(/** @type {T} */ (l.peek().item)) },
          onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Enter' && e.target === e.currentTarget && open) { e.preventDefault(); open(/** @type {T} */ (l.peek().item)) } },
        }, columns.map((c) => h('td', { class: `${c.right ? 'r' : ''} ${c.class ?? ''} ${c.wide ? 'wide' : ''}` }, c.cell(() => /** @type {T} */ (l.value.item)))))), () => h('tr', h('td', { colspan: columns.length }, empty()))))),
  end]
}

/**
 * A list with the detail of the chosen item beside it. On a phone the list is a strip above the detail.
 *
 * The commands of an item are one list: Enter runs the first, their buttons stand in the detail with their keys on them, and ? shows them.
 * @template T
 * @param {{ label: string, items: () => readonly T[], key: (item: T) => string, chosen: { value: string }, row: (item: () => T) => Child,
 *   detail: (item: () => T) => Child, commands?: (item: T) => Command[], need?: (item: T) => boolean, empty?: () => Child, focus?: boolean }} o chosen is a signal, or
 *   anything with a value that reads and writes the address, such as visit.item.
 */
export function browse({ label, items, key, chosen, row, detail, commands, need, empty = () => nothing('Nothing here'), focus }) {
  const { some, end, reach } = growing(items)
  /** The row the focus was on last. It stays the item that shows when another one comes above it, so the keys go on working on what the person sees. */
  const stood = signal('')
  const present = computed(() => {
    const all = items()
    const place = (/** @type {string} */ k) => (k ? all.findIndex((x) => key(x) === k) : -1)
    const asked = place(chosen.value), i = asked >= 0 ? asked : place(stood.value)
    if (i >= 0) untrack(() => reach(i))
    return i >= 0 ? key(all[i]) : all.length ? key(all[0]) : ''
  })
  /** The focus on a row goes along when another item is the chosen one, such as one that a dialog made and that is in the list only now, or the next one
   * after the row with the focus was removed. The keys work on that item either way. @param {HTMLElement} list */
  const along = (list) => {
    /** Whether the person is on a row, or was until that row went away. */
    let within = false
    // The focus somewhere else means that the person, or the page, went on from there.
    const at = (/** @type {FocusEvent} */ e) => { within = e.target instanceof Element && list.contains(e.target) && e.target.matches('[data-row]') }
    document.addEventListener('focusin', at)
    onCleanup(() => document.removeEventListener('focusin', at))
    list.addEventListener('focusout', (e) => { const from = e.target; queueMicrotask(() => { if (from instanceof Node && from.isConnected && !list.contains(document.activeElement)) within = false }) })
    effect(() => {
      if (!present.value) return
      queueMicrotask(() => {
        const at = document.activeElement, row = /** @type {HTMLElement | null} */ (list.querySelector('[aria-current="true"]'))
        if (within && row && at !== row && (!at || at === document.body || (at.matches('[data-row]') && list.contains(at)))) row.focus({ preventScroll: true })
      })
    })
  }
  const item = () => /** @type {T} */ (items().find((x) => key(x) === present.value))
  if (commands) useCommands(() => (present.value && item() ? commands(item()) : []))
  return h('div.split', { class: { lone: () => !items().length }, 'data-keep': '', 'data-focus': focus },
    h('div.l', { ref: (/** @type {any} */ el) => { follow(el, () => present.value, '[aria-current]'); along(el) }, 'data-rows': '', role: 'listbox', 'aria-label': label },
      each(some, key, (it) => h('button.srv', {
        type: 'button', 'data-row': '', tabIndex: () => (present.value === key(it.value) ? 0 : -1), role: 'option', class: { need: () => !!need?.(it.value) },
        'aria-selected': () => String(present.value === key(it.value)), 'aria-current': () => (present.value === key(it.value) ? 'true' : null),
        // The focus lands on the item that shows by itself, such as on arrival. That chooses nothing, so a link to an item the list does not have
        // yet still leads to it once it is there.
        onfocus: () => { const k = key(it.peek()), other = k !== present.peek(); stood.value = k; if (other) chosen.value = k }, onclick: () => { chosen.value = key(it.peek()) },
        onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Enter' && commands) { e.preventDefault(); commands(it.peek()).find((c) => c.when?.() !== false)?.run(e) } },
      }, row(() => it.value))), end),
    h('div.d', when(() => items().length > 0, () => choose(() => present.value, () => detail(lastly(item))), empty)))
}

/** An item that just left the list keeps its last value until its detail is gone. @template T @param {() => T} read @returns {() => T} */
function lastly(read) {
  /** @type {T} */
  let last
  return () => (last = read() ?? last)
}

/** The buttons of an item's commands. The first one is the main one. @param {() => Command[]} commands @param {{ go?: boolean }} [options] */
export const commandButtons = (commands, { go = false } = {}) => h('div.row.acts', each(() => commands().filter((c) => c.when?.() !== false), (c) => c.title,
  (c, i) => button({ title: c.peek().title, key: c.peek().key, run: (e) => c.peek().run(e) }, { register: false, kind: c.peek().danger ? 'no' : go && i.value === 0 ? 'go' : '' })))

/** Goes to the first row of the list in an element, such as from the filter above it. @param {Element | null | undefined} el */
export function intoList(el) {
  const row = /** @type {HTMLElement | null | undefined} */ (el?.querySelector('[data-row][tabindex="0"]') ?? el?.querySelector('[data-row]'))
  if (row) enter(row)
}
