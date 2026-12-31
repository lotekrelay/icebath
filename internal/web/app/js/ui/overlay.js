// What lies over the page: dialogs, the palette and popovers. Only one takes keys at a time, the last one opened. Esc closes it and the
// focus goes back to where it was.

import { h, mount } from '../core/dom.js'
import { hold } from '../core/focus.js'
import { layer } from '../core/keys.js'
import { onCleanup, root, signal, untrack } from '../core/signal.js'
import { iconButton } from './parts.js'

/** @typedef {{ close: () => void, el: HTMLElement }} Overlay */

/** What is open, the last one on top. @type {import('../core/signal.js').Signal<Overlay[]>} */
export const overlays = signal(/** @type {Overlay[]} */ ([]))

/**
 * Opens something over the page.
 * @param {(close: () => void) => any} view
 * @param {{ kind?: 'scrim' | 'pop', focus?: 'first' | 'self', onclose?: () => void, at?: Element }} [options] focus self puts the focus on the
 *   whole of it, so no key can press a button by accident. at places a popover under an element.
 * @returns {() => void} What closes it.
 */
export function overlay(view, { kind = 'scrim', focus = 'first', onclose, at } = {}) {
  return untrack(() => root((dispose) => {
    const box = h(kind === 'scrim' ? 'div.scrim' : 'div.popbox', { tabindex: -1 })
    let over = false
    const close = () => {
      if (over) return
      over = true
      overlays.update((all) => all.filter((o) => o !== me))
      layer.value--
      dispose()
      unmount()
      box.remove()
      // The page takes the focus only once it is in reach again.
      cover()
      release()
      onclose?.()
    }
    const me = { close, el: box }
    document.body.append(box)
    const release = hold(box)
    layer.value++
    const unmount = mount(box, () => view(close))
    overlays.update((all) => [...all, me])
    cover()
    if (kind === 'scrim') box.addEventListener('mousedown', (/** @type {MouseEvent} */ e) => { if (e.target === box) close() })
    else {
      if (at) place(box.firstElementChild, at)
      const outside = (/** @type {PointerEvent} */ e) => { if (!box.contains(/** @type {Node} */ (e.target)) && !at?.contains(/** @type {Node} */ (e.target))) close() }
      document.addEventListener('pointerdown', outside, true)
      onCleanup(() => document.removeEventListener('pointerdown', outside, true))
    }
    // What the view names, else its first field, else its first button. The button that closes a dialog is never it.
    const first = focus === 'first' ? box.querySelector('[data-focus]') ?? box.querySelector('input,textarea,select') ?? box.querySelector('button:not(header button)') : null
    if (first) first.focus()
    else { const whole = box.firstElementChild; whole.tabIndex = -1; whole.focus({ focusVisible: false }) }
    return close
  }))
}

/** Keeps everything under the top overlay out of reach. */
function cover() {
  const all = overlays.peek()
  const app = document.querySelector('.app')
  if (app) /** @type {HTMLElement} */ (app).inert = all.some((o) => o.el.classList.contains('scrim'))
  all.forEach((o, i) => { o.el.inert = i < all.length - 1 })
}

/** @param {any} pop @param {Element} at */
function place(pop, at) {
  const r = at.getBoundingClientRect()
  if (innerWidth <= 700) return
  pop.style.top = `${r.bottom + 7}px`
  if (r.left + pop.offsetWidth > innerWidth - 12) pop.style.right = `${innerWidth - r.right}px`
  else pop.style.left = `${r.left}px`
}

/** Closes the top one. It returns false when nothing is open. */
export function closeTop() {
  const top = overlays.peek().at(-1)
  top?.close()
  return !!top
}

/**
 * Opens a dialog with a title.
 * @param {string} title
 * @param {(close: () => void) => any} view
 * @param {{ wide?: boolean, focus?: 'first' | 'self', onclose?: () => void, mark?: 'red' | 'ice' }} [options]
 */
export function dialog(title, view, { wide, focus, onclose, mark = 'ice' } = {}) {
  const id = `d${++count}`
  return overlay((close) => h('div.dialog.brackets', { class: `${mark === 'ice' ? 'ice' : ''} ${wide ? 'wide-dialog' : ''}`, role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': id },
    h('header', h('h2', { id }, title), iconButton('close', 'Close', close)), view(close)), { focus, onclose })
}
let count = 0

/**
 * A menu under an element.
 * @param {Element} at @param {() => import('../core/keys.js').Command[]} commands
 */
export function menu(at, commands) {
  overlay((close) => h('div.pop.menu', { role: 'menu', 'data-rows': '' }, commands().filter((c) => c.when?.() !== false).map((c, i) =>
    h('button.mi', { type: 'button', role: 'menuitem', 'data-row': '', tabindex: i ? -1 : 0, class: c.danger ? 'no' : '', onclick: (/** @type {Event} */ e) => { close(); c.run(e) } }, c.title))), { kind: 'pop', at })
}
