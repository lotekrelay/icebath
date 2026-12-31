// The messages sent from this browser, for the arrow keys and the search. The server is not told about them. They are bounded, kept for each
// profile, and gone when the person clears them.

import { choice } from '../../core/store.js'
import { whole } from './text.js'

/** @typedef {{ text: string, folds: import('../pasted.js').Fold[] }} Sent The text as it was in the field, with the pastes behind its labels. */

/** How many messages one profile keeps, and how many characters they have together. */
const MOST = 200, CHARS = 250_000
/** How many characters all profiles keep together. A browser gives a page about five million. */
const ALL = 1_500_000

/** By profile, the oldest first. @type {import('../../core/signal.js').Signal<Record<string, Sent[]>>} */
const kept = choice('chat sent', /** @type {Record<string, Sent[]>} */ ({}))

/** @param {Sent} s */
const sizeOf = (s) => s.text.length + s.folds.reduce((n, f) => n + f.label.length + f.text.length, 0)
/** @param {Sent[]} all */
const total = (all) => all.reduce((n, s) => n + sizeOf(s), 0)

/** What was sent from a profile, the oldest first. @param {string} profile @returns {Sent[]} */
export const sent = (profile) => kept.value[profile] ?? []

/** Remembers a message. The same words again move to the end. @param {string} profile @param {Sent} message */
export function remember(profile, message) {
  const one = { text: message.text, folds: message.folds.filter((f) => message.text.includes(f.label)) }
  if (!one.text.trim() || sizeOf(one) > CHARS) return
  const mine = [...(kept.peek()[profile] ?? []).filter((s) => whole(s) !== whole(one)), one].slice(-MOST)
  while (total(mine) > CHARS) mine.shift()
  const all = { ...kept.peek(), [profile]: mine }
  for (const other of Object.keys(all)) {
    if (Object.values(all).reduce((n, list) => n + total(list), 0) <= ALL) break
    if (other !== profile) delete all[other]
  }
  kept.value = all
}

/** Forgets what was sent from a profile. @param {string} profile */
export function forget(profile) { const { [profile]: _, ...rest } = kept.peek(); kept.value = rest }
