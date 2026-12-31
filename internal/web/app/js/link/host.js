// The part of the server that serves this client, under /webapp/. Everything that depends on the exact shape of that host is in this
// module: where it answers, how a browser signs in and out, and the socket that carries streams.
//
// A browser allows six HTTP/1.1 connections to one origin, across every tab, and each followed stream would hold one. So unary calls are
// plain POST requests, and every stream goes over one WebSocket for the window, which is outside that limit. The socket also carries the
// streams a browser cannot send over fetch.

import { Refusal } from './refusal.js'

/** The folder the client is served from. Every address of the client starts with it. */
export const BASE = '/webapp/'

/** Where a launch from the terminal arrives. Its ticket and everything about the page are in the fragment, which never reaches a server. */
export const LAUNCH = BASE + 'launch'

/** The name this client declares to the server. */
export const CLIENT = { name: 'icebath-web', kind: 'webapp' }

/** The surface of the sessions started here and of the commands run here. */
export const SURFACE = 'webapp'

/** Why the host closed the socket. */
export const Closed = Object.freeze({
  /** The browser session was revoked or expired, or the web client was turned off. */
  SIGNED_OUT: 4401,
  /** The server is stopping. */
  STOPPING: 1012,
})

/** The header that carries the browser key, and the names a WebSocket handshake carries it under. */
const KEY_HEADER = 'Icebath-Browser', PROTOCOL = 'icebath.webapp.v1', KEY_PROTOCOL = 'icebath.key.'
/** Where the browser key is kept. */
const KEPT = 'icebath.browser'

/**
 * The browser key, which a request carries beside the session cookie: another site can make a browser send the cookie, and never the key.
 * It is in localStorage for a browser that stays signed in, and in sessionStorage for one that is signed out when the tab closes.
 */
function key() {
  try { return sessionStorage.getItem(KEPT) ?? localStorage.getItem(KEPT) ?? '' } catch { return held }
}
let held = ''

/** @param {string} text @param {boolean} stay */
function keepKey(text, stay) {
  held = text
  try {
    sessionStorage.removeItem(KEPT)
    localStorage.removeItem(KEPT)
    if (text) (stay ? localStorage : sessionStorage).setItem(KEPT, text)
  } catch { /* A browser that keeps nothing stays signed in while the page is open. */ }
}

/**
 * Whether another tab signed this browser in since the key was used. The key of this tab alone is dropped when the server no longer takes it.
 * @param {string} used
 */
export function renewed(used) {
  try { if (sessionStorage.getItem(KEPT) === used) sessionStorage.removeItem(KEPT) } catch { /* Nothing is kept here. */ }
  if (held === used) held = ''
  const now = key()
  return now !== '' && now !== used
}

/** Whether this browser signed in before. The server says whether that still holds. */
export const known = () => key() !== ''

/**
 * What the host answered to a sign-in. code is the host's own, such as invalid_password, expired_ticket or too_many_attempts, and unreachable
 * when nothing answered.
 * @typedef {{ ok: true, profile: string } | { ok: false, code: string, said: string }} Entry
 */

/** Exchanges the single-use ticket of a launch for this browser's session. @param {string} ticket @returns {Promise<Entry>} */
export const redeem = (ticket) => enter({ ticket }, true)

/** Signs in with the server's password. @param {string} password @param {boolean} stay Whether the browser stays signed in when the tab closes. @returns {Promise<Entry>} */
export const signIn = (password, stay) => enter({ password }, stay)

/** @param {any} body @param {boolean} stay @returns {Promise<Entry>} */
async function enter(body, stay) {
  let answer
  try {
    answer = await fetch(BASE + 'session', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), credentials: 'same-origin', redirect: 'error' })
  } catch {
    return { ok: false, code: 'unreachable', said: 'The server does not answer. Check that icebath is running and that this address is right.' }
  }
  const json = await answer.json().catch(() => null)
  if (answer.ok && json?.key) {
    keepKey(json.key, stay)
    return { ok: true, profile: String(json.profile ?? '') }
  }
  if (answer.status === 404) return { ok: false, code: 'off', said: 'The web client is turned off on this server. Open it from the icebath client on the server\'s computer.' }
  return { ok: false, code: String(json?.error?.code ?? 'refused'), said: wordsOf(json) || 'The server refused the sign-in and did not say why.' }
}

/** The sentence of an answer the host gave in place of a service. @param {any} json */
export const wordsOf = (json) => (typeof json?.error?.message === 'string' ? json.error.message : '')

/**
 * Asks whether this browser is signed in and whether it can sign in with a password. It returns null when the server does not answer.
 * @returns {Promise<{ signedIn: boolean, password: boolean, off: boolean } | null>}
 */
export async function standing() {
  try {
    const answer = await fetch(BASE + 'session', { headers: key() ? { [KEY_HEADER]: key() } : {}, credentials: 'same-origin', redirect: 'error', cache: 'no-store' })
    if (answer.status === 404) return { signedIn: false, password: false, off: true }
    const json = await answer.json()
    return { signedIn: !!json.signed_in, password: !!json.password, off: false }
  } catch { return null }
}

