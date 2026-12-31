import { batch, computed, effect, inject, onCleanup, signal, untrack } from '../core/signal.js'
import { open } from './call.js'
import { here } from './here.js'
import { SHOWN, Source } from './load.js'
import { Refusal, refused } from './refusal.js'
import { Call } from './schema.js'

/** The codes that end following for good, whatever the stream. */
const FINAL = ['unimplemented', 'not_found', 'permission_denied']
/** How long the stream of a page that no longer shows stays open. */
const LINGER = 30_000
const LONGEST = 60_000

/**
 * How the messages of a stream make its value. Without any of this every message is the whole answer.
 * @template M, T
 * @typedef {object} Following
 * @property {() => T} [start] The value before the first message of a stream that starts over.
 * @property {(held: T, message: M) => T} [take] The value after a message. Return a new value for a change and the same one for none.
 * @property {(message: M) => boolean} [mark] The message that ends a stream's opening snapshot. Nothing shows until it came, and it replaces
 *   everything held from an earlier stream.
 * @property {(held: T) => any} [resume] The changes to the request that go on after a break from what is held, such as a cursor. It is not used
 *   on another server or after a profile switch. Null starts over.
 * @property {string[]} [restart] Codes that make a resumed stream start over.
 * @property {string[]} [final] More codes that end following for good.
 * @property {(held: T) => boolean} [complete] Whether a clean end now is the end of what the stream follows, such as a job that finished.
 * @property {(message: M, held: T) => void} [each] Called with every message, after the value took it.
 * @property {boolean} [resting] Keep following while the page does not show.
 * @property {string} [name] What the stream is about, for a notice when nothing on the page shows its error.
 */

/**
 * Follows a stream for as long as the page shows it, and opens it again by the rules of the client contract when it breaks: after a pause
 * that doubles from one second to one minute, at once on another server or profile, never after a final code.
 *
 *   const stops = live(() => PauseService.Watch({}))                       // every message is the whole answer
 *   const jobs = live(() => ProcessService.Watch({}), listed(...))        // a snapshot, then changes
 *
 * describe may return null to follow nothing.
 * @template M
 * @template [T=M]
 * @param {() => import('./schema.js').Stream<any, M> | null | undefined | false} describe
 * @param {Following<M, T>} [options]
 * @returns {Source<T>}
 */
export function live(describe, options = {}) {
  const source = /** @type {Source<any>} */ (new Source())
  source.name = options.name ?? ''
  const shown = options.resting ? null : inject(SHOWN)
  const again = signal(0)
  source.reload = () => again.update((n) => n + 1)
  // A page that no longer shows keeps its stream for a while, for a person who comes straight back.
  const wanted = signal(true)
  if (shown) effect(() => {
    if (shown.value) { wanted.value = true; return }
    const timer = setTimeout(() => { wanted.value = false }, LINGER)
    onCleanup(() => clearTimeout(timer))
  })
  const start = options.start ?? (() => undefined)
  const take = options.take ?? ((/** @type {any} */ _, /** @type {any} */ m) => m)
  /** The server run and profile that what is held came from. */
  let from = ''
  /** @type {any} */
  let held
  let whole = ''
  const described = computed(() => describe() || null, (a, b) => a?.key === b?.key)
  let was = ''
  let profile = here.profile.peek()

  effect(() => {
    again.value
    const on = wanted.value && here.phase.value === 'on' && here.epoch.value
    const call = described.value
    const place = `${here.run.value} ${here.profile.value} ${here.language.value}`
    if (!call) {
      batch(() => { source.states.value = 'idle'; source.values.value = undefined; source.errors.value = null })
      return
    }
    if (!(call instanceof Call) || call.method.shape !== 'stream') throw new TypeError('live takes a stream of the server.')
    if (was !== call.key || profile !== here.profile.peek()) { was = call.key; profile = here.profile.peek(); from = ''; source.forget() }
    if (!on) { if (source.states.peek() === 'idle') source.states.value = 'loading'; return }
    let ended = false, pause = 1000
    /** @type {ReturnType<typeof setTimeout> | undefined} */
    let timer
    /** @type {{ cancel: () => void } | null} */
    let stream = null
    onCleanup(() => { ended = true; clearTimeout(timer); stream?.cancel() })

    const begin = () => {
      const changes = from === place && options.resume ? options.resume(held) : null
      const began = Date.now()
      let fresh = false, open_ = !options.mark
      /** @type {any} */
      let next = changes ? held : start()
      if (changes) open_ = true
      const publish = () => { held = next; from = place; source.got(held) }
      const message = (/** @type {any} */ m, /** @type {any} */ json) => {
        if (ended) return
        try {
          if (options.take || options.mark) {
            const before = next
            next = take(next, m)
            if (!open_ && options.mark?.(m)) { open_ = true; fresh = true; publish() }
            else if (open_ && (next !== before || source.states.peek() !== 'ready')) { fresh = true; publish() }
          } else {
            const text = JSON.stringify(json)
            next = m
            if (text !== whole || source.states.peek() !== 'ready' || from !== place) { fresh = text !== whole; whole = text; publish() }
          }
          options.each?.(m, next)
        } catch (error) {
          console.error(error)
          end(refused(error))
        }
      }
      const end = (/** @type {import('./refusal.js').Refusal | null} */ error) => {
        if (ended) return
        stream?.cancel()
        stream = null
        if (!error && options.complete?.(next)) { ended = true; source.states.value = 'ended'; return }
        // The window lost its server. The stream opens again once it said hello.
        if (error?.lost) { source.broke(error); return }
        if (error && changes && options.restart?.includes(error.code)) { from = ''; begin(); return }
        if (error && (FINAL.includes(error.code) || options.final?.includes(error.code))) { ended = true; source.broke(error, 'ended'); return }
        if (fresh || Date.now() - began > pause) pause = 1000
        source.broke(error ?? new Refusal('unavailable', 'The server closed the stream. It opens again in a moment.'), 'broken', 10_000)
        timer = setTimeout(begin, pause / 2 + Math.random() * pause / 2)
        pause = Math.min(pause * 2, LONGEST)
      }
      try {
        stream = open(changes ? call.with(changes) : call, { message, end }, here.at)
      } catch (error) { end(refused(error)) }
    }
    untrack(begin)
  })
  return source
}

/**
 * The options of a stream that sends every item, then a mark, then each change: a list held by ID.
 * @template M, I
 * @param {{ mark: (message: M) => boolean, item: (message: M) => I | null | undefined, id: (item: I) => string, gone?: (message: M) => string | null | undefined | false }} by
 * @returns {Following<M, Map<string, I>>}
 */
export function listed({ mark, item, id, gone }) {
  return {
    start: () => new Map(), mark,
    take(held, message) {
      const left = gone?.(message)
      if (left && held.has(left)) { const next = new Map(held); next.delete(left); return next }
      const one = item(message)
      return one ? new Map(held).set(id(one), one) : held
    },
  }
}

/**
 * The options of a stream of signals that something changed. opened is the message that marks it open: everything it covers is read again
 * then, because changes made while the stream was down are not sent again. The value counts the signals.
 * @template M
 * @param {{ opened: (message: M) => boolean, on: (message: M | null) => void, name?: string }} by on gets null when everything may have changed.
 * @returns {Following<M, number>}
 */
export function signals({ opened, on, name }) {
  return { start: () => 0, take: (n) => n + 1, each: (m) => on(opened(m) ? null : m), name }
}
