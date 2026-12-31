// What the window knows about where it is: its own ID, its profile and language, and the server it reached.

import { signal } from '../core/signal.js'

/**
 * How the window stands with its server. joining: it has not said hello yet. on: connected. lost: it lost the server and looks for it.
 * out: this browser is not signed in.
 * @typedef {'joining' | 'on' | 'lost' | 'out'} Phase
 */

/** @typedef {{ name: string }} At A profile the window works in or worked in, under the name it has now. */

/** Where a page that is being loaded again finds the name of its window. */
const KEPT = 'icebath.window'

/**
 * The name of the window. A page that is loaded again in its tab goes on under the name it had, so the server knows it for the window that holds its
 * conversations and refuses it nothing. The name lies in the tab's storage only from the moment one page goes until the next one takes it, so a
 * tab that is copied while its page is there gets a name of its own.
 */
function nameOf() {
  let kept = null
  try { kept = sessionStorage.getItem(KEPT); sessionStorage.removeItem(KEPT) } catch { /* A browser that keeps nothing makes a new window of every page. */ }
  const name = kept && /^[0-9a-f]{32}$/.test(kept) ? kept : Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('')
  addEventListener('pagehide', (e) => { if (!e.persisted) try { sessionStorage.setItem(KEPT, name) } catch { /* As above. */ } })
  return name
}

export const here = {
  /** Names the window on every request. */
  window: nameOf(),
  phase: signal(/** @type {Phase} */ ('joining')),
  /** Why the window has no server, in a sentence. */
  why: signal(''),
  /**
   * Counts the hellos the server answered. It is 0 before the first one. Everything on screen is read again when it changes, because a server
   * that restarted or was replaced keeps nothing of what it told the window before.
   */
  epoch: signal(0),
  /** What tells one run of the server from another. A stream's cursor holds only while it stays the same. */
  run: signal(''),
  /** The profile the window works in. Only named and moved change it. */
  profile: signal(''),
  /** The same as an object: it stays while the profile gets another name, and is another one after the window moved to another profile. @type {At} */
  at: { name: '' },
  /** The language ID the server writes in. */
  language: signal(''),
  /** @type {import('../core/signal.js').Signal<import('../gen/server.js').HelloResponse | null>} The answer to the latest hello. */
  hello: signal(/** @type {any} */ (null)),
  /** @type {import('./host.js').Socket | null} */
  socket: null,
  /** Called when a call found the server gone, so the window looks whether it is. */
  doubt: () => {},
}

/** The profile of the window has this name now. It is the same profile. @param {string} name */
export function named(name) {
  here.at.name = name
  here.profile.value = name
}

/** The window works in another profile from now on. What was set off before stays with the profile the person saw then. @param {string} name */
export function moved(name) {
  if (name === here.profile.peek()) return
  here.at = { name }
  here.profile.value = name
}

/**
 * What the person set off: the profile they saw then, and how much input there had been. since is 0 for what no person set off.
 * @typedef {{ at: At, since: number }} Press
 */

/** Counts the keys and the presses of the pointer. A key that is held and a key like Shift alone count for nothing. */
let inputs = 1
/** @type {Press | null} */
let acting = null
/** The press whose own work runs now. @type {Press | null} */
let trail = null
const { port1, port2 } = new MessageChannel()
port1.onmessage = () => { trail = null }

/** What happens until the browser turns to something else belongs to this press. An action hands its press on this way to whatever waited for it. @param {Press} press */
export function follow(press) {
  trail = press
  port2.postMessage(0)
}

for (const type of ['keydown', 'keyup', 'pointerdown', 'click', 'submit', 'change', 'input', 'drop']) {
  addEventListener(type, (e) => {
    if (!e.isTrusted) return
    if (type === 'pointerdown' || (e instanceof KeyboardEvent && type === 'keydown' && !e.repeat && !['Shift', 'Control', 'Alt', 'AltGraph', 'Meta'].includes(e.key))) inputs++
    follow({ at: here.at, since: inputs })
  }, { capture: true, passive: true })
}

/** The press that what happens now belongs to. @returns {Press} */
export const press = () => acting ?? trail ?? { at: here.at, since: 0 }

/** Whether the person has done nothing else since a press, so what comes of it may take the keyboard. @param {number} since */
export const awaited = (since) => since === inputs

/** The profile that what happens now is for: the one the person saw when they set it off. */
export const actingIn = () => press().at

/**
 * Runs something as part of a press. It holds until run returns or waits for the first time.
 * @template T
 * @param {Press} by @param {() => T} run @returns {T}
 */
export function actIn(by, run) {
  const before = acting
  acting = by
  try { return run() } finally { acting = before }
}

/** Whether what happens now is for the profile the window shows. An answer for another one must not be written into what the page shows. */
export const stayed = () => actingIn() === here.at

/** The headers of a request for a profile. @param {At} [at] */
export function headers(at = here.at) {
  /** @type {Record<string, string>} */
  const h = { 'Icebath-Window': here.window }
  if (at.name) h['Icebath-Profile'] = at.name
  if (here.language.peek()) h['Icebath-Language'] = here.language.peek()
  return h
}
