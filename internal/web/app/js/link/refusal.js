// A call that failed: the server's code, its sentence and its details. A program branches on the code and the details, never on the words.

import { fromBase64 } from './schema.js'

/**
 * @typedef {'canceled' | 'unknown' | 'invalid_argument' | 'deadline_exceeded' | 'not_found' | 'already_exists' | 'permission_denied' |
 *   'resource_exhausted' | 'failed_precondition' | 'aborted' | 'out_of_range' | 'unimplemented' | 'internal' | 'unavailable' | 'data_loss' |
 *   'unauthenticated'} Code
 */

/** The code details the server attaches. They have a name and nothing else. */
export const Detail = Object.freeze({
  LOCKED: 'config_key_locked', IGNORED: 'config_ignored', MASKED: 'config_masked', PHANTOM: 'config_phantom', UNREADABLE: 'config_unreadable',
  PROFILE_GONE: 'config_profile_gone', CUSTOM: 'config_custom', WIDE: 'config_wide', CONSENT: 'config_consent',
  NEEDS_MODEL: 'icebath.agent.NeedsModel', NOT_CONFIGURED: 'icebath.agent.ProviderNotConfigured',
  EXHAUSTED: 'icebath.agent.ProviderCredentialsExhausted', RATE_LIMITED: 'icebath.agent.ProviderRateLimited', SIGN_IN: 'icebath.agent.ProviderSignIn',
})

export class Refusal extends Error {
  /**
   * @param {Code} code
   * @param {string} message
   * @param {{ type: string, value: string }[]} [details]
   */
  constructor(code, message, details = []) {
    super(message)
    this.name = 'Refusal'
    this.code = code
    this.details = details
    /** The call timed out after it was sent, and it may have changed something. */
    this.uncertain = false
    /** The window lost the server while the call ran, rather than the server refusing it. */
    this.lost = false
    /** The person stopped the call here. A call the server canceled by itself failed. */
    this.stopped = false
  }

  /** Whether the server attached the code detail. @param {string} type */
  marked(type) { return this.details.some((d) => d.type === type) }

  /**
   * The message detail of a type, null when the server attached none or it cannot be read.
   * @template T
   * @param {import('./schema.js').Message<T>} type
   * @returns {T | null}
   */
  detail(type) {
    const found = this.details.find((d) => d.type === type.type)
    if (!found) return null
    try { return type.parse(fromBase64(found.value ?? '')) } catch { return null }
  }
}

/** What an HTTP answer without a Connect error means. @type {Record<number, Code>} */
const statuses = { 400: 'internal', 401: 'unauthenticated', 403: 'permission_denied', 404: 'unimplemented', 429: 'unavailable', 499: 'canceled', 502: 'unavailable', 503: 'unavailable', 504: 'unavailable' }

/** Words of a transport and not of the server: something on the way broke the connection and passed on what it told itself. */
const TRANSPORT = /stream error|stream ID \d|INTERNAL_ERROR|RST_STREAM|GOAWAY|http2:|unexpected EOF|^EOF$|connection reset|broken pipe|use of closed network|\b(read|write|dial) (tcp|udp|unix)\b|failed to fetch|NetworkError|load failed/i
const BROKE = 'The connection to the server broke before this finished. Part of it may be done, so check before you try again.'

/** Reads the error of a Connect answer. @param {any} error @param {number} [status] @returns {Refusal} */
export function refusalOf(error, status = 0) {
  const code = error?.code ?? statuses[status] ?? 'unknown'
  if (TRANSPORT.test(error?.message ?? '')) return lost(BROKE)
  return new Refusal(code, error?.message || said(code), error?.details ?? [])
}

/** @param {string} code */
function said(code) {
  switch (code) {
    case 'unavailable': return 'The server cannot be reached right now.'
    case 'unauthenticated': return 'This browser is not signed in to the server.'
    case 'unimplemented': return 'This server does not have that feature.'
    case 'canceled': return 'The server stopped this before it was done.'
  }
  return 'The server did not say what went wrong.'
}

/** The call ended because the window lost its server. */
export function lost(message = 'The connection to the server was lost before it answered.') {
  const r = new Refusal('unavailable', message)
  r.lost = true
  return r
}

/** The person stopped the call. */
export function stopped() {
  const r = new Refusal('canceled', 'It was stopped.')
  r.stopped = true
  return r
}

/** Turns anything thrown into a refusal. @param {unknown} error @returns {Refusal} */
export function refused(error) {
  if (error instanceof Refusal) return error
  if (error instanceof DOMException && error.name === 'AbortError') return stopped()
  const words = error instanceof Error ? error.message : String(error)
  return TRANSPORT.test(words) ? lost(BROKE) : new Refusal('unknown', words)
}
