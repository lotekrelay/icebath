// Lists the arrows move in. An element with data-rows holds elements with data-row. The Tab key reaches one of them, the one the person was
// on last, and the arrows, Home and End move from there. data-rows="x" moves left and right, and data-rows="grid" both ways.

import { typesIn } from './focus.js'

/** @param {Element} el @returns {HTMLElement[]} */
const rowsOf = (el) => /** @type {HTMLElement[]} */ ([...el.querySelectorAll('[data-row]')].filter((r) => r.closest('[data-rows]') === el && /** @type {HTMLElement} */ (r).checkVisibility()))

document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || !(e.target instanceof HTMLElement)) return
  const row = /** @type {HTMLElement | null} */ (e.target.closest('[data-row]'))
  const list = row?.closest('[data-rows]')
  if (!row || !list || (typesIn(e.target) && e.target !== row)) return
  const way = list.getAttribute('data-rows')
  const all = rowsOf(list), at = all.indexOf(row)
  let to = -1
  switch (e.key) {
    case 'ArrowDown': if (way !== 'x') to = way === 'grid' ? near(all, row, 1) : at + 1; break
    case 'ArrowUp': if (way !== 'x') to = way === 'grid' ? near(all, row, -1) : at - 1; break
    case 'ArrowRight': if (way) to = at + 1; break
    case 'ArrowLeft': if (way) to = at - 1; break
    case 'Home': to = 0; break
    case 'End': to = all.length - 1; break
    default: return
  }
  if (to < 0 || to >= all.length) { if (to === all.length || (to === -1 && e.key.startsWith('Arrow'))) list.dispatchEvent(new CustomEvent('edge', { detail: e.key })); return }
  e.preventDefault()
  enter(all[to])
})

/** Puts the focus on a row and keeps it in sight. @param {HTMLElement} row */
export function enter(row) {
  row.focus({ preventScroll: true })
  row.scrollIntoView({ block: 'nearest', inline: 'nearest' })
}

/** Brings a row of a strip into sight sideways, such as a tab the address names, without moving the page. @param {HTMLElement} strip @param {Element | null} row */
export function alongside(strip, row) {
  if (!row || strip.scrollWidth <= strip.clientWidth) return
  const s = strip.getBoundingClientRect(), r = row.getBoundingClientRect()
  if (r.left < s.left) strip.scrollLeft -= s.left - r.left
  else if (r.right > s.right) strip.scrollLeft += r.right - s.right
}

/** The row above or below in a grid. @param {HTMLElement[]} all @param {HTMLElement} row @param {number} way */
function near(all, row, way) {
  const r = row.getBoundingClientRect(), x = r.left + r.width / 2
  let best = -1, far = Infinity
  all.forEach((other, i) => {
    const o = other.getBoundingClientRect(), dy = (o.top - r.top) * way
    if (dy < r.height / 2) return
    const by = dy * 4 + Math.abs(o.left + o.width / 2 - x)
    if (by < far) { far = by; best = i }
  })
  return best
}

// The Tab key comes back to the row the person left. A control inside a row is not the row: the Tab key passes it on its way to the row it stops at, and
// moving the stop to it would send the key past every row.
document.addEventListener('focusin', (e) => {
  const row = e.target instanceof Element ? e.target.closest('[data-row]') : null
  const list = row?.closest('[data-rows]')
  if (row && list && (e.target === row || !rowStops(row))) stop(list, /** @type {HTMLElement} */ (row))
})

/** Whether a row takes the focus itself. Some only hold the control that does. @param {Element} row */
const rowStops = (row) => row.hasAttribute('tabindex') || row.matches('button,a[href],input,select,textarea')

/** @param {Element} list @param {HTMLElement} row */
function stop(list, row) {
  for (const other of list.querySelectorAll('[data-row][tabindex="0"]')) if (other !== row && other.closest('[data-rows]') === list) /** @type {HTMLElement} */ (other).tabIndex = -1
  row.tabIndex = 0
}

// A list whose stop went away, or that is new, gets one: the present item, else the first.
let looking = false
new MutationObserver(() => {
  if (looking) return
  looking = true
  queueMicrotask(() => {
    looking = false
    for (const list of document.querySelectorAll('[data-rows]')) {
      const now = list.querySelector('[data-row][tabindex="0"]')
      if (now && now.closest('[data-rows]') === list && !(/** @type {HTMLElement} */ (now).hidden)) continue
      const first = /** @type {HTMLElement | null} */ (list.querySelector('[data-row][aria-current],[data-row][aria-selected="true"],[data-row][aria-checked="true"]') ?? list.querySelector('[data-row]:not([hidden])'))
      if (first && first.closest('[data-rows]') === list) stop(list, first)
    }
  })
}).observe(document, { childList: true, subtree: true, attributes: true, attributeFilter: ['hidden'] })
