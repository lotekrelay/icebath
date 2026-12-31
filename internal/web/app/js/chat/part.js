// The shapes the parts of the conversation are made of: a block of the column on the right, and a panel.

import { h } from '../core/dom.js'
import { arrive } from '../core/focus.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('./chat.js').Chat} Chat */

/**
 * What stands in the column on the right in place of the blocks while it is open. chat.about.value is what it was opened for, and writing it
 * changes the address without a step in the history. Its first [data-focus] gets the focus when the person opens it.
 * @typedef {object} Panel
 * @property {string} title
 * @property {(chat: Chat) => Child} view It is called each time the panel opens.
 * @property {boolean} [wide] It takes more than the width of the column, for a difference, a file or a table.
 * @property {string} [key] The key that opens it from anywhere in the conversation, one of the taken keys of the brief.
 * @property {string} [about] More words for the palette.
 */

/** A block of the column on the right. @param {Child} title @param {Child} aside @param {...Child} children */
export const block = (title, aside, ...children) => h('section.blk', h('header', h('b', { role: 'heading', 'aria-level': 2 }, title), h('span.row', aside)), ...children)

/** An element that takes the focus as it comes in, for a form the person opened in a place that stays. @template {Element} E @param {E} el @returns {E} */
export function taking(el) {
  queueMicrotask(() => { if (el instanceof HTMLElement && el.isConnected) el.matches('[data-focus]') ? el.focus() : arrive(() => el) })
  return el
}
