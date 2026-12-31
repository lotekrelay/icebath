// What a person allows has to have been on screen, all of it, first. judged is a part that scrolls by itself and keeps how much of what it
// holds was seen, counted from its start without a gap: a jump to the end does not count for what was jumped over. A place counts as on screen
// while nothing cuts it off and nothing lies over it.

import { h } from '../core/dom.js'
import { layer } from '../core/keys.js'
import { computed, effect, onCleanup, signal, untrack } from '../core/signal.js'

/** How long a place has to be on screen to count as seen. What rushes past does not. */
const DWELL = 90
/** How often it looks again while it is on screen and nothing told it that something moved, such as a notice that lies over it and goes. */
const REST = 300
/** The height of a line inside, which parts.css gives everything in it. */
const LINE = 21
/** What is seen is counted in fields of at most this size. One point in the middle of a field stands for all of it, so what lies over the text and is
 * at least as large as a field is found. */
const HIGH = 7, WIDE = 32

/** @typedef {ReturnType<typeof judged>} Judged */
/** @typedef {{ left: number, right: number, top: number, bottom: number }} Box In the measures of the window. */

/** Whether something inside is cut off by its own edges, where scrolling the whole of it never shows the rest. @param {Element} inside */
const cuts = (inside) => [...inside.querySelectorAll('*')].some((e) => {
  if (e.scrollWidth <= e.clientWidth + 1 && e.scrollHeight <= e.clientHeight + 1) return false
  const { overflowX, overflowY, display } = getComputedStyle(e)
  return display !== 'inline' && (overflowX !== 'visible' || overflowY !== 'visible')
})

/**
 * @param {string} label What it holds, for a screen reader.
 * @param {...import('../core/dom.js').Child} children What it holds. It is made once: something else to judge is another one, which starts over.
 */
