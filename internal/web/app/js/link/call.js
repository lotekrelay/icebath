// Sending calls: the Connect protocol, the deadlines, and what may be sent twice. Only the files of this folder use it. A page describes a
// call and hands it to load, live, act or task.

import { actingIn, headers, here } from './here.js'
import { post, wordsOf } from './host.js'
import { Refusal, lost, refusalOf, refused, stopped } from './refusal.js'

/** How long a prompt call waits for its answer. */
export const REQUEST_WAIT = 120_000
/** How long a call that may go to the next server waits for one: two minutes for the old one to stop and five for the new one to start. */
const RESTART_WAIT = 420_000

/** A new ID for one action of the person. The action keeps it when it is sent again. */
export const requestId = () => crypto.randomUUID()

/**
 * Sends a unary call and returns its answer. It throws a Refusal.
 * @template Out
 * @param {import('./schema.js').Unary<any, Out>} call
 * @param {{ signal?: AbortSignal, wait?: number, bare?: boolean, at?: import('./here.js').At }} [options] bare leaves the profile and the language out.
 *   at is the profile it is for, the one of the moment of the call when it is left out. It stays that one however long the call waits.
 * @returns {Promise<Out>}
 */
export async function send(call, { signal, wait = call.method.long ? 0 : REQUEST_WAIT, bare = false, at = actingIn() } = {}) {
  const epoch = here.epoch.peek()
  try {
    return await once(call, signal, wait, bare, at)
  } catch (error) {
    const r = refused(error)
    const repeatable = call.method.restarts && (!call.takes('requestId') || !!call.request.requestId)
    if (r.code !== 'unavailable' || !repeatable || bare) throw r
    if (!(await joined(epoch, signal))) throw r
    return await once(call, signal, wait, bare, at)
  }
}

/** @param {import('./schema.js').Unary<any, any>} call @param {AbortSignal | undefined} signal @param {number} wait @param {boolean} bare @param {import('./here.js').At} at */
async function once(call, signal, wait, bare, at) {
  const { method } = call
  const deadline = wait ? AbortSignal.timeout(wait) : null
  const until = signal && deadline ? AbortSignal.any([signal, deadline]) : signal ?? deadline ?? new AbortController().signal
  /** @type {Record<string, string>} */
  const head = { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1', ...(bare ? { 'Icebath-Window': here.window } : headers(at)) }
  if (wait) head['Connect-Timeout-Ms'] = String(wait)
  try {
    const answer = await post(method.path, head, JSON.stringify(call.json), until)
    const text = await answer.text()
    let json
    try { json = text ? JSON.parse(text) : {} } catch { json = answer.ok ? undefined : { message: plain(answer, text) } }
    if (!answer.ok) {
      if (answer.status === 401 && !json?.code) here.doubt()
      // The host answers in the form of the HTTP API when a request does not reach a service.
      throw refusalOf(json?.code ? json : { message: wordsOf(json) || json?.message }, answer.status)
    }
    if (json === undefined) throw new Refusal('internal', 'The server sent an answer this client cannot read.')
    return method.output.decode(json)
  } catch (error) {
    if (error instanceof Refusal) throw error
    if (signal?.aborted) throw stopped()
    if (deadline?.aborted) {
      const uncertain = !method.reads && !method.repeats && !call.request.requestId
      const r = new Refusal('deadline_exceeded', `The server did not answer within ${Math.round(wait / 1000)} seconds.` +
        (uncertain ? ' It may still have made the change, so check before you try again.' : ' Try again.'))
      r.uncertain = uncertain
      throw r
    }
    here.doubt()
    throw method.reads ? lost() : lost('The connection to the server broke before it answered. It may still have made the change, so check before you try again.')
  }
}

/** The text of an answer that is no JSON. A page of something between the browser and the server, such as a proxy, says nothing about the call. @param {Response} answer @param {string} text */
const plain = (answer, text) => (/html/i.test(answer.headers.get('Content-Type') ?? '') || /^\s*</.test(text) ? '' : text.trim())

/** Waits until the window said hello after epoch. It returns false when that takes too long. @param {number} epoch @param {AbortSignal} [signal] */
function joined(epoch, signal) {
  return new Promise((resolve) => {
    const end = Date.now() + RESTART_WAIT
    const look = () => {
      if (here.phase.peek() === 'on' && here.epoch.peek() > epoch) resolve(true)
      else if (signal?.aborted || here.phase.peek() === 'out' || Date.now() > end) resolve(false)
      else setTimeout(look, 200)
    }
    look()
  })
}

/**
 * Opens a stream on the window's socket.
 * @template Out
 * @param {import('./schema.js').Call<'stream' | 'upload' | 'pipe', any, Out>} call
 * @param {{ opened?: () => void, message: (message: Out, json: any) => void, end: (error: Refusal | null) => void }} heard
 * @param {import('./here.js').At} [at] The profile it is for.
 */
export function open(call, heard, at = actingIn()) {
  const { method } = call
  const { socket } = here
  if (!socket) throw lost('The window has no connection to the server.')
  let over = false
  const end = (/** @type {Refusal | null} */ error) => { if (!over) { over = true; heard.end(error) } }
  const stream = socket.open(method.path, headers(at), {
    opened: heard.opened,
    message: (json) => { if (!over) heard.message(method.output.decode(json), json) },
    end: (error) => {
      if (!error) return end(null)
      const r = refusalOf(error)
      r.lost = !!error.lost
      end(r)
    },
  })
  // A stream of the server takes one request. A stream of the client takes as many as it is given.
  if (method.shape === 'stream') { stream.send(call.json); stream.done() }
  return {
    /** @param {any} message */
    send: (message) => { if (!over) stream.send(method.input.encode(message)) },
    done: () => { if (!over) stream.done() },
    cancel: () => { if (!over) { over = true; stream.cancel() } },
    queued: () => stream.queued(),
  }
}