/** Ends this browser's session. */
export async function signOut() {
  const headers = { [KEY_HEADER]: key() }
  keepKey('', true)
  await fetch(BASE + 'session', { method: 'DELETE', headers, credentials: 'same-origin', redirect: 'error' }).catch(() => {})
}

/** Sends a unary call. @param {string} path @param {Record<string, string>} headers @param {string} body @param {AbortSignal} signal */
export function post(path, headers, body, signal) {
  return fetch(path, { method: 'POST', headers: { ...headers, [KEY_HEADER]: key() }, body, signal, credentials: 'same-origin', redirect: 'error', cache: 'no-store' })
}

/** The window headers a stream may carry. The session says who the caller is, so nothing else is ever sent. */
const allowed = new Set(['Icebath-Window', 'Icebath-Profile', 'Icebath-Language', 'Icebath-Yolo'])

/**
 * What happens to one call on the socket.
 * @typedef {object} Heard
 * @property {() => void} [opened] The server took the call and wrote its headers.
 * @property {(message: any) => void} message
 * @property {(error: any) => void} end Called once. Null for a clean end.
 */

/** One WebSocket with many calls on it. It is not opened again once it closed: the window makes another. */
export class Socket {
  /** @param {(code: number, why: string) => void} closed Called once when it closes, after every call on it ended. */
  constructor(closed) {
    this.next = 1
    /** @type {Map<number, Heard>} */
    this.calls = new Map()
    this.closed = closed
    this.over = false
    this.heardAt = performance.now()
    /** The browser key it was opened with. */
    this.key = key()
    this.ws = new WebSocket(BASE + 'socket', [PROTOCOL, KEY_PROTOCOL + this.key])
    /** @type {Promise<boolean>} Whether it opened. */
    this.ready = new Promise((resolve) => {
      this.ws.onopen = () => resolve(true)
      this.ws.onclose = (e) => { resolve(false); this.finish(e.code, e.reason) }
    })
    this.ws.onmessage = (e) => this.receive(e.data)
  }

  /** @param {number} code @param {string} why */
  finish(code, why) {
    if (this.over) return
    this.over = true
    const calls = [...this.calls.values()]
    this.calls.clear()
    for (const call of calls) call.end({ code: 'unavailable', message: 'The connection to the server was lost.', lost: true })
    this.closed(code, why)
  }

  /** Closes it, such as when the server stopped answering. */
  close() {
    this.ws.close()
    this.finish(1006, '')
  }

  /** @param {string} data */
  receive(data) {
    this.heardAt = performance.now()
    let m
    try { m = JSON.parse(data) } catch { return this.close() }
    const call = this.calls.get(m.id)
    if (!call) return
    if (m.opened) call.opened?.()
    if (m.message !== undefined) call.message(m.message)
    if (m.end) {
      this.calls.delete(m.id)
      call.end(m.end.error ?? null)
    }
  }

  /**
   * Opens a call. It returns what sends on it and what stops it.
   * @param {string} path @param {Record<string, string>} headers @param {Heard} heard
   */
  open(path, headers, heard) {
    for (const name of Object.keys(headers)) if (!allowed.has(name)) throw new Error(`The host takes no header ${name}.`)
    if (this.over) throw new Refusal('unavailable', 'The connection to the server was lost.')
    const id = this.next++
    let sending = true
    this.calls.set(id, heard)
    const send = (/** @type {any} */ m) => { if (this.calls.has(id)) this.ws.send(JSON.stringify({ id, ...m })) }
    send({ open: path, headers })
    return {
      /** @param {any} message */
      send: (message) => { if (sending) send({ send: message }) },
      done: () => { if (sending) { sending = false; send({ done: true }) } },
      cancel: () => { sending = false; send({ cancel: true }); this.calls.delete(id) },
      /** How much waits to go out, so an upload does not fill the memory. */
      queued: () => this.ws.bufferedAmount,
    }
  }
}

/**
 * What a launch brings with it.
 * @typedef {object} Launch
 * @property {string} ticket Signs this browser in, once. A terminal whose server is on another computer gets none, so its launch comes without one.
 * @property {string} to The page to open, the same ID as the terminal's.
 * @property {string} arg What to open it with.
 * @property {string} session The conversation the terminal shows.
 * @property {string} profile
 * @property {string} draft What the person had typed and not sent.
 * @property {string} terminal What the terminal calls itself, such as its computer.
 * @property {'link' | 'password' | 'before'} [by] How this browser got signed in: by the ticket, with the password on this page, or before the launch.
 * @property {Record<string, string>} more Anything else it carried, such as a filter.
 */

/**
 * Takes the launch out of the address bar and out of the history, and returns it. It returns null when the page was opened another way.
 * @returns {Launch | null}
 */
export function takeLaunch() {
  if (location.pathname !== LAUNCH) return null
  const all = Object.fromEntries(new URLSearchParams(location.hash.slice(1)))
  history.replaceState(null, '', BASE)
  const { ticket = '', to = '', arg = '', session = '', profile = '', draft = '', terminal = '', ...more } = all
  return { ticket, to, arg, session, profile, draft, terminal, more }
}
