// The client's own settings and what it keeps for the person: how it looks, where they were, what they typed. The server keeps none of
// this. Choices last in this browser (localStorage). Drafts and places last as long as the tab (sessionStorage).

import { Signal, effect, root } from './signal.js'

const prefix = 'icebath.'

/** @type {Map<string, Signal<any>>} */
const kept = new Map()

/** What stopped the browser from keeping something, for the client's own doctor check. @type {{ why: string }} */
export const trouble = { why: '' }

/**
 * A choice of the person that this browser keeps, shared by everything that asks for the same name and by every tab.
 * @template T
 * @param {string} name @param {T} initial
 * @returns {Signal<T>}
 */
export function choice(name, initial) { return keep('localStorage', name, initial) }

/**
 * Something unfinished, such as a message or a form, that is there again when the page is opened again or loaded again in this tab.
 * @template T
 * @param {string} name @param {T} initial
 * @returns {Signal<T>}
 */
export function draft(name, initial) { return keep('sessionStorage', 'draft.' + name, initial) }

/** @param {'localStorage' | 'sessionStorage'} where @param {string} name @param {any} initial @returns {Signal<any>} */
function keep(where, name, initial) {
  const key = prefix + name
  let s = kept.get(where + key)
  if (s) return s
  let value = initial
  try {
    const text = window[where].getItem(key)
    if (text !== null) value = JSON.parse(text)
  } catch (error) { trouble.why = String(error) }
  s = new Signal(value)
  kept.set(where + key, s)
  const plain = JSON.stringify(initial)
  let first = true
  root(() => effect(() => {
    const text = JSON.stringify(s.value)
    if (first) { first = false; return }
    try {
      if (text === plain || text === undefined) window[where].removeItem(key)
      else window[where].setItem(key, text)
      trouble.why = ''
    } catch (error) { trouble.why = String(error) }
  }))
  if (where === 'localStorage') {
    addEventListener('storage', (e) => {
      if (e.storageArea !== localStorage || e.key !== key) return
      try { s.value = e.newValue === null ? initial : JSON.parse(e.newValue) } catch { /* Another version of the client wrote it. */ }
    })
  }
  return s
}
