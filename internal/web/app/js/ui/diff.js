// The difference between two texts, line by line, with the words that changed marked inside a changed line.

import { h } from '../core/dom.js'

/** @typedef {{ kind: ' ' | '+' | '-', text: string, a: number, b: number }} Line */

/** The shortest way from one list to the other. @template T @param {T[]} a @param {T[]} b @returns {{ kind: ' ' | '+' | '-', a: number, b: number }[]} */
function edits(a, b) {
  let head = 0, tail = 0
  while (head < a.length && head < b.length && a[head] === b[head]) head++
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++
  const x = a.slice(head, a.length - tail), y = b.slice(head, b.length - tail)
  /** @type {{ kind: ' ' | '+' | '-', a: number, b: number }[]} */
  const middle = []
  const n = x.length, m = y.length
  if (n * m > 4e6) {
    // Two texts this different are shown as one taking the place of the other.
    x.forEach((_, i) => middle.push({ kind: '-', a: head + i, b: -1 }))
    y.forEach((_, j) => middle.push({ kind: '+', a: -1, b: head + j }))
  } else {
    const w = m + 1, t = new Uint32Array((n + 1) * w)
    for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) t[i * w + j] = x[i] === y[j] ? t[(i + 1) * w + j + 1] + 1 : Math.max(t[(i + 1) * w + j], t[i * w + j + 1])
    let i = 0, j = 0
    while (i < n || j < m) {
      if (i < n && j < m && x[i] === y[j]) middle.push({ kind: ' ', a: head + i++, b: head + j++ })
      else if (i < n && (j >= m || t[(i + 1) * w + j] >= t[i * w + j + 1])) middle.push({ kind: '-', a: head + i++, b: -1 })
      else middle.push({ kind: '+', a: -1, b: head + j++ })
    }
  }
  return [
    ...a.slice(0, head).map((_, i) => ({ kind: /** @type {' '} */ (' '), a: i, b: i })), ...middle,
    ...Array.from({ length: tail }, (_, i) => ({ kind: /** @type {' '} */ (' '), a: a.length - tail + i, b: b.length - tail + i })),
  ]
}

/** @param {string} before @param {string} after @returns {Line[]} */
export function diffLines(before, after) {
  const a = before ? before.replace(/\n$/, '').split('\n') : [], b = after ? after.replace(/\n$/, '').split('\n') : []
  return edits(a, b).map((e) => ({ kind: e.kind, text: e.kind === '+' ? b[e.b] : a[e.a], a: e.a + 1, b: e.b + 1 }))
}

/** How many lines came and went. @param {Line[]} lines */
export const counts = (lines) => ({ added: lines.filter((l) => l.kind === '+').length, removed: lines.filter((l) => l.kind === '-').length })

/**
 * Draws a difference with a few lines around each change.
 * @param {string} before @param {string} after
 * @param {{ label?: string, around?: number, plain?: boolean }} [options] plain leaves the line numbers out.
 */
export function diff(before, after, { label = 'Changes', around = 3, plain = false } = {}) {
  const lines = diffLines(before, after)
  const near = lines.map((_, i) => lines.slice(Math.max(0, i - around), i + around + 1).some((l) => l.kind !== ' '))
  /** @type {any[]} */
  const out = []
  for (let i = 0; i < lines.length; i++) {
    if (!near[i]) {
      let j = i
      while (j < lines.length && !near[j]) j++
      out.push(h('div.hunk', j - i === 1 ? '1 line is the same' : `${j - i} lines are the same`))
      i = j - 1
      continue
    }
    const l = lines[i]
    if (l.kind === ' ') { out.push(row(l, l.text)); continue }
    // Removed lines and the lines that took their place are marked word by word against each other.
    let k = i
    while (lines[k]?.kind === '-') k++
    let e = k
    while (lines[e]?.kind === '+') e++
    const gone = lines.slice(i, k), come = lines.slice(k, e)
    gone.forEach((g, n) => out.push(row(g, come[n] ? marked(g.text, come[n].text, '-') : g.text)))
    come.forEach((c, n) => out.push(row(c, gone[n] ? marked(gone[n].text, c.text, '+') : c.text)))
    i = e - 1
  }
  return h('div.diff', { tabindex: 0, 'aria-label': label, class: plain ? 'plain' : '' }, out.length ? out : h('div.hunk', 'Nothing changes'))

  /** @param {Line} l @param {any} text */
  function row(l, text) {
    const mark = h('b', l.kind === '-' ? '−' : l.kind)
    return h('div', { class: l.kind === '+' ? 'a' : l.kind === '-' ? 'd' : '' }, plain ? null : [h('i', l.a > 0 ? l.a : ''), h('i', l.b > 0 ? l.b : '')], mark, h('span', text || ' '))
  }
}

/** The words of one side, with what the other side does not have marked. @param {string} a @param {string} b @param {'+' | '-'} side */
export function marked(a, b, side) {
  const cut = (/** @type {string} */ s) => s.match(/\w+|\s+|[^\w\s]/g) ?? []
  const x = cut(a), y = cut(b)
  const all = edits(x, y)
  const same = all.filter((e) => e.kind === ' ' && x[e.a].trim()).length
  // Lines that share almost nothing are easier to read whole.
  if (same * 3 < Math.min(x.length, y.length)) return side === '-' ? a : b
  /** @type {any[]} */
  const out = []
  let run = '', on = false
  const flush = () => { if (run) out.push(on ? h('em', run) : run); run = '' }
  for (const e of all) {
    if (e.kind !== ' ' && e.kind !== side) continue
    const text = e.kind === '+' ? y[e.b] : x[e.a]
    if ((e.kind !== ' ') !== on) { flush(); on = e.kind !== ' ' }
    run += text
  }
  flush()
  return out
}
