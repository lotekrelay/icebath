// The stops of the Tab key in the transcript. The key goes through the turn the person is at and no other one, or it would take them a thousand
// presses to get past a long conversation. The arrows go from turn to turn.

import { effect, onCleanup, untrack } from '../../core/signal.js'

const STOPS = 'a[href],button,summary,video,audio,[tabindex="0"]'

/** @param {Element} turn */
function close(turn) {
  for (const el of /** @type {NodeListOf<HTMLElement>} */ (turn.querySelectorAll(STOPS))) {
    if (el.getAttribute('tabindex') === '-1') continue
    el.dataset.off = el.getAttribute('tabindex') ?? ''
    el.tabIndex = -1
  }
}

/** @param {Element} turn */
function open(turn) {
  for (const el of /** @type {NodeListOf<HTMLElement>} */ (turn.querySelectorAll('[data-off]'))) {
    if (el.dataset.off) el.setAttribute('tabindex', el.dataset.off)
    else el.removeAttribute('tabindex')
    delete el.dataset.off
  }
}

/** @param {HTMLElement} inner What holds the turns. @param {() => HTMLElement | null} current The turn the person is at. */
export function oneStop(inner, current) {
  /** @type {Element | null} */
  let at = null
  const settle = () => {
    const now = untrack(current)
    if (now === at) return
    if (at?.isConnected) close(at)
    at = now
    if (now) open(now)
  }
  effect(() => { current(); queueMicrotask(settle) })
  const grown = new MutationObserver((all) => {
    settle()
    /** @type {Set<Element>} */
    const turns = new Set()
    for (const m of all) {
      if (m.target === inner) { for (const n of m.addedNodes) if (n instanceof Element && n.matches('.tn')) turns.add(n) } else {
        const turn = m.target instanceof Element ? m.target.closest('.tn') : null
        if (turn) turns.add(turn)
      }
    }
    for (const turn of turns) if (turn !== at) close(turn)
  })
  grown.observe(inner, { childList: true, subtree: true })
  onCleanup(() => grown.disconnect())
}
