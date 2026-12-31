// The pastes behind the labels of a stored message. The server keeps what the person saw (Message.shown) and what was sent (Message.text), and
// the two together say which part of the text each label stands for, by the form of the server's package pkg/pasted.

import { labelOf } from '../pasted.js'

/** @typedef {import('../pasted.js').Fold} Fold */

const LABEL = /\[\[ (?:[^\n]*? )??\[[0-9][0-9.]*[kM]? lines?(?: · [0-9]+ characters?)?(?: #[0-9]+)?\](?: [^\n]*?)?? \]\]/g

/** @param {string} label @param {string} text */
const reads = (label, text) => labelOf(text, Number(/ #(\d+)\]/.exec(label)?.[1] ?? 0)) === label

/**
 * Finds the paste behind each label. It is null when the two texts do not belong together or there is no label.
 * @param {string} shown @param {string} text @returns {{ folds: Fold[], parts: string[] } | null} parts are what stands between the labels.
 */
export function unfolded(shown, text) {
  // A label is looked for along its whole line, and no line a person writes is this long.
  if (!shown.includes('] ]]') || shown.split('\n').some((line) => line.length > 20_000)) return null
  const labels = shown.match(LABEL)
  if (!labels || labels.length > 256) return null
  const parts = shown.split(LABEL), tail = parts[parts.length - 1]
  if (!text.startsWith(parts[0]) || !text.endsWith(tail)) return null
  const end = text.length - tail.length
  /** @type {Fold[]} */
  const folds = []
  const failed = new Set()
  /** @param {number} i @param {number} from @returns {boolean} */
  const match = (i, from) => {
    if (i === labels.length) return from === end
    const state = `${i} ${from}`
    if (failed.has(state)) return false
    const label = labels[i], next = i < labels.length - 1 ? parts[i + 1] : ''
    const take = (/** @type {number} */ to) => {
      if (to + next.length > end || !text.startsWith(next, to) || !reads(label, text.slice(from, to))) return false
      folds[i] = { label, text: text.slice(from, to) }
      return match(i + 1, to + next.length)
    }
    const exact = / · (\d+) characters?/.exec(label)
    if (exact) {
      let to = from
      for (let n = Number(exact[1]); n > 0 && to < end; n--) to += /** @type {number} */ (text.codePointAt(to)) > 0xffff ? 2 : 1
      if (take(to)) return true
    } else if (i === labels.length - 1) { if (take(end)) return true } else for (let to = from; (to = text.indexOf(next, to)) >= 0 && to <= end; to++) if (take(to)) return true
    failed.add(state)
    return false
  }
  return match(0, parts[0].length) ? { folds, parts } : null
}
