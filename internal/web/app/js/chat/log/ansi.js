// Terminal output as elements: its colors become the variables of the design, whatever palette the program had in mind, and every other
// terminal code goes.

import { h } from '../../core/dom.js'
import { bare } from './content.js'

/** How the text looks from here on: the colors as 0 to 7 with -1 for none, and the rest as on or off.
 * @typedef {{ ink: number, back: number, bold: boolean, dim: boolean, italic: boolean, under: boolean, struck: boolean, turned: boolean }} Look */
/** @type {Look} */
export const PLAIN = { ink: -1, back: -1, bold: false, dim: false, italic: false, under: false, struck: false, turned: false }

/** The nearest of the eight colors of a terminal. @param {number} r @param {number} g @param {number} b */
function nearest(r, g, b) {
  const most = Math.max(r, g, b), least = Math.min(r, g, b)
  if (most - least < 40) return most > 130 ? 7 : 0
  const on = (/** @type {number} */ v) => v > least + (most - least) * 0.55
  return (on(r) ? 1 : 0) + (on(g) ? 2 : 0) + (on(b) ? 4 : 0) || 7
}
/** @param {number} n A color of the 256. */
function indexed(n) {
  if (n < 16) return n % 8
  if (n > 231) return n > 243 ? 7 : 0
  const at = (/** @type {number} */ v) => (v ? 55 + v * 40 : 0)
  return nearest(at(Math.floor((n - 16) / 36)), at(Math.floor((n - 16) / 6) % 6), at((n - 16) % 6))
}

/** @param {Look} was @param {string} codes @returns {Look} */
function change(was, codes) {
  const all = codes.split(/[;:]/).map(Number)
  let now = { ...was }
  for (let i = 0; i < all.length; i++) {
    const c = all[i]
    if (c === 0) now = { ...PLAIN }
    else if (c === 1) now.bold = true
    else if (c === 2) now.dim = true
    else if (c === 3) now.italic = true
    else if (c === 4) now.under = true
    else if (c === 7) now.turned = true
    else if (c === 9) now.struck = true
    else if (c === 22) now.bold = now.dim = false
    else if (c === 23) now.italic = false
    else if (c === 24) now.under = false
    else if (c === 27) now.turned = false
    else if (c === 29) now.struck = false
    else if (c >= 30 && c <= 37) now.ink = c - 30
    else if (c >= 90 && c <= 97) now.ink = c - 90
    else if (c === 39) now.ink = -1
    else if (c >= 40 && c <= 47) now.back = c - 40
    else if (c >= 100 && c <= 107) now.back = c - 100
    else if (c === 49) now.back = -1
    else if (c === 38 || c === 48) {
      const color = all[i + 1] === 5 ? indexed(all[i + 2]) : nearest(all[i + 2], all[i + 3], all[i + 4])
      i += all[i + 1] === 5 ? 2 : 4
      if (c === 38) now.ink = color; else now.back = color
    }
  }
  return now
}

/** How often one line changes its look. What comes after that keeps its words and loses its colors. */
const MOST = 2000
const SGR = /\x1b\[([\d;:]*)m/g

/** The look a text leaves behind. @param {string} text @param {Look} look */
export function after(text, look) {
  if (text.includes('\x1b')) for (const [, codes] of text.matchAll(SGR)) look = change(look, codes)
  return look
}

/** One line in its colors, and the look the next one starts with. @param {string} line @param {Look} look @returns {[(Node | string)[], Look]} */
export function colored(line, look) {
  /** @type {(Node | string)[]} */
  const out = []
  let rest = ''
  const put = (/** @type {string} */ part) => {
    const text = bare(part)
    if (!text) return
    if (out.length > MOST) { rest += text; return }
    const ink = look.turned && look.ink < 0 && look.back < 0 ? 'turned' : ''
    const [front, back] = look.turned ? [look.back, look.ink] : [look.ink, look.back]
    const words = [ink, front < 0 ? '' : `ink${front}`, back < 0 ? '' : `back${back}`, look.bold ? 'bold' : '', look.dim ? 'dim' : '', look.italic ? 'italic' : '', look.under ? 'uline' : '', look.struck ? 'struck' : ''].filter(Boolean)
    out.push(words.length ? h('span', { class: words.join(' ') }, text) : text)
  }
  if (!line.includes('\x1b')) { put(line); return [out, look] }
  let at = 0
  for (const m of line.matchAll(SGR)) {
    put(line.slice(at, m.index))
    look = change(look, m[1])
    at = m.index + m[0].length
  }
  put(line.slice(at))
  if (rest) out.push(rest)
  return [out, look]
}

/** Lines of output in their colors. look is what the lines before them left. @param {string[]} lines @param {Look} [look] */
export function output(lines, look = PLAIN) {
  /** @type {(Node | string)[]} */
  const out = []
  lines.forEach((line, i) => { const [parts, next] = colored(line, look); look = next; if (i) out.push('\n'); out.push(...parts) })
  return out
}
