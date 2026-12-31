// How the transcript scrolls. It follows its end while the person is there, stays where they are once they went up, and holds what they look at
// in place when something above it changes.

import { effect, onCleanup, signal, untrack } from '../../core/signal.js'

/** How near the end counts as being there. */
const NEAR = 24

/** @param {HTMLElement} box What scrolls. @param {HTMLElement} inner What grows in it. */
export function follower(box, inner) {
  const atEnd = signal(true)
  let last = 0, due = false
  const gap = () => box.scrollHeight - box.clientHeight - box.scrollTop
  const end = () => { box.scrollTop = box.scrollHeight; last = box.scrollTop }
  const look = () => {
    const top = box.scrollTop
    if (gap() <= NEAR) atEnd.value = true
    // Only going up leaves the end. What grows under the person does not.
    else if (top < last - 1) atEnd.value = false
    last = top
  }
  box.addEventListener('scroll', look, { passive: true })
  const grown = new ResizeObserver(() => { if (atEnd.peek()) end() })
  grown.observe(inner)
  grown.observe(box)
  onCleanup(() => grown.disconnect())
  effect(() => { if (atEnd.value) untrack(() => { if (!due) { due = true; queueMicrotask(() => { due = false; if (atEnd.peek()) end() }) } }) })
  return {
    atEnd, gap,
    end() { atEnd.value = true; end() },
    /**
     * Goes to where an element is. near moves only as far as it takes to see it.
     * @param {Element} el @param {'center' | 'start' | 'end' | 'near'} [where]
     */
    to(el, where = 'center') {
      const a = el.getBoundingClientRect(), b = box.getBoundingClientRect(), top = a.top - b.top, bottom = a.bottom - b.bottom
      const by = where === 'start' || (where === 'center' && a.height > b.height) ? top : where === 'end' ? bottom : where === 'center' ? (top + bottom) / 2 : top < 0 ? top : bottom > 0 ? Math.min(bottom, top) : 0
      if (by < 0) atEnd.value = false
      box.scrollTop += by
      last = box.scrollTop
      atEnd.value = gap() <= NEAR
    },
    /** @param {number} by Pixels. */
    by(by) { if (by < 0 && box.scrollTop > 0) atEnd.value = false; box.scrollTop += by; look() },
    /** Changes something and keeps an element where it is on screen. @param {Element | null | undefined} el @param {() => void} change */
    keep(el, change) {
      const top = el?.getBoundingClientRect().top, was = atEnd.peek()
      // While the change is made the end is not followed, or it would move what the person holds.
      if (el) atEnd.value = false
      change()
      if (!el || top === undefined) return
      // What a listener changes reaches the page once the listener is done.
      queueMicrotask(() => {
        if (el.isConnected) box.scrollTop += el.getBoundingClientRect().top - top
        last = box.scrollTop
        atEnd.value = was && gap() <= NEAR
      })
    },
  }
}
