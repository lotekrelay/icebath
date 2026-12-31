import { batch, onCleanup, signal, untrack } from '../core/signal.js'
import { open, requestId, send } from './call.js'
import { ask, tell, want } from './desk.js'
import { actIn, follow, here, press } from './here.js'
import { broken, failed, judged, worked } from './outcome.js'
import { lost, refused } from './refusal.js'
import { Call } from './schema.js'

/** @typedef {import('./outcome.js').Outcome} Outcome */
/** @typedef {import('./here.js').Press} Press */
/** @typedef {ReturnType<typeof open>} Opened */

/**
 * Something the person set off: a call or a task that runs, and how it went.
 * @template {any[]} A
 * @template S
 */
export class Action {
  /** @param {string} name @param {(args: A, by: Press) => Promise<Outcome>} perform */
  constructor(name, perform) {
    this.name = name
    this.perform = perform
    /** Whether it runs now. */
    this.pending = signal(false)
    /** What it runs with, for a list in which one row acts. @type {import('../core/signal.js').Signal<A | null>} */
    this.args = signal(/** @type {A | null} */ (null))
    /** How it went last. Null before it ended for the first time and while it runs. @type {import('../core/signal.js').Signal<Outcome | null>} */
    this.outcome = signal(/** @type {Outcome | null} */ (null))
    /** What a task has shown so far. @type {import('../core/signal.js').Signal<S | undefined>} */
    this.progress = signal(/** @type {S | undefined} */ (undefined))
    /** @type {AbortController | null} */
    this.stopper = null
    // The outcome of an action whose page is gone is told as a notice.
    this.gone = false
  }

  /**
   * Runs it. While it runs a second call does nothing and returns the first one's outcome. The outcome shows where the page reads
   * this.outcome, and as a notice when the page reads it nowhere. All of it is for the profile the window works in now, however long it waits.
   * When the window moved to another one meanwhile, a notice tells how it went, because the page shows something else by then.
   * @type {(...args: A) => Promise<Outcome>}
   */
  run = (...args) => {
    if (this.running) return this.running
    this.stopper = new AbortController()
    const by = press(), { at } = by
    batch(() => { this.pending.value = true; this.args.value = args; this.outcome.value = null; this.progress.value = undefined })
    this.running = this.perform(args, by).catch(broken).then((outcome) => {
      this.running = null
      batch(() => { this.pending.value = false; this.args.value = null; if (at === here.at) this.outcome.value = outcome })
      if (at !== here.at || this.gone || !this.outcome.observed) this.say(outcome, args, by)
      follow(by)
      return outcome
    })
    return this.running
  }

  /** @type {Promise<Outcome> | null} */
  running = null

  /** @param {Outcome} outcome @param {A} args @param {Press} by */
  say(outcome, args, by) {
    if (!outcome.said && worked(outcome)) return
    if (outcome.error?.stopped) return
    const { at } = by
    const title = at === here.at ? this.name : `${this.name}, in the profile ${at.name}`
    actIn(by, () => tell({ tone: outcome.tone, title: outcome.tone === 'bad' ? title : '', said: outcome.said, detail: outcome.detail, next: outcome.next,
      retry: outcome.tone === 'bad' && !this.gone ? () => { this.run(...args) } : undefined }))
  }

  /** Stops what runs. */
  stop() { this.stopper?.abort() }

  /** Forgets how it went, such as when the person edits the form again. */
  clear() { if (!this.pending.peek()) this.outcome.value = null }
}

/**
 * @param {string} name @param {(args: any[], by: Press) => Promise<Outcome>} perform @param {boolean} stops
 * @returns {Action<any, any>}
 */
function action(name, perform, stops) {
  const a = new Action(name, perform)
  try { onCleanup(() => { a.gone = true; if (stops) a.stop() }) } catch { /* Made outside a page: it lasts as long as the window. */ }
  return a
}

