// The parts of a tool result as they stand under its call, and in the reader when all of it is asked for.

import { h } from '../../core/dom.js'
import { onCleanup } from '../../core/signal.js'
import { DiffLineKind } from '../../gen/tools.js'
import { marked } from '../../ui/diff.js'
import { number } from '../../ui/format.js'
import { st } from '../../ui/parts.js'
import { output } from './ansi.js'
import { nested, onOneLine, plural } from './content.js'
import { highlighter } from '../../ui/highlight.js'
import { markdown } from '../../ui/markdown.js'
import { medium } from './media.js'
import { linkTo } from '../../ui/markdown-parse.js'

/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('./content.js').Content} Content */

/** How many lines of a text, a list or a difference stand in the transcript. */
const FEW = 10, SOME = 24, STEPS = 60
/** How much of one line. */
const WIDE = 2000

/** Words that lead to an address, or only the words when it is none of the outside. @param {string} href @param {string} words */
export const outward = (href, words) => linkTo(href, words) ?? words

/** The beginning of a text on one line, for a list that has room for no more. @param {string} text */
const brief = (text) => { const line = onOneLine(text); return line.length > 300 ? `${line.slice(0, 300)}...` : line }

/** The first lines of a text, and how many it leaves out. @param {string} text @param {number} most @returns {[string, number]} */
export function headOf(text, most) {
  const all = text.split('\n')
  if (all.length > most + 2) return [all.slice(0, most).join('\n'), all.length - most]
  return text.length > most * 400 ? [text.slice(0, most * 320), 1] : [text, 0]
}

/** Whether a row shows only a part of it. @param {Content} d */
export const isLong = (d) => (d.text ? d.text.split('\n').length > FEW + 2 || d.text.length > FEW * 400 : false) || d.diff.length > SOME + 2 || d.items.length > FEW || d.tasks.length > STEPS || count(d.facts) > SOME || d.items.some((i) => i.text.length > 300)
/** @param {import('./content.js').Fact[]} all @returns {number} */
const count = (all) => all.reduce((n, f) => n + 1 + count(f.rows), 0)

/**
 * Draws a result. whole shows all of it.
 * @param {import('../chat.js').Chat} chat @param {Content} d @param {{ whole?: boolean, message: number, label: string }} o
 * @returns {Child[]}
 */
export function resultParts(chat, d, { whole = false, message, label }) {
  /** @type {Child[]} */
  const out = []
  if (d.fault) out.push(h('p.l-fault', d.fault))
  if (d.diff.length) out.push(diffView(d.diff, whole ? Infinity : SOME, label))
  if (d.text) {
    const all = d.text.split('\n')
    if (d.terminal) {
      const from = whole || all.length <= FEW + 2 ? 0 : all.length - FEW
      out.push(from ? h('p.l-left', `${plural(from, 'line')} above`) : null, h('pre.term', { tabindex: 0, 'aria-label': `Output of ${label}` }, output(whole ? all : all.slice(from).map((line) => (line.length > WIDE ? `${line.slice(0, WIDE)}...` : line)))))
    } else if (d.first || d.language) out.push(source(whole ? d.text : headOf(d.text, FEW)[0], d.language, d.first, label))
    else if (d.prose) out.push(markdown(whole ? d.text : headOf(d.text, FEW)[0]))
    else out.push(h('pre.l-words', whole ? d.text : headOf(d.text, FEW)[0]))
  }
  if (d.items.length) {
    const some = whole || d.items.length <= FEW + 1 ? d.items : d.items.slice(0, FEW)
    out.push(h('ol.l-hits', some.map((i) => h('li', h('div.l-hit', i.mark ? st(i.mark, i.about || i.mark, { bare: true }) : null, h('b', outward(i.link, i.name)), i.about ? h('span', i.about === i.link ? outward(i.link, i.about) : i.about) : null),
      i.text ? (whole ? markdown(i.text) : h('p', brief(i.text))) : null))))
    if (some.length < d.items.length) out.push(h('p.l-left', `${number(d.items.length - some.length)} more`))
  }
  if (d.answers.length) out.push(h('dl.l-asked', d.answers.flatMap((a) => [h('dt', a.question), h('dd', { class: a.answer ? '' : 'none-given' }, a.answer || a.status)])))
  if (d.tasks.length) { out.push(taskTree(whole ? d.tasks : d.tasks.slice(0, STEPS))); if (!whole && d.tasks.length > STEPS) out.push(h('p.l-left', plural(d.tasks.length - STEPS, 'more step'))) }
  if (d.facts.length) out.push(factList(whole ? d.facts : firstOf(d.facts, SOME)))
  if (d.media.length) out.push(h('div.l-media', d.media.map((x, i) => medium(chat, x, { message, index: x.path ? -1 : i }))))
  for (const n of d.notes) out.push(h('p.l-noted', whole ? n : headOf(n, 4)[0]))
  return out
}

/** @param {import('./content.js').Fact[]} all @param {number} most @returns {import('./content.js').Fact[]} */
function firstOf(all, most) {
  const out = []
  for (const f of all) {
    if (most <= 0) break
    most--
    const rows = firstOf(f.rows, most)
    most -= count(rows)
    out.push({ ...f, value: headOf(f.value, 4)[0], rows })
  }
  return out
}

/** @param {import('./content.js').Fact[]} all @returns {Child} */
const factList = (all) => h('dl.said-facts', all.map((f) => h('div', { class: f.rows.length ? 'deep' : '' }, h('dt', f.name), h('dd', f.rows.length ? factList(f.rows) : outward(f.value, f.value)))))