export function judged(label, ...children) {
  const inside = h('div.judged-in', ...children)
  const el = h('div.judged', { tabindex: 0, role: 'region', 'aria-label': label }, inside)
  /** How far down it was seen, and how tall all of it is. It is 0 tall until it is laid out, and then nothing of it was seen. */
  const seen = signal(0), total = signal(0)
  /** Whether a part of it can never be on screen, and whether something lies over it now. */
  const cut = signal(false), covered = signal(false)
  const done = computed(() => total.value > 0 && !cut.value && seen.value >= total.value - 1)
  let height = 0, width = 0, across = 0, rows = 0, columns = 0
  /** The fields that were seen, row by row, and the first row that is not seen whole. */
  let fields = new Uint8Array(0), first = 0
  /** What was on screen when it was looked at last: where that began and ended, and the fields that were not seen yet. @type {{ from: number, to: number, open: Set<number> } | null} */
  let before = null
  let last = 0
  /** Whether it is out of the window or its page does not show. */
  let away = false
  /** @type {any} */
  let timer = 0

  /** The part of the window it shows in, null for none. @returns {Box | null} */
  function present() {
    if (!el.checkVisibility({ visibilityProperty: true, opacityProperty: true, contentVisibilityAuto: true })) return null
    const box = el.getBoundingClientRect()
    let left = box.left + el.clientLeft, top = box.top + el.clientTop, right = left + el.clientWidth, bottom = top + el.clientHeight
    for (let up = el.parentElement; up; up = up.parentElement) {
      if (getComputedStyle(up).overflow === 'visible') continue
      const clip = up.getBoundingClientRect()
      top = Math.max(top, clip.top); bottom = Math.min(bottom, clip.bottom); left = Math.max(left, clip.left); right = Math.min(right, clip.right)
    }
    // A keyboard on the screen and a pinch leave a part of the window in sight.
    const view = window.visualViewport
    const x = view?.offsetLeft ?? 0, y = view?.offsetTop ?? 0
    top = Math.max(top, y); left = Math.max(left, x)
    bottom = Math.min(bottom, y + (view?.height ?? innerHeight), innerHeight); right = Math.min(right, x + (view?.width ?? innerWidth), innerWidth)
    return bottom - top < 1 || right - left < 1 ? null : { left, right, top, bottom }
  }

  /** Measures it. Lines that break in other places and a text that grew are something else to read, except that what was seen whole stays seen in another width. */
  function measure() {
    const tall = el.clientHeight ? el.scrollHeight : 0
    // A page that does not show has no size. What was seen of it counts again when it is back as it was.
    if (!tall) { total.value = 0; return }
    if (tall === height && width === el.clientWidth && across === el.scrollWidth) { total.value = tall; return }
    const whole = height > 0 && first === rows && !cut.peek() && width !== el.clientWidth
    height = tall
    width = el.clientWidth
    across = el.scrollWidth
    rows = Math.ceil(tall / HIGH)
    columns = Math.ceil(across / WIDE)
    fields = new Uint8Array(whole ? 0 : rows * columns)
    first = whole ? rows : 0
    before = null
    cut.value = cuts(inside)
    total.value = tall
    seen.value = whole ? tall : 0
  }

  /** The fields in sight that were not seen yet, and where what is in sight begins and ends. @param {Box} at */
  function open(at) {
    const box = el.getBoundingClientRect()
    const x = box.left + el.clientLeft - el.scrollLeft, y = box.top + el.clientTop - el.scrollTop
    const high = total.peek() / rows, wide = across / columns
    /** @type {Set<number>} */
    const found = new Set()
    let over = false
    for (let row = Math.max(first, Math.floor((at.top - y) / high)); row < rows && y + (row + 1) * high <= at.bottom + 1; row++) {
      if (y + row * high < at.top - 1) continue
      for (let column = 0; column < columns; column++) {
        const start = x + column * wide
        if (fields[row * columns + column] || start < at.left - 1 || start + wide > at.right + 1) continue
        const hit = document.elementFromPoint(start + wide / 2, y + (row + 0.5) * high)
        if (hit && el.contains(hit)) found.add(row * columns + column)
        else over = true
      }
    }
    covered.value = over
    return { from: at.top - y, to: at.bottom - y, open: found }
  }

  function look() {
    clearTimeout(timer)
    timer = 0
    last = performance.now()
    // What tells it to look again when that ends: the observers, the layer, and the document.
    const rests = away || document.hidden || !el.isConnected || !!el.closest('[inert]')
    measure()
    if (rests || !total.peek() || done.peek()) { before = null; covered.value = false; return }
    const at = present(), now = at && open(at), was = seen.peek()
    if (!now) covered.value = false
    else if (before && Math.max(now.from, before.from) <= was + 1) {
      for (const field of now.open) if (before.open.has(field)) fields[field] = 1
      while (first < rows && fields.subarray(first * columns, (first + 1) * columns).every(Boolean)) first++
      seen.value = first === rows ? total.peek() : first * (total.peek() / rows)
    }
    const moves = now?.from !== before?.from || now?.to !== before?.to || now?.open.size !== before?.open.size || seen.peek() !== was
    before = now
    if (!done.peek()) next(moves ? DWELL : REST)
  }
  /** @param {number} wait */
  const next = (wait) => { clearTimeout(timer); timer = setTimeout(look, wait) }
  // Two looks are always that far apart, so a place that both of them find was there that long.
  const moved = () => next(Math.max(0, DWELL - (performance.now() - last)))

  // A change of its size counts after all of it was seen too: more to read may have come.
  const sizes = new ResizeObserver(moved)
  sizes.observe(el)
  sizes.observe(inside)
  const sight = new IntersectionObserver((all) => { away = !all[all.length - 1].isIntersecting; moved() })
  sight.observe(el)
  // What opens over the page puts the page out of reach, and gives it back when it closes.
  effect(() => { layer.value; untrack(moved) })
  /** @type {[EventTarget | null, string][]} */
  const told = [[document, 'scroll'], [document, 'visibilitychange'], [window, 'resize'], [window.visualViewport, 'resize'], [window.visualViewport, 'scroll']]
  for (const [from, type] of told) from?.addEventListener(type, moved, { capture: true, passive: true })
  onCleanup(() => {
    clearTimeout(timer)
    sizes.disconnect()
    sight.disconnect()
    for (const [from, type] of told) from?.removeEventListener(type, moved, { capture: true })
  })

  return {
    el, done,
    /** Whether something lies over it, so reading on alone does not bring the rest in sight. */
    covered: () => covered.value,
    /** How many lines have not been on screen. */
    hidden: () => (done.value || !total.value ? 0 : Math.max(1, Math.round((total.value - seen.value) / LINE))),
    /** Reads on from the first place that has not been on screen, with the line before it for the eye. After a jump to the end that leads back up. */
    more() {
      el.focus({ preventScroll: true })
      el.scrollIntoView({ block: 'nearest', behavior: 'instant' })
      const column = across > width ? fields.subarray(first * columns, (first + 1) * columns).findIndex((f) => !f) : 0
      el.scrollTo({ top: Math.max(0, seen.peek() - LINE), left: Math.max(0, (column - 1) * WIDE), behavior: 'instant' })
    },
  }
}
