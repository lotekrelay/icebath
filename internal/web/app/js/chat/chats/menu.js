// A menu of what can be done with a conversation, with what is not offered here and why.

import { h } from '../../core/dom.js'
import { overlay } from '../../ui/overlay.js'
import { kbd } from '../../ui/parts.js'

/** @typedef {import('../../core/keys.js').Command & { why?: string }} Entry why says what it leads to. */

/** @param {Element} at @param {string} label @param {{ group?: string, list: Entry[] }[]} groups @param {string} [barred] Why some of it is missing. */
export function choicesAt(at, label, groups, barred = '') {
  overlay((close) => {
    let first = true
    return h('div.pop.menu.chatmenu', { role: 'menu', 'data-rows': '', 'aria-label': label }, groups.map(({ group, list }) => {
      const shown = list.filter((c) => c.when?.() !== false)
      return shown.length ? [group ? h('div.label.plain', group) : null, shown.map((c) => {
        const tabindex = first ? 0 : -1
        first = false
        return h('button.mi', { type: 'button', role: 'menuitem', 'data-row': '', tabindex, class: c.danger ? 'no' : '', onclick: (/** @type {Event} */ e) => { close(); c.run(e) } }, h('span', c.title), c.key ? kbd(c.key) : null, c.why ? h('span.help', c.why) : null)
      })] : null
    }), barred ? h('p.help.why', barred) : null)
  }, { kind: 'pop', at })
}
