// A long list under the keyboard: the arrows come to rows that are not on the page yet.

import { effect, untrack } from '../../core/signal.js'

/** How far from the end more is brought. */
const NEAR = 10

/** Hears the focus in a list and brings more once it is near the end. @param {() => void} more @returns {(e: FocusEvent) => void} */
export const reaching = (more) => (e) => {
  const row = /** @type {Element} */ (e.target).closest('[data-row]')
  if (!row) return
  const rows = /** @type {Element} */ (e.currentTarget).querySelectorAll('[data-row]')
  for (let i = Math.max(0, rows.length - NEAR); i < rows.length; i++) if (rows[i] === row) return more()
}

/**
 * The same for a list of which the server has more than was read. What is asked for comes onto the page once it is read, though the focus rests.
 * @param {{ some: { peek(): readonly any[] }, more: () => void }} page What growing gives. @param {() => readonly any[]} read What was read. @param {() => void} grow Reads more.
 */
export function reachingFurther({ some, more }, read, grow) {
  let owed = false
  effect(() => { read(); if (owed && some.peek().length < read().length) { owed = false; untrack(more) } })
  return reaching(() => { if (some.peek().length < untrack(read).length) more(); else { owed = true; grow() } })
}
