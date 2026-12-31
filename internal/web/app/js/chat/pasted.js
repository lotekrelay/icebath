// A long paste shows as a label in the message field. The label has the exact form of the server's package pkg/pasted, by which the server
// finds each paste again in what was sent.

/** @typedef {{ label: string, text: string }} Fold */

/** The longest line a label holds whole. */
const WHOLE = 48

/** @param {number} n */
function compact(n) {
  const scaled = (/** @type {number} */ v, /** @type {string} */ unit) => `${v.toFixed(1).replace(/\.0$/, '')}${unit}`
  return n >= 999_950 ? scaled(n / 1_000_000, 'M') : n >= 1000 ? scaled(n / 1000, 'k') : String(n)
}

/** @param {string} text */
const points = (text) => { let n = 0; for (const _ of text) n++; return n }

/** The label of a paste. n above 1 tells apart two pastes that read alike. @param {string} text @param {number} [n] */
export function labelOf(text, n = 0) {
  const lines = text.split('\n').length
  let count = `[${compact(lines)} line${lines === 1 ? '' : 's'}`
  const one = text.split(/\s+/).filter(Boolean).join(' ').replaceAll(']]', '] ]')
  const short = one !== '' && points(one) <= WHOLE
  if (!short) { const chars = points(text); count += ` · ${chars} character${chars === 1 ? '' : 's'}` }
  if (n > 1) count += ` #${n}`
  return short ? `[[ ${one} ${count}] ]]` : `[[ ${count}] ]]`
}

/** Folds a paste, with a label none of the others has. @param {string} text @param {readonly Fold[]} others @returns {Fold} */
export function fold(text, others) {
  for (let n = 1; ; n++) {
    const label = labelOf(text, n)
    if (!others.some((f) => f.label === label)) return { label, text }
  }
}

/** The text with every paste in place of its label, in one pass from the left, so a label inside a paste stays as it is. @param {string} text @param {readonly Fold[]} folds */
export function unfold(text, folds) {
  if (!folds.length) return text
  let out = '', at = 0
  for (;;) {
    let next = -1, /** @type {Fold | null} */ found = null
    for (const f of folds) { const i = text.indexOf(f.label, at); if (i >= 0 && (next < 0 || i < next)) { next = i; found = f } }
    if (!found) return out + text.slice(at)
    out += text.slice(at, next) + found.text
    at = next + found.label.length
  }
}
