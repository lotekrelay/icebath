// Where the focus is, and who may move it. The rule: the focus moves because the person did something, never because something arrived.

/** What can take the focus. */
const FOCUSABLE = 'a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex],[contenteditable]:not([contenteditable=false]),summary'

/** Whether an element is on the page and can take the focus. @param {Element} el */
export const canFocus = (el) => el instanceof HTMLElement && el.matches(FOCUSABLE) && el.tabIndex >= 0 && el.checkVisibility({ visibilityProperty: true }) && !el.closest('[inert]')

/** Everything inside an element the Tab key reaches, in order. @param {Element} root @returns {HTMLElement[]} */
export const stops = (root) => /** @type {HTMLElement[]} */ ([...root.querySelectorAll(FOCUSABLE)].filter(canFocus))

/** Whether the person types text in the element. @param {EventTarget | null} el */
export function typesIn(el) {
  if (!(el instanceof HTMLElement)) return false
  if (el.isContentEditable || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) return true
  return el instanceof HTMLInputElement && !['checkbox', 'radio', 'button', 'submit', 'range', 'color', 'file'].includes(el.type)
}

/** A place the focus should go once it is on the page, because the person opened something. */
let due = /** @type {{ within: () => Element | null, until: number } | null} */ (null)

/**
 * Moves the focus to the first [data-focus] inside an element, or keeps that in mind until one appears. Anything the person does with the
 * keyboard or the pointer meanwhile takes that back. Only what the person set off may call it, such as opening a page.
 * @param {() => Element | null} within
 */
export function arrive(within) {
  due = { within, until: performance.now() + 15_000 }
  // The page takes in where it was opened on first, so a list has its stop on the item the address names.
  queueMicrotask(settle)
}

/** Goes where arrive said once it exists. */
function settle() {
  if (!due) return
  if (performance.now() > due.until) { due = null; return }
  const root = due.within()
  const target = root?.querySelector('[data-focus]:not([hidden])')
  const el = target ? (canFocus(target) ? /** @type {HTMLElement} */ (target) : stops(target)[0]) : null
  if (!el) return
  due = null
  el.focus({ preventScroll: !typesIn(el) })
}

/** Forgets where the focus was to go, because the person did something else. @param {Event} e */
function taken(e) {
  if (!due) return
  if (e.type === 'keydown' && ['Control', 'Shift', 'Alt', 'Meta'].includes(/** @type {KeyboardEvent} */ (e).key)) return
  due = null
}

for (const type of ['keydown', 'pointerdown']) document.addEventListener(type, taken, true)
new MutationObserver(settle).observe(document, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-focus', 'hidden', 'disabled', 'tabindex'] })

/**
 * Keeps the Tab key inside an element while it is on the page, such as a dialog, and returns what gives the focus back to where it was.
 * @param {HTMLElement} el
 */
export function hold(el) {
  const from = document.activeElement
  const keys = (/** @type {KeyboardEvent} */ e) => {
    if (e.key !== 'Tab') return
    const all = stops(el)
    if (!all.length) { e.preventDefault(); el.focus(); return }
    const at = all.indexOf(/** @type {HTMLElement} */ (document.activeElement))
    if (e.shiftKey ? at <= 0 : at === all.length - 1) { e.preventDefault(); all[e.shiftKey ? all.length - 1 : 0].focus() }
  }
  el.addEventListener('keydown', keys)
  return () => {
    el.removeEventListener('keydown', keys)
    if (el.contains(document.activeElement) || document.activeElement === document.body || !document.activeElement) {
      if (from instanceof HTMLElement && from.isConnected && from !== document.body) from.focus({ preventScroll: true })
    }
  }
}
