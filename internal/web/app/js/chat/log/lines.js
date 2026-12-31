// A text of any length, line by line, with a search in it. Lines are made in stretches as they come near what the person looks at, so a file of a
// million lines opens as fast as one of ten. Every line is there from the first to the last: none is ever left out.

import { h } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { PLAIN, after, colored } from './ansi.js'
import { bare } from './content.js'

const STRETCH = 200
/** From how many characters on a line is drawn in pieces, and how often what is looked for is marked in one line. */
const LONG = 20_000, MARKS = 1000

/** A text that comes in pieces, as its lines. */
export class Text {
  constructor() {
    /** @type {string[]} */
    this.lines = []
    /** Counts what was added. */
    this.size = signal(0)
    this.decoder = new TextDecoder()
  }

  /** @param {string} text */
  add(text) {
    if (!text) return
    const [first, ...rest] = text.split('\n')
    if (this.lines.length) this.lines[this.lines.length - 1] += first
    else this.lines.push(first)
    for (const line of rest) this.lines.push(line)
    this.size.update((n) => n + 1)
  }

  /** @param {Uint8Array} data @param {boolean} last */
  decode(data, last) { this.add(this.decoder.decode(data, { stream: !last })) }

  /** The lines there are. What ends with a line break has no empty line after it. */
  get count() { const n = this.lines.length; return n > 1 && this.lines[n - 1] === '' ? n - 1 : n }
}

/** @param {string} text */
export function textOf(text) { const t = new Text(); t.add(text); return t }

/**
 * @param {Text} text
 * @param {{ first: number, numbers: () => boolean, wraps: () => boolean, query: () => string, label: string }} o first is the number of the first line.
 */
export function lineView(text, { first, numbers, wraps, query, label }) {
  const inner = h('div.l-lines-in'), box = /** @type {HTMLElement} */ (h('div.l-lines', { tabindex: 0, role: 'group', 'aria-label': label, 'data-focus': true, class: { numbered: numbers, wraps } }, inner))
  /** @type {{ el: HTMLElement, made: number }[]} made is how many lines of it are on the page. */
  const parts = []
  /** The look each stretch begins with. */
  const looks = [PLAIN]
  const asked = settled(() => query().toLowerCase(), 120)
  /** What was looked for last, how far, and where it is. While a file is still read only its new lines are looked through. */
  let sought = { q: '', to: 0, at: /** @type {number[]} */ ([]) }
  /** The lines that hold what is looked for. */
  const hits = computed(() => {
    text.size.value
    const q = asked.value
    if (!q) return []
    if (sought.q !== q) sought = { q, to: 0, at: [] }
    // The last line of the last look may have grown since.
    const from = Math.max(0, sought.to - 1), out = sought.at.filter((i) => i < from)
    for (let i = from; i < text.count; i++) if (bare(text.lines[i]).toLowerCase().includes(q)) out.push(i)
    sought = { q, to: text.count, at: out }
    return out
  })
  const at = signal(-1)
  /** Which of the matches it is at. */
  const hit = signal(0)

  /** @param {number} p */
  function lookOf(p) {
    while (looks.length <= p) { const k = looks.length - 1; looks.push(after(text.lines.slice(k * STRETCH, (k + 1) * STRETCH).join('\n'), looks[k])) }
    return looks[p]
  }
  /** @param {number} p */
  function make(p) {
    const part = parts[p], from = p * STRETCH, to = Math.min(from + STRETCH, text.count), q = asked.peek()
    let look = lookOf(p)
    const rows = []
    for (let i = from; i < to; i++) {
      const line = text.lines[i]
      let [shown, next] = colored(line, look)
      look = next
      if (q) { const plain = bare(line); if (plain.toLowerCase().includes(q)) shown = found(plain, q) }
      rows.push(h('div.l-ln', { data: { n: first + i }, class: at.peek() === i ? 'now' : '' }, shown.length ? pieces(shown) : '\u200b'))
    }
    part.el.replaceChildren(...rows)
    part.el.style.minHeight = ''
    part.made = to - from
  }
  const near = new IntersectionObserver((all) => {
    const end = box.scrollHeight - box.clientHeight - box.scrollTop < 4 && box.scrollTop > 0
    for (const e of all) if (e.isIntersecting) { const p = parts.findIndex((x) => x.el === e.target); if (p >= 0 && !parts[p].made) make(p) }
    if (end) box.scrollTop = box.scrollHeight
  }, { root: box, rootMargin: '1200px 0px' })
  onCleanup(() => near.disconnect())
  effect(() => {
    text.size.value
    untrack(() => {
      const n = Math.ceil(text.count / STRETCH)
      const last = parts.length - 1
      while (parts.length < n) { const el = h('div.l-stretch'); parts.push({ el, made: 0 }); inner.append(el); near.observe(el) }
      for (let p = Math.max(0, last); p < n; p++) {
        const lines = Math.min(STRETCH, text.count - p * STRETCH)
        if (parts[p].made && parts[p].made !== lines) make(p)
        else if (!parts[p].made) parts[p].el.style.minHeight = `${lines * 20}px`
      }
    })
  })
  // What was made is made again with the words that are looked for marked in it.
  effect(() => { asked.value; untrack(() => { at.value = -1; parts.forEach((x, p) => { if (x.made) make(p) }); if (hits.value.length) go(0) }) })
  effect(() => { box.style.setProperty('--wide', `${String(first + Math.max(text.size.value, text.count)).length}ch`) })

  /** Goes to a line. @param {number} i */
  function show(i) {
    const p = Math.floor(i / STRETCH)
    if (!parts[p]) return
    if (!parts[p].made) make(p)
    const was = at.peek()
    if (was >= 0) parts[Math.floor(was / STRETCH)]?.el.children[was % STRETCH]?.classList.remove('now')
    at.value = i
    const el = parts[p].el.children[i % STRETCH]
    el?.classList.add('now')
    if (el) { const a = el.getBoundingClientRect(), b = box.getBoundingClientRect(); box.scrollTop += (a.top + a.bottom - b.top - b.bottom) / 2 }
  }
  /** Goes to another match. @param {number} by */
  function go(by) {
    const all = hits.peek()
    if (!all.length) return
    hit.value = by === 0 ? Math.max(0, all.findIndex((i) => parts[Math.floor(i / STRETCH)]?.el.getBoundingClientRect().bottom > box.getBoundingClientRect().top)) : (hit.peek() + by + all.length) % all.length
    show(all[hit.peek()])
  }
  return { el: box, hits, hit, go }
}

/** A line longer than anyone writes in pieces, so the browser lays out only those in sight. @param {(Node | string)[]} shown */
const pieces = (shown) => shown.flatMap((part) => (typeof part === 'string' && part.length > LONG ? Array.from({ length: Math.ceil(part.length / LONG) }, (_, i) => h('div.piece', part.slice(i * LONG, (i + 1) * LONG))) : [part]))

/** A line with what is looked for marked. @param {string} line @param {string} q @returns {(Node | string)[]} */
function found(line, q) {
  const low = line.toLowerCase()
  if (low.length !== line.length) return [h('mark', line)]
  /** @type {(Node | string)[]} */
  const out = []
  let at = 0
  for (let i; out.length < 2 * MARKS && (i = low.indexOf(q, at)) >= 0; at = i + q.length) { if (i > at) out.push(line.slice(at, i)); out.push(h('mark', line.slice(i, i + q.length))) }
  if (at < line.length) out.push(line.slice(at))
  return out
}
