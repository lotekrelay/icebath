// The text field itself: where the caret is, changes that the browser's own undo knows, how high it grows, and the layer behind it that shows
// the labels of pastes and the rest of the line the server suggests.

import { h } from '../../core/dom.js'
import { effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { labels, mend } from './text.js'

/** @typedef {{ from: number, to: number }} Span */
/** @typedef {ReturnType<typeof editor>} Editor */

/** The part of a page's height the field may take, and the most in pixels. */
const SHARE = 0.4, TALL = 220

/**
 * @param {object} o
 * @param {{ value: string }} o.text What is typed.
 * @param {() => readonly import('../pasted.js').Fold[]} [o.folds] The pastes that show as a label, which are changed as a whole.
 * @param {() => string} [o.ghost] What stands in gray behind the text.
 * @param {(text: string) => void} [o.ontype] Hears each change the person or edit made, after the text took it.
 */
export function editor({ text, folds = () => [], ghost = () => '', ontype }) {
  /** @type {HTMLTextAreaElement | null} */
  let el = null
  /** @type {HTMLElement} */
  let layer
  const caret = signal(/** @type {Span} */ ({ from: 0, to: 0 }), (a, b) => a.from === b.from && a.to === b.to)
  const focused = signal(false), composing = signal(false)
  /** Set while a label is replaced as a whole, so there is nothing to mend. */
  let exact = false

  const look = () => { if (el) caret.value = { from: el.selectionStart, to: el.selectionEnd } }

  /** Takes what the field holds after an edit. */
  function typed() {
    if (!el) return
    const now = el.value, was = untrack(() => text.value)
    if (exact || composing.peek()) text.value = now
    else {
      const { text: next, caret: at } = mend(was, now, untrack(folds))
      text.value = next
      if (at >= 0) queueMicrotask(() => { if (el && el.value === next) { el.setSelectionRange(at, at); look() } })
    }
    look()
    ontype?.(untrack(() => text.value))
  }

  /**
   * Puts words in place of a part of the text. The browser's undo takes it back when the field has the focus. Without it the caret stays with the
   * words it stands in.
   * @param {number} from @param {number} to @param {string} words
   */
  function replace(from, to, words) {
    if (!el?.isConnected) { const t = untrack(() => text.value); text.value = t.slice(0, from) + words + t.slice(to); return }
    exact = true
    try {
      if (document.activeElement === el) {
        el.setSelectionRange(from, to)
        // It is the one way to change a field that keeps what the person can undo.
        if (words ? document.execCommand('insertText', false, words) : from === to || document.execCommand('delete')) return
      }
      el.setRangeText(words, from, to, document.activeElement === el ? 'end' : 'preserve')
      typed()
    } finally { exact = false }
  }

  /** What is selected, the end of the text while the field is not on the page. @returns {Span} */
  const at = () => (el?.isConnected ? { from: el.selectionStart, to: el.selectionEnd } : { from: Infinity, to: Infinity })
  /** Puts words in at the caret, in place of what is selected. @param {string} words */
  const insert = (words) => { const { from, to } = at(); replace(from, to, words) }
  /** Puts words in place of the first old. @param {string} old @param {string} words @returns {boolean} False when the text has no old. */
  function swap(old, words) {
    const at = old ? untrack(() => text.value).indexOf(old) : -1
    if (at < 0) return false
    const keep = el && document.activeElement === el ? { from: el.selectionStart, to: el.selectionEnd } : null
    replace(at, at + old.length, words)
    // The person goes on where they were.
    if (keep && el) {
      const by = words.length - old.length, move = (/** @type {number} */ n) => (n >= at + old.length ? n + by : n > at ? at + words.length : n)
      el.setSelectionRange(move(keep.from), move(keep.to))
      look()
    }
    return true
  }

  /** Whether the caret is on the first or the last line as they are drawn, with long lines wrapped. @returns {{ first: boolean, last: boolean }} */
  function lines() {
    if (!el || el.selectionStart !== el.selectionEnd) return { first: false, last: false }
    const at = el.selectionStart, value = el.value
    const here = h('span', '\u200b'), end = h('span', '\u200b')
    const copy = h('div.layer.measure', value.slice(0, at), here, value.slice(at), end)
    copy.style.width = `${el.clientWidth}px`
    layer.after(copy)
    const out = { first: here.offsetTop < 10, last: end.offsetTop - here.offsetTop < 10 }
    copy.remove()
    return out
  }

  /** Whether the text is higher than the field, so the keys that scroll belong to it. */
  const scrolls = () => !!el && el.scrollHeight > el.clientHeight + 2

  function grow() {
    if (!el?.isConnected || !el.clientWidth) return
    const top = el.scrollTop, end = document.activeElement === el && el.selectionEnd === el.value.length
    el.style.height = 'auto'
    el.style.height = `${Math.min(el.scrollHeight, TALL, Math.max(66, innerHeight * SHARE))}px`
    // Measuring it moved the text, which goes back to where it was, or to the caret at its end.
    el.scrollTop = end ? el.scrollHeight : top
    layer.style.width = `${el.clientWidth}px`
    layer.style.height = el.style.height
    layer.scrollTop = el.scrollTop
  }

  /** The text again, unseen, with a ground under each label and what the server suggests behind it. */
  function behindText() {
    const t = text.value, more = ghost(), all = labels(t, folds())
    if (!more && !all.length) return null
    const parts = []
    let at = 0
    for (const l of all) {
      if (l.from < at) continue
      parts.push(t.slice(at, l.from), h('mark', l.label))
      at = l.to
    }
    return [...parts, t.slice(at), more ? h('i', more) : null]
  }

  /** The field with its layer. @param {import('../../core/dom.js').Props} props */
  function view(props) {
    layer = h('div.layer', { 'aria-hidden': 'true' }, behindText)
    el = /** @type {HTMLTextAreaElement} */ (h('textarea', {
      rows: 1, ...props, value: text, oninput: typed, onscroll: () => { if (el) layer.scrollTop = el.scrollTop },
      onfocus: () => { focused.value = true; look() }, onblur: () => { focused.value = false }, onkeyup: look, onpointerup: look,
      oncompositionstart: () => { composing.value = true }, oncompositionend: () => { composing.value = false; queueMicrotask(typed) },
      // A label that is copied takes its paste along, so it is whole wherever it is put in.
      oncopy: take, oncut: take,
    }))
    const mine = el
    const moved = () => { if (document.activeElement === mine) look() }
    document.addEventListener('selectionchange', moved)
    const sized = new ResizeObserver(() => { if (mine.clientWidth !== layer.clientWidth) grow() })
    sized.observe(mine)
    effect(() => { text.value; ghost(); queueMicrotask(grow) })
    onCleanup(() => { document.removeEventListener('selectionchange', moved); sized.disconnect(); if (el === mine) el = null })
    return h('div.field', layer, mine)
  }

  /** @param {ClipboardEvent} e */
  function take(e) {
    if (!el || !e.clipboardData) return
    const { selectionStart: from, selectionEnd: to } = el, inside = labels(el.value, untrack(folds)).filter((l) => l.from >= from && l.to <= to)
    if (!inside.length) return
    let out = '', at = from
    for (const l of inside) { out += el.value.slice(at, l.from) + l.text; at = l.to }
    e.clipboardData.setData('text/plain', out + el.value.slice(at, to))
    e.preventDefault()
    if (e.type === 'cut') replace(from, to, '')
  }

  return {
    view, caret, focused, composing, replace, insert, swap, at, lines, scrolls,
    get text() { return text.value },
    get el() { return el },
    focus: () => { el?.focus() },
    /** Puts the caret behind the last letter once the text shows. */
    toEnd: () => queueMicrotask(() => { if (el) { el.setSelectionRange(el.value.length, el.value.length); el.scrollTop = el.scrollHeight; look() } }),
  }
}
