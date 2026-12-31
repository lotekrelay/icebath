// The shape every page of the place has: its head, the emergency stop under it, and the page.

import { h } from '../core/dom.js'
import { effect } from '../core/signal.js'
import { layout, pageHead } from '../shell/layout.js'
import { tabs } from '../ui/fields.js'
import { stopLine } from './stop.js'

/** @typedef {import('../core/dom.js').Child} Child */

/** @param {{ title: string, about?: Child, actions?: Child, main: Child }} o */
export const frame = ({ title, about, actions, main }) => layout({ head: [pageHead({ title, about, actions }), stopLine()], main: h('div.safety', main) })

/**
 * The parts of a page under its tabs. The focus lands on the tab that shows, also when the address chose it: Enter there opens what is open already.
 * @param {Parameters<typeof tabs>[0]} o
 */
export function tabbed(o) {
  const el = h('div.tabbed', { 'data-focus': '' }, tabs(o))
  // At once, not a moment later: the focus lands right after the address changed.
  effect(() => {
    const at = Math.max(0, o.options().findIndex((x) => x.value === o.value.value))
    el.querySelectorAll(':scope > .tabs > [role=tab]').forEach((/** @type {HTMLElement} */ t, /** @type {number} */ i) => { t.tabIndex = i === at ? 0 : -1 })
  })
  return el
}
