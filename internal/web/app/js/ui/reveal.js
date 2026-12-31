// Text a person decides on, with everything that hides or deceives in it written out: control characters, invisible ones, spaces that are no
// spaces, and marks that turn the direction of a line. It is what the server's package pkg/safetext does to a command. The contents of files
// come as they are, so they are read through this here.

const TAG_END = 0xe007f, BLACK_FLAG = 0x1f3f4

const joiner = (/** @type {number} */ c) => c === 0x200c || c === 0x200d
const selector = (/** @type {number} */ c) => (c >= 0xfe00 && c <= 0xfe0f) || (c >= 0xe0100 && c <= 0xe01ef) || (c >= 0x180b && c <= 0x180d) || c === 0x180f
/** Characters that count as letters and draw nothing. */
const BLANK = new Set([0x034f, 0x115f, 0x1160, 0x17b4, 0x17b5, 0x2800, 0x3164, 0xffa0])
const UNSEEN = /[\p{Zs}\p{Zl}\p{Zp}\p{Cf}\p{Co}\p{Cs}\p{Cc}\p{Cn}]/u

/** @param {number} c */
function hidden(c) {
  if (c === 9 || c === 10 || c === 32) return false
  return joiner(c) || selector(c) || BLANK.has(c) || UNSEEN.test(String.fromCodePoint(c))
}
const space = (/** @type {number} */ c) => /\s/u.test(String.fromCodePoint(c))
/** Whether a joiner beside the character joins something. */
const joins = (/** @type {number} */ c) => (c > 0x7f && !hidden(c) && !space(c)) || selector(c)
/** Whether a selector after the character changes how it looks. @param {number} prev @param {number} c @param {number} next */
const varies = (prev, c, next) => (prev > 0x7f && !hidden(prev) && !space(prev)) || (c === 0xfe0f && next === 0x20e3 && /[0-9#*]/.test(String.fromCodePoint(prev)))

/** @param {number} c */
function escaped(c) {
  const hex = (/** @type {number} */ n) => c.toString(16).padStart(n, '0')
  if (c === 13) return '\\r'
  return c < 0x20 || c === 0x7f ? `\\x${hex(2)}` : c <= 0xffff ? `\\u${hex(4)}` : `\\U${hex(8)}`
}

/** How many characters after a flag make it the flag of a region. @param {number[]} all @param {number} at */
function flag(all, at) {
  let n = 0
  while (n < 6 && all[at + n] >= 0xe0020 && all[at + n] <= 0xe007e) n++
  return n >= 2 && all[at + n] === TAG_END ? n + 1 : 0
}

/** @param {string} text */
export function reveal(text) {
  // Almost every text is plain, and those are quick.
  if (/^[\t\n\x20-\x7e]*$/.test(text)) return text
  const all = Array.from(text, (s) => /** @type {number} */ (s.codePointAt(0)))
  let out = '', prev = 0
  for (let i = 0; i < all.length; i++) {
    const c = all[i], next = all[i + 1] ?? 0
    const fine = c === BLACK_FLAG || !hidden(c) || (joiner(c) && joins(prev) && joins(next)) || (selector(c) && varies(prev, c, next))
    if (!fine) { out += escaped(c); prev = 0; continue }
    out += String.fromCodePoint(c)
    if (!joiner(c) && !selector(c)) prev = c
    if (c !== BLACK_FLAG) continue
    for (let n = flag(all, i + 1); n > 0; n--) out += String.fromCodePoint(all[++i])
  }
  return out
}