/**
 * A change on the server. describe says which call it is. outcome reads the answer and says how it went: it has to be given, because the
 * server reports many failures inside an answer and writes its own sentences. An answer that says it failed in a field outcome never read is
 * shown as failed.
 *
 *   const rename = act('Rename the profile', (name) => ProfileService.Rename({ old, new: name }), (done) => did(done.name))
 *   rename.run('work')
 *
 * confirm asks before it runs, with a question made from the same arguments. A typed refusal is settled here: consent is asked for in the
 * server's words and the call goes again with it, a missing sign-in or model opens what gives it and the call goes again.
 * @template {any[]} A
 * @template Out
 * @param {string} name What the person did, for the title of a notice.
 * @param {(...args: A) => import('./schema.js').Unary<any, Out>} describe
 * @param {(answer: Out, ...args: A) => Outcome} outcome
 * @param {{ confirm?: (...args: A) => import('./desk.js').Question | null, worded?: (...args: A) => { title: string, yes: string } }} [options] worded names what
 *   the server asks a consent for. The text of the question stays the server's.
 * @returns {Action<A, undefined>}
 */
export function act(name, describe, outcome, options = {}) {
  if (typeof outcome !== 'function') throw new TypeError(`The action ${name} does not say how it went. Give act a function that reads the answer.`)
  /** @type {Action<any, any>} */
  const a = action(name, (args, by) => settle(name, args, by, options.confirm, describe, async (call) => {
    if (call.method.shape !== 'unary') throw new TypeError('act takes a unary call. Run a stream with task.')
    try {
      return judged(await send(call, { signal: a.stopper?.signal, at: by.at }), (answer) => actIn(by, () => untrack(() => outcome(/** @type {any} */ (answer), .../** @type {any} */ (args))))) ?? failed('')
    } catch (error) {
      const outcome = broken(error)
      if (outcome.question && options.worded) outcome.question = { ...outcome.question, ...options.worded(.../** @type {any} */ (args)) }
      return outcome
    }
  }), false)
  return a
}

/**
 * Asks what has to be asked, runs the call, and runs it again when the person settled what it wanted.
 * @param {string} name
 * @param {any[]} args
 * @param {Press} by The press it comes of.
 * @param {((...args: any[]) => import('./desk.js').Question | null) | undefined} confirm
 * @param {(...args: any[]) => Call<any, any, any>} describe
 * @param {(call: any) => Promise<Outcome>} perform
 * @returns {Promise<Outcome>}
 */
async function settle(name, args, by, confirm, describe, perform) {
  const question = confirm?.(...args)
  if (question) {
    if (!(await ask(question, by.since))) return quiet()
    // What comes next comes of the answer.
    by = { at: by.at, since: press().since }
  }
  let call = actIn(by, () => untrack(() => describe(...args)))
  if (!(call instanceof Call)) throw new TypeError(`The action ${name} does not describe a call.`)
  for (let round = 0; ; round++) {
    // One action keeps one ID however often it is sent, and a request that changed is another action. A request that names an empty ID itself
    // goes without one.
    if (call.takes('requestId') && call.request.requestId !== '' && (!call.request.requestId || round > 0)) call = call.with({ requestId: requestId() })
    const outcome = await perform(call).catch(broken)
    if (outcome.question && round < 5) {
      if (!(await ask(outcome.question, by.since))) return quiet()
      by = { at: by.at, since: press().since }
      call = call.with(outcome.changes)
      continue
    }
    if (outcome.need && round < 5 && (await want(outcome.need, outcome.said, outcome.subject ?? { call }))) continue
    return outcome
  }
}

/** The person said no, so nothing happened and nothing is said. @returns {Outcome} */
const quiet = () => ({ ...broken(refused(new DOMException('', 'AbortError'))), said: '' })

/**
 * A stream of the server run to its end, such as an installation. outcome is called with every message and returns null until one says how it
 * went. A stream that ends without that is a failure: the server stopped before the work was done.
 *
 *   const backup = task('Create a backup', () => BackupService.Create({}), {
 *     progress: (shown, m) => m.step ? [...(shown ?? []), m.step] : shown,
 *     outcome: (m) => m.done ? did(m.done.path) : null,
 *   })
 *   backup.run();  backup.progress.value;  backup.stop()
 *
 * send gives the messages of a stream the client sends, such as the parts of a file. Leaving the page stops the task unless background is set.
 * @template {any[]} A
 * @template M
 * @template [S=M]
 * @param {string} name
 * @param {(...args: A) => import('./schema.js').Stream<any, M> | import('./schema.js').Upload<any, M>} describe
 * @param {{ outcome: (message: M, ...args: A) => Outcome | null | undefined, progress?: (shown: S | undefined, message: M) => S | undefined,
 *   confirm?: (...args: A) => import('./desk.js').Question | null, send?: (...args: A) => AsyncIterable<any>, background?: boolean }} options
 * @returns {Action<A, S>}
 */
