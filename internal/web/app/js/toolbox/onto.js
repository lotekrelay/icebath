// The focus after a dialog added something: on the new item in the list, not on the one the person was on when they opened the dialog. A list shows
// what has the focus, so a focus left behind would take the page back to the item before.

import { arrive } from '../core/focus.js'

/**
 * Moves the focus to the chosen item of the page's list once the list has it. Whatever the person does first with a key or the pointer wins.
 * @param {() => boolean} there Whether the list has the item by now.
 */
export const onto = (there) => arrive(() => {
  const list = there() ? document.querySelector('.page:not([hidden]) .split') : null
  return list?.querySelector('[data-row][aria-selected="true"]') ? list : null
})

/**
 * A button inside a row of a table. The Tab key goes past it, since each stop inside a row makes that row the one Tab comes back to, and the row
 * itself could never be reached again. The keys of the row do the same as its buttons.
 * @param {HTMLElement} button
 */
export function inRow(button) { button.tabIndex = -1; return button }
