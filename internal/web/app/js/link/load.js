import { batch, computed, effect, inject, onCleanup, signal, untrack } from '../core/signal.js'
import { send } from './call.js'
import { SHOWN } from '../core/keys.js'
import { onChange } from './changes.js'
import { tell } from './desk.js'
import { here } from './here.js'
import { refused } from './refusal.js'
import { Call } from './schema.js'

// The key a page is provided under that says whether it shows. Reads and streams of a page that is not showing rest.
export { SHOWN }

/**
 * What a read or a stream has: loading, ready, broken with the error, ended for a stream that will send nothing more, or idle while it waits
 * for its turn.
 * @typedef {'idle' | 'loading' | 'ready' | 'broken' | 'ended'} State
 */

/**
 * Something read from the server.
 * @template T
 */
export class Source {
  constructor() {
    /** @type {import('../core/signal.js').Signal<State>} */
    this.states = signal(/** @type {State} */ ('idle'))
    /** @type {import('../core/signal.js').Signal<T | undefined>} */
    this.values = signal(/** @type {T | undefined} */ (undefined))
    /** @type {import('../core/signal.js').Signal<import('./refusal.js').Refusal | null>} */
    this.errors = signal(/** @type {any} */ (null))
    /** @type {import('../core/signal.js').Signal<boolean>} */
    this.busies = signal(false)
    this.name = ''
  }

  /** @returns {State} */
  get state() { return this.states.value }
  /** What was read last. It stays while it is read again and after a read failed, and is undefined before the first answer. @returns {T | undefined} */
  get value() { return this.values.value }
  /** Why it is broken or ended. */
  get error() { return this.errors.value }
  /** Whether it is being read again while the last value shows. */
  get busy() { return this.busies.value }
  /** The last value, without depending on it. */
  peek() { return this.values.peek() }
  reload() {}

  /** For load and live. @param {T} value */
  got(value) {
    batch(() => { this.values.value = value; this.errors.value = null; this.busies.value = false; this.states.value = 'ready' })
  }

  /** For load and live. @param {import('./refusal.js').Refusal} error @param {State} [state] @param {number} [patience] */
  broke(error, state = 'broken', patience = 300) {
    batch(() => { this.errors.value = error; this.busies.value = false; this.states.value = state })
    // An error nothing on the page shows is told, so it is never lost. That the server itself is gone is told by the shell.
    setTimeout(() => {
      if (here.phase.peek() === 'on' && this.errors.peek() === error && !this.states.observed && !this.errors.observed) tell({ tone: 'bad', title: this.name, said: error.message, retry: () => this.reload() })
    }, patience)
  }

  /** For load and live. Forgets what was read, such as when it was read for another profile. */
  forget() {
    batch(() => { this.values.value = undefined; this.errors.value = null; this.states.value = 'loading' })
  }
}

/**
 * Reads something from the server, and reads it again when the server restarts or is replaced, when the window's profile or language changes,
 * and when a signal that describe reads before its first await changes. The page shows it with show(), which draws the error and a way to try
 * again.
 *
 *   const status = load(() => ConfigService.Files({}))
 *   const both = load(() => [ConfigService.List({}), ConfigService.Check({})])
 *   const steps = load(async (call) => { const a = await call(X.List({})); return call(X.Get({ id: a.first })) })
 *   const maybe = load(() => id.value ? X.Get({ id: id.value }) : null)     // null reads nothing: idle
 *
 * topics names changes on the server (AgentService.Changes) that make it read again. every reads again after that many milliseconds while the
 * page shows, for a state no stream tells.
 * @template R
 * @param {(call: <O>(c: import('./schema.js').Unary<any, O>) => Promise<O>) => R} describe
 * @param {{ topics?: string[], every?: number, name?: string }} [options]
 * @returns {Source<Answered<R>>}
 */
export function load(describe, options = {}) {
  /** @type {Source<any>} */
  const source = new Source()
  source.name = options.name ?? ''
  const shown = inject(SHOWN)
  const again = signal(0)
  source.reload = () => again.update((n) => n + 1)
  if (options.topics) onChange(options.topics, () => source.reload())
  let latest = 0
  let stale = false
  let profile = here.profile.peek()
  const asleep = computed(() => !!shown && !shown.value)
  effect(() => {
    again.value; here.epoch.value; here.profile.value; here.language.value
    // A page that does not show reads nothing until it shows again.
    if (untrack(() => asleep.value) && latest > 0) stale = true
    if (profile !== here.profile.peek()) { profile = here.profile.peek(); source.forget() }
    const mine = ++latest
    const stop = new AbortController()
    onCleanup(() => stop.abort())
    if (!here.epoch.peek()) { source.states.value = 'loading'; return }
    const { at } = here
    const call = (/** @type {any} */ c) => { check(c); return send(c, { signal: stop.signal, at }) }
    if (stale) { effect(() => { if (!asleep.value) untrack(() => { stale = false; source.reload() }) }); return }
    /** @type {any} */
    let described
    try { described = describe(call) } catch (error) { console.error(error); return untrack(() => source.broke(refused(error))) }
    if (described === null || described === undefined) {
      batch(() => { source.states.value = 'idle'; source.values.value = undefined; source.errors.value = null; source.busies.value = false })
      return
    }
    const work = described instanceof Call ? call(described) : Array.isArray(described) ? Promise.all(described.map((c) => (c instanceof Call ? call(c) : c))) : described
    untrack(() => batch(() => {
      source.busies.value = true
      if (source.states.peek() !== 'ready') source.states.value = 'loading'
    }))
    /** @type {ReturnType<typeof setTimeout>} */
    let timer
    // A tab in the background asks again once the person is back.
    const back = () => { if (!document.hidden) source.reload() }
    const next = () => { if (options.every) timer = setTimeout(() => { if (document.hidden) document.addEventListener('visibilitychange', back, { once: true }); else source.reload() }, options.every) }
    onCleanup(() => { clearTimeout(timer); document.removeEventListener('visibilitychange', back) })
    Promise.resolve(work).then(
      (value) => { if (mine === latest && !stop.signal.aborted) { source.got(value); next() } },
      (error) => { if (mine === latest && !stop.signal.aborted) { source.broke(refused(error)); next() } },
    )
  })
  return source
}

/** @param {any} c */
function check(c) {
  if (!(c instanceof Call) || c.method.shape !== 'unary') throw new TypeError('load takes unary calls. Follow a stream with live, or run it with task.')
}

/**
 * What a description gives once it is answered.
 * @template R
 * @typedef {R extends import('./schema.js').Call<any, any, infer O> ? O
 *   : R extends Promise<infer P> ? P
 *   : R extends any[] ? { [K in keyof R]: R[K] extends import('./schema.js').Call<any, any, infer O> ? O : R[K] }
 *   : R extends null | undefined ? never : R} Answered
 */
