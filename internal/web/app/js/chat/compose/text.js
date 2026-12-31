// What the message field knows about its text: the labels of folded pastes, the command or the reference that ends at the caret, and what a
// pasted text looks like. Nothing here touches the page or the server.

import { unfold } from '../pasted.js'

/** @typedef {import('../pasted.js').Fold} Fold */
/** @typedef {Fold & { from: number, to: number }} Labelled The label of a paste where it stands in the text. */

/** A paste longer than either of these folds to a label. */
const FOLD_LINES = 8, FOLD_CHARS = 1000

/** @param {string} text */
export const long = (text) => text.split('\n').length > FOLD_LINES || (text.length > FOLD_CHARS && [...text].length > FOLD_CHARS)

/** Line ends as a text field keeps them, so what is counted is what is sent. @param {string} text */
export const lineEnds = (text) => text.replace(/\r\n?/g, '\n')

/** The labels in a text, the first place of each. @param {string} text @param {readonly Fold[]} folds @returns {Labelled[]} */
export function labels(text, folds) {
  /** @type {Labelled[]} */
  const all = []
  for (const f of folds) {
    const from = f.label ? text.indexOf(f.label) : -1
    if (from >= 0) all.push({ ...f, from, to: from + f.label.length })
  }
  return all.sort((a, b) => a.from - b.from)
}

/**
 * The text after an edit with every label whole: what was written inside a label goes behind it, and an edit that cuts a part of a label off
 * takes all of it. caret is where the caret belongs, -1 when the edit stands as it is.
 * @param {string} was @param {string} now @param {readonly Fold[]} folds @returns {{ text: string, caret: number }}
 */
export function mend(was, now, folds) {
  const all = labels(was, folds)
  if (!all.length) return { text: now, caret: -1 }
  let from = 0, end = 0
  while (from < was.length && from < now.length && was[from] === now[from]) from++
  while (end < was.length - from && end < now.length - from && was[was.length - 1 - end] === now[now.length - 1 - end]) end++
  const to = was.length - end, put = now.slice(from, now.length - end)
  let start = from, stop = to
  for (const l of all) {
    if (now.includes(l.label) || to < l.from || l.to < from) continue
    if (from === to) return { text: was.slice(0, l.to) + put + was.slice(l.to), caret: l.to + put.length }
    start = Math.min(start, l.from)
    stop = Math.max(stop, l.to)
  }
  if (start === from && stop === to) return { text: now, caret: -1 }
  return { text: was.slice(0, start) + put + was.slice(stop), caret: start + put.length }
}

/** A reference that ends at the caret, with one that is still open in quotes. */
const reference = /(?:^|[\s([{])(@(?:[^\s`"']*|[a-z-]+:(?:`[^`\n]*`?|"[^"\n]*"?|'[^'\n]*'?)))$/

/** The command line and the reference that end at the caret, each empty when there is none. @param {string} text @param {number} caret */
export function wordsAt(text, caret) {
  const before = text.slice(0, caret)
  return { line: before.startsWith('/') && !before.includes('\n') ? before : '', ref: reference.exec(before)?.[1] ?? '' }
}

/** Turns a position in code points, as the server counts, into one in the text. @param {string} text @param {number} points */
export const placeOf = (text, points) => [...text].slice(0, points).join('').length

/** Words with the spaces that keep them apart from the text around them. @param {string} words @param {string} before @param {string} after */
export const apart = (words, before, after) => (/\S$/.test(before) ? ' ' : '') + words + (/^[\p{L}\p{N}]/u.test(after) ? ' ' : '')

/** @param {string} name */
const plain = (name) => name.toLowerCase().replaceAll('_', '-')

/**
 * The command a line starts with, what stands behind its name, and whether the name is finished.
 * @param {readonly import('../../gen/slash.js').Command[]} all @param {string} line
 */
export function commandOf(all, line) {
  const [, name = '', space = '', argument = ''] = /^\/(\S*)(\s?)([\s\S]*)$/.exec(line) ?? []
  const command = name ? all.find((k) => plain(k.name) === plain(name)) ?? all.find((k) => k.aliases.some((a) => plain(a) === plain(name))) ?? null : null
  return { command, argument, spaced: space !== '' }
}

/** Whether a text starts like the path of a file: absolute with a folder or an ending, relative, in quotes, or as a file address. @param {string} text */
export function looksLikePath(text) {
  let s = text.trimStart()
  if (s.startsWith('file://')) return true
  const quoted = /^['"]/.test(s)
  if (quoted) s = s.slice(1)
  if (/^(~|\.\.?[/\\]|\\\\|[A-Za-z]:[\\/])/.test(s)) return true
  return s.startsWith('/') && (quoted || /[/.]/.test(s.slice(1).split(/\s/, 1)[0]))
}

/** The words that followed the paths in a text, given what the server put in place of the paths. @param {string} text @param {string} put */
export function behind(text, put) {
  const s = text.trim()
  let n = 0
  while (n < s.length && n < put.length && s[s.length - 1 - n] === put[put.length - 1 - n]) n++
  return n === put.length || (n > 0 && put[put.length - 1 - n] === '\n') ? put.slice(put.length - n) : ''
}

/** A path the way a shell reads it back, as it is when nothing in it needs quotes. @param {string} path */
export const quoted = (path) => (/^[\p{L}\p{N}/._\-+,:@%]*$/u.test(path) ? path : `'${path.replaceAll("'", "'\\''")}'`)

/** The web links of a text, without the marks that end a sentence. @param {string} text */
export const linksIn = (text) => [...text.matchAll(/https?:\/\/[^\s<>"'`]+/g)].map((m) => m[0].replace(/[.,;:!?)\]}]+$/, ''))

/** The text a message goes out with. A file is read through its reference in the text, and an attachment alone needs some words to go with.
 * @param {string} text @param {readonly import('../../gen/plugins_agent.js').Staged[]} staged */
export function carry(text, staged) {
  /** @type {string[]} */
  const names = []
  for (const s of staged) {
    if (s.reference) { if (!text.includes(s.reference)) text = `${text}\n${s.reference}`.trim() }
    else if (!names.includes(s.document || s.name)) names.push(s.document || s.name)
  }
  return text.trim() ? text : `[User attached: ${names.join(', ')}]`
}

/** Everything a draft says, with its pastes. @param {{ text: string, folds: readonly Fold[] }} d */
export const whole = (d) => unfold(d.text, d.folds)