export function task(name, describe, options) {
  if (typeof options?.outcome !== 'function') throw new TypeError(`The task ${name} does not say how it went. Give task an outcome that reads its messages.`)
  /** @type {Action<any, any>} */
  const a = action(name, (args, by) => settle(name, args, by, options.confirm, /** @type {any} */ (describe), (call) => new Promise((resolve, reject) => {
    if (call.method.shape !== 'stream' && call.method.shape !== 'upload') throw new TypeError('task takes a stream. Send a unary call with act.')
    const signal = /** @type {AbortController} */ (a.stopper).signal
    /** @type {Outcome | null} */
    let went = null
    let over = false
    const end = (/** @type {() => void} */ how) => { if (!over) { over = true; signal.removeEventListener('abort', stop); how() } }
    const stop = () => { stream?.cancel(); end(() => reject(new DOMException('', 'AbortError'))) }
    /** @type {Opened | undefined} */
    let stream
    stream = open(call, {
      message(m) {
        if (over) return
        try {
          went = judged(m, (seen) => actIn(by, () => untrack(() => options.outcome(/** @type {any} */ (seen), .../** @type {any} */ (args))))) ?? went
          if (options.progress) a.progress.update((shown) => options.progress?.(shown, /** @type {any} */ (m)))
          else a.progress.value = m
        } catch (error) { stream?.cancel(); end(() => reject(error)) }
      },
      end(error) {
        end(() => {
          if (error) reject(error.lost ? lost('The connection to the server was lost while this ran. It may have done part of the work.') : error)
          else resolve(went ?? failed('It ended early: the server stopped before the work was done.', { next: 'It may have done part of the work. Try again.' }))
        })
      },
    }, by.at)
    signal.addEventListener('abort', stop)
    if (signal.aborted) return stop()
    if (call.method.shape === 'upload') upload(stream, options.send?.(.../** @type {any} */ (args)), () => over).catch((error) => { stream?.cancel(); end(() => reject(error)) })
  })), !options.background)
  return a
}

/** Sends the parts of an upload, waiting while too much is on its way. @param {Opened} stream @param {AsyncIterable<any> | undefined} parts @param {() => boolean} over */
async function upload(stream, parts, over) {
  if (!parts) throw new TypeError('A task that sends a stream needs send, which gives its messages.')
  for await (const part of parts) {
    if (over()) return
    stream.send(part)
    while (stream.queued() > 4 << 20 && !over()) await new Promise((resolve) => setTimeout(resolve, 20))
  }
  stream.done()
}

/**
 * The parts of a file as the messages of an upload.
 * @param {Blob} file
 * @param {(chunk: Uint8Array, first: boolean) => any} message
 * @param {number} [size]
 */
export async function* parts(file, message, size = 256 << 10) {
  for (let at = 0; at < file.size || at === 0; at += size) yield message(new Uint8Array(await file.slice(at, at + size).arrayBuffer()), at === 0)
}

/**
 * A stream both sides send on, such as a voice conversation or the picture of a desktop. It lasts until the component ends or close is called.
 * end is called once with how it ended, null for a clean end, and it has to be given.
 * @template In, Out
 * @param {import('./schema.js').Pipe<In, Out>} call
 * @param {{ message: (message: Out) => void, end: (error: import('./refusal.js').Refusal | null) => void, opened?: () => void }} heard
 * @returns {{ send: (message: import('./schema.js').Init<In>) => void, done: () => void, close: () => void }}
 */
export function pipe(call, heard) {
  if (call.method.shape !== 'pipe') throw new TypeError('pipe takes a stream both sides send on.')
  if (typeof heard.end !== 'function') throw new TypeError('A pipe has to hear how it ended.')
  const opened = open(call, heard)
  try { onCleanup(() => opened.cancel()) } catch { /* The caller closes it. */ }
  return { send: opened.send, done: opened.done, close: opened.cancel }
}