/** A to-do list as a tree. @param {readonly { id: string, content: string, status: string, parent: string }[]} all */
export function taskTree(all) {
  const rows = nested(all).map(({ item, depth }) => () => h('div.step', { role: 'listitem', data: { status: item.status }, style: { '--depth': String(Math.min(depth, 8)) } },
    h('span.box-mark', { class: item.status === 'completed' ? 'yes' : item.status === 'in_progress' ? 'half' : item.status === 'cancelled' ? 'no' : '', role: 'img', 'aria-label': item.status.replace(/_/g, ' ') }), h('span', item.content)))
  return h('div.l-todo', { role: 'list' }, rows.length > 400 ? stretches(rows) : rows.map((make) => make()))
}

/** Lines of a file with their numbers, which no selection takes along. @param {string} text @param {string} language @param {number} first @param {string} label */
export function source(text, language, first, label) {
  const next = highlighter(language)
  return h('pre.src', { tabindex: 0, 'aria-label': label, class: first ? 'numbered' : '' }, text.split('\n').map((line, i) => h('div', first ? { data: { n: first + i } } : {}, line ? next(line) : '\n')))
}

/**
 * Draws a difference from the lines the server gives, with the words that changed marked. A long one is made in stretches as they come near what
 * the person looks at.
 * @param {readonly import('../../gen/tools.js').DiffLine[]} lines @param {number} most @param {string} label
 */
export function diffView(lines, most, label) {
  const all = lines.length > most + 6 ? lines.slice(0, most) : lines, left = lines.length - all.length
  /** @type {(() => HTMLElement)[]} */
  const rows = []
  let a = 0, b = 0, compared = 0
  const files = all.filter((l) => l.kind === DiffLineKind.HEADER && l.text.startsWith('+++ ')).length
  const head = (/** @type {string} */ text, tag = 'div.hunk') => { rows.push(() => h(tag, text)) }
  const row = (/** @type {string} */ side, /** @type {() => any} */ text, /** @type {number | string} */ x, /** @type {number | string} */ y) => { rows.push(() => h('div', { class: side === '+' ? 'a' : side === '-' ? 'd' : '' }, h('i', x), h('i', y), h('b', side === '-' ? '−' : side), h('span', text() || ' '))) }
  for (let i = 0; i < all.length; i++) {
    const { kind, text } = all[i]
    if (kind === DiffLineKind.HEADER) {
      // One file is named by its call already.
      if (files > 1 && text.startsWith('+++ ')) head(text.slice(4).replace(/^b\//, ''), 'div.hunk.file')
      else if (/^(new file|deleted file|rename|similarity|Binary|old mode|new mode)/.test(text)) head(text)
    } else if (kind === DiffLineKind.HUNK) {
      const m = /^@@+ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@+(.*)$/.exec(text)
      if (m) { a = Number(m[1]); b = Number(m[2]) }
      head(m ? m[3].trim() || `Line ${m[2]}` : text)
    } else if (kind === DiffLineKind.NOTE) head(text.replace(/^\\ /, ''))
    else if (kind === DiffLineKind.REMOVED || kind === DiffLineKind.ADDED) {
      let k = i
      while (all[k]?.kind === DiffLineKind.REMOVED) k++
      let e = k
      while (all[e]?.kind === DiffLineKind.ADDED) e++
      const gone = all.slice(i, k).map((l) => l.text.slice(1)), come = all.slice(k, e).map((l) => l.text.slice(1))
      // Words are compared where a person would: between lines of a usual length, and not all through a file that was written anew.
      const both = (/** @type {number} */ n) => { if (n >= gone.length || n >= come.length || gone[n].length + come[n].length > 1000 || compared > 2e7) return false; compared += gone[n].length * come[n].length; return true }
      const pairs = gone.map((_, n) => both(n))
      gone.forEach((g, n) => row('-', () => (pairs[n] ? marked(g, come[n], '-') : g), a++, ''))
      come.forEach((c, n) => row('+', () => (pairs[n] ? marked(gone[n], c, '+') : c), '', b++))
      i = e - 1
    } else row(' ', () => text.slice(1), a++, b++)
  }
  return h('div.diff', { tabindex: 0, role: 'group', 'aria-label': `Changes to ${label}` }, rows.length > 400 ? stretches(rows) : rows.map((make) => make()), left ? h('div.hunk', plural(left, 'more line')) : null)
}

/** Rows of one height that are made once they are near. @param {(() => HTMLElement)[]} rows */
function stretches(rows) {
  const near = new IntersectionObserver((all) => {
    for (const e of all) {
      if (!e.isIntersecting) continue
      near.unobserve(e.target)
      const from = Number(/** @type {HTMLElement} */ (e.target).dataset.from), el = /** @type {HTMLElement} */ (e.target)
      el.replaceChildren(...rows.slice(from, from + 200).map((make) => make()))
      el.style.minHeight = ''
    }
  }, /** @type {any} The page scrolls inside an element, which has a margin of its own. */ ({ rootMargin: '1200px 0px', scrollMargin: '1200px 0px' }))
  onCleanup(() => near.disconnect())
  const out = []
  for (let from = 0; from < rows.length; from += 200) { const el = h('section.chunk', { data: { from }, style: { 'min-height': `${Math.min(200, rows.length - from) * 20}px` } }); near.observe(el); out.push(el) }
  return out
}
