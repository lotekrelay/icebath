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

// An element with data-keep holds one list and what stands in its place while it is empty, such as browse and table of ui/list.js. The two
// are never there together, so what has the focus goes away when the list gets its first item or loses its last one.

/** The row of the list in an element with data-keep that the Tab key reaches, else its first one. @param {Element} home @returns {HTMLElement | undefined} */
function rowIn(home) {
  const list = home.querySelector('[data-rows]')
  const own = (/** @type {string} */ rows) => /** @type {HTMLElement | undefined} */ ([...(list?.querySelectorAll(rows) ?? [])].find((r) => r.closest('[data-rows]') === list))
  return own('[data-row][tabindex="0"]') ?? own('[data-row]')
}

/** Where the focus goes in an element with data-keep: the list while it has rows, else what the empty state names, else its first control. @param {Element} home */
function entrance(home) {
  const row = rowIn(home)
  if (row) return row.checkVisibility({ visibilityProperty: true }) && !row.closest('[inert]') ? row : undefined
  const all = stops(home)
  return all.find((x) => x.matches('[data-focus]')) ?? all[0]
}

/**
 * Notes which lists an element is in and whether they have rows now. What it returns gives the place for the focus once the element is gone
 * because one of those lists got its first row or lost its last one, and nothing in every other case.
 * @param {Element | null} el
 */
function origin(el) {
  /** @type {{ home: Element, full: boolean }[]} */
  const homes = []
  for (let home = el?.closest('[data-keep]'); home; home = home.parentElement?.closest('[data-keep]')) homes.push({ home, full: !!rowIn(home) })
  return () => {
    const turned = el?.isConnected ? undefined : homes.find(({ home, full }) => home.isConnected && full !== !!rowIn(home))
    return turned && entrance(turned.home)
  }
}

/** A place the focus should go once it is on the page, because the person opened something. */
let due = /** @type {{ within: () => Element | null, until: number } | null} */ (null)

/** What has the focus inside a list or its empty state, and where the focus goes when that is taken off the page. */
let held = /** @type {{ el: Element, next: () => HTMLElement | undefined } | null} */ (null)
/** Whether the focus moved on by itself while a key may still be down. */
let moved = false

document.addEventListener('focusin', (e) => {
  const el = e.target instanceof Element && e.target.closest('[data-keep]') ? e.target : null
  held = el && { el, next: origin(el) }
})
// An element the person left is still on the page a moment later, and one that was taken away is not. Only the second kind is followed.
document.addEventListener('focusout', () => queueMicrotask(() => { if (held?.el.isConnected && document.activeElement !== held.el) held = null }))

/** Gives the focus a new place when what had it went away with the last row of a list, or with the empty state. Anywhere else it is left alone. */
function regain() {
  if (!held || held.el.isConnected) return
  const { next } = held
  held = null
  if (document.activeElement && document.activeElement !== document.body) return
  const el = next()
  if (!el) return
  moved = true
  el.focus({ preventScroll: !typesIn(el) })
}

// A key that is still down was pressed on what had the focus before, so it does nothing to what has it now.
document.addEventListener('keydown', (e) => {
  if (!e.repeat) moved = false
  else if (moved) { e.preventDefault(); e.stopImmediatePropagation() }
}, true)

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

/**
 * Goes where arrive said once it exists. Only the first [data-focus] counts. One that cannot take the focus is waited for and never passed over
 * for a later one, because the layout does not tell a list that stays empty from one that is a moment away. A list with data-keep tells it by
 * itself: with rows it is the list that takes the focus, and without rows it is the empty state. An empty state without a control is waited for
 * like everything else, and when rows come after its button took the focus, regain takes the focus on to them.
 */
function settle() {
  if (!due) return
  if (performance.now() > due.until) { due = null; return }
  const root = due.within()
  const target = root?.querySelector('[data-focus]:not([hidden])')
  const el = !target ? null : canFocus(target) ? /** @type {HTMLElement} */ (target) : target.matches('[data-keep]') ? entrance(target) : stops(target)[0]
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
new MutationObserver(() => { settle(); regain() }).observe(document, { childList: true, subtree: true, attributes: true, attributeFilter: ['data-focus', 'hidden', 'disabled', 'tabindex'] })

/**
 * Keeps the Tab key inside an element while it is on the page, such as a dialog, and returns what gives the focus back to where it was.
 * @param {HTMLElement} el
 */
export function hold(el) {
  const from = document.activeElement, next = origin(from)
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
      // A list may have another item chosen by now, such as the one a dialog just made. The focus on its old row would choose that one again.
      const row = from?.matches('[data-row]') ? /** @type {HTMLElement | null | undefined} */ (from.closest('[data-rows]')?.querySelector('[data-row][aria-current="true"]')) : null
      const to = row && from?.closest('[data-rows]') === row.closest('[data-rows]') ? row : from
      if (to instanceof HTMLElement && to.isConnected && to !== document.body) to.focus({ preventScroll: true })
      // A dialog that was opened from an empty state and made the first item comes back to a list.
      else next()?.focus({ preventScroll: true })
    }
  }
}
