// The lesser actions of a page's head. They are buttons beside the main one, and one menu on a phone, where the head has room for that one alone.

import { h } from '../core/dom.js'
import { useCommands } from '../core/keys.js'
import { icon } from '../ui/icons.js'
import { menu } from '../ui/overlay.js'
import { button } from '../ui/parts.js'

/** @typedef {import('../core/keys.js').Command} Command */

/** @param {(Command & { action?: import('../link/act.js').Action<any, any> })[]} all */
export function lesser(all) {
  useCommands(() => all)
  return [all.map((c) => button(c, { small: true, action: c.action, register: false })),
    h('button.icon.only-narrow.w-more', { type: 'button', 'aria-label': 'More for this page', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => menu(e.currentTarget, () => all) }, icon('more'))]
}
