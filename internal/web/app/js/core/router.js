// Where the person is. Every page and every item has an address, /webapp/<page>/<item>?<more>, and going somewhere adds a step to the
// history, so Esc and the browser's own back button walk the same way.

import { signal } from './signal.js'

/**
 * @typedef {object} Place
 * @property {string} page The ID of the page.
 * @property {string} item What it is opened on, such as an ID or a section key. Empty for none.
 * @property {Record<string, string>} more Named parts of what it shows, such as a tab or a filter.
 */

let base = '/'

/** @param {string} href @returns {Place} */
export function parse(href) {
  const url = new URL(href, location.origin)
  const [page = '', ...rest] = url.pathname.startsWith(base) ? url.pathname.slice(base.length).split('/') : []
  return { page: safe(page), item: safe(rest.join('/')), more: Object.fromEntries(url.searchParams) }
}

/** @param {string} text */
function safe(text) { try { return decodeURIComponent(text) } catch { return text } }

/** The address of a place. @param {string} page @param {string} [item] @param {Record<string, string | undefined | null>} [more] */
export function address(page, item = '', more = {}) {
  const query = new URLSearchParams()
  for (const [k, v] of Object.entries(more)) if (v) query.set(k, v)
  const q = query.toString()
  // A slash inside an item stays readable. Everything else that has a meaning in an address is escaped.
  return base + encodeURIComponent(page) + (item ? '/' + item.split('/').map(encodeURIComponent).join('/') : '') + (q ? '?' + q : '')
}

/** Where the window is. @type {import('./signal.js').Signal<Place>} */
export const at = signal(/** @type {Place} */ ({ page: '', item: '', more: {} }), (a, b) => JSON.stringify(a) === JSON.stringify(b))
/** Counts the times the person went somewhere, the same place included. */
export const visits = signal(0)
/** How many steps back there are inside the client. */
export const depth = signal(0)

/** Starts at the address the page was loaded with. @param {string} folder */
export function startRouter(folder) {
  base = folder
  depth.value = history.state?.depth ?? 0
  at.value = parse(location.href)
  addEventListener('popstate', () => {
    depth.value = history.state?.depth ?? 0
    at.value = parse(location.href)
    visits.value++
  })
}

let settling = false
/** Runs f so that going somewhere takes the place of the present step, for the page a launch opens. @param {() => void} f */
export function replacing(f) {
  settling = true
  try { f() } finally { settling = false }
}

/** Goes to an address. Going where the window is adds no step. @param {string} href @param {{ replace?: boolean }} [options] */
export function go(href, { replace = false } = {}) {
  const same = new URL(href, location.origin).href === location.href
  if (replace || same || settling) history.replaceState({ depth: depth.peek() }, '', href)
  else { history.pushState({ depth: depth.peek() + 1 }, '', href); depth.value++ }
  at.value = parse(href)
  visits.value++
}

/** Notes something about the place in its address without going anywhere, such as an open tab. @param {Record<string, string | undefined | null>} more @param {string} [item] */
export function note(more, item) {
  const now = at.peek()
  const next = { ...now.more, ...more }
  const href = address(now.page, item ?? now.item, next)
  history.replaceState({ depth: depth.peek() }, '', href)
  at.value = parse(href)
}

/** Goes back one step. It returns false at the first one. */
export function back() {
  if (depth.peek() <= 0) return false
  history.back()
  return true
}
