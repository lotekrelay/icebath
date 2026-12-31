// The conversations the window follows. However many parts of the page show one, it has one stream (AgentService.Watch), which goes on from
// its last event after a break. The window also follows every conversation that waits for the person, so what waits can be answered from any
// page.

import { effect, onCleanup, root, signal, untrack } from '../core/signal.js'
import { AgentService } from '../gen/plugins_agent.js'
import { BrowserService } from '../gen/plugins_browser.js'
import { here } from './here.js'
import { live } from './live.js'
import { showing } from './presence.js'

/** @typedef {import('../gen/plugins_agent.js').WatchResponse} Event */
/** @typedef {{ event: (event: Event) => void, restart?: () => void }} Listener restart is called when the stream starts over: what was built from
 *   earlier events is replaced by what comes next. */

/** One followed conversation. */
export class Session {
  /** @param {string} profile @param {string} id */
  constructor(profile, id) {
    this.profile = profile
    this.id = id
    this.holds = 0
    /** @type {Set<Listener>} */
    this.listeners = new Set()
    /** The approvals that wait. */
    this.approvals = signal(/** @type {import('../gen/plugins_agent.js').Approval[]} */ ([]))
    /** The questions that wait. */
    this.questions = signal(/** @type {import('../gen/plugins_agent.js').Questions | null} */ (null))
    /** The provider account that ran out. */
    this.exhausted = signal(/** @type {import('../gen/plugins_agent.js').AccountExhausted | null} */ (null))
    /** Its state as the server told it last: who holds it, and whether this window may write in it. */
    this.state = signal(/** @type {import('../gen/plugins_agent.js').State | null} */ (null))
    /** The one-time codes the browser of this conversation waits for. */
    this.codes = signal(/** @type {import('../gen/plugins_browser.js').CodeAsk[]} */ ([]))
    let sequence = 0, epoch = '', opening = true
    /** @type {{ dispose: () => void, source: import('./load.js').Source<any>, codes: import('./load.js').Source<any> }} */
    this.stream = root((dispose) => ({
      dispose,
      source: live(() => AgentService.Watch({ sessionId: id, profile }), {
        start: () => {
          sequence = 0; epoch = ''; opening = true
          for (const l of this.listeners) l.restart?.()
          return 0
        },
        take: (n, event) => {
          if (event.sequence && event.sequence <= sequence) return n
          if (event.sequence) sequence = event.sequence
          if (event.cursor) { epoch = event.cursor.epoch; sequence = Math.max(sequence, event.cursor.sequence) }
          this.prompts(event, opening)
          if (event.snapshotEnd) opening = false
          for (const l of [...this.listeners]) l.event(event)
          return n + 1
        },
        resume: () => (epoch ? { afterSequence: sequence, epoch } : null),
        resting: true,
        name: 'The conversation',
      }),
      codes: live(() => BrowserService.Codes({ session: id, profile }), {
        start: () => { this.codes.value = []; return 0 },
        take: (n, ask) => {
          this.codes.update((all) => [...all.filter((x) => x.id !== ask.id), ...(ask.ended ? [] : [ask])])
          return n
        },
        final: ['failed_precondition', 'invalid_argument'],
        resting: true,
      }),
    }))
    // A browser that never asks for a code is no trouble of the person.
    effect(() => { this.stream.codes.state })
  }

  /** What the stream has: its state and its error. */
  get source() { return this.stream.source }

  /** @param {Event} event @param {boolean} opening */
  prompts(event, opening) {
    if (event.cursor && opening) { this.approvals.value = []; this.questions.value = null; this.exhausted.value = null }
    if (event.state) this.state.value = event.state
    if (event.approvals) this.approvals.value = event.approvals.pending
    if (event.questions) this.questions.value = event.questions.id ? event.questions : null
    if (event.exhausted) this.exhausted.value = event.exhausted
    if (event.busy === true) this.exhausted.value = null
    if (event.withdrawn) {
      const { id, kind } = event.withdrawn
      if (kind === 'approval') this.approvals.update((all) => (all.some((a) => a.id === id) ? all.filter((a) => a.id !== id) : all))
      else if (this.questions.peek()?.id === id) this.questions.value = null
    }
  }

  /**
   * Hears every event from the start of the conversation. The stream starts over when it runs already, so a listener never misses what came
   * before it.
   * @param {Listener} listener
   */
  listen(listener) {
    const late = this.source.peek() !== undefined
    this.listeners.add(listener)
    onCleanup(() => this.listeners.delete(listener))
    if (late) this.source.reload()
  }
}

/** @type {Map<string, Session>} */
const open = new Map()
/** Counts what is opened and closed, for whoever asks about a conversation before it is followed. */
const turns = signal(0)

/** @param {string} profile @param {string} id */
const keyOf = (profile, id) => `${profile || here.profile.peek()} ${id}`

/** Follows a conversation until the component ends. @param {string} profile @param {string} id @returns {Session} */
export function follow(profile, id) {
  const key = keyOf(profile, id)
  let s = open.get(key)
  if (!s) { open.set(key, (s = root(() => new Session(profile || here.profile.peek(), id)))); turns.update((n) => n + 1) }
  const held = s
  held.holds++
  onCleanup(() => {
    if (--held.holds > 0) return
    // One that is shown again at once, such as while the page changes, keeps its stream.
    setTimeout(() => { if (held.holds === 0 && open.get(key) === held) { open.delete(key); held.stream.dispose(); turns.update((n) => n + 1) } }, 3000)
  })
  return held
}

/** Follows a conversation the page shows, and tells the server that the person sees it here. @param {string} profile @param {string} id */
export function show(profile, id) {
  showing(id)
  return follow(profile, id)
}

/** Every conversation with work in it or with something that waits, across the profiles this window reaches. */
export const ongoing = root(() => live(() => AgentService.Ongoing({}), { resting: true, name: 'The running conversations' }))

/**
 * Whether this window may write in a conversation, and who holds it. One window holds a conversation, and only the server knows which other ones
 * may write beside it, so the answer comes from the state the server sends once the window follows the conversation. Until then can is
 * undefined: nothing is offered that may be refused.
 * @param {string} id @param {string} [profile]
 * @returns {{ can: boolean | undefined, holder: '' | 'here' | 'launcher' | 'other' }} holder is empty when no window holds it. launcher is the window that opened this
 *   browser, which shares its conversations.
 */
export function writing(id, profile = '') {
  if (!id) return { can: true, holder: '' }
  turns.value
  const state = open.get(keyOf(profile, id))?.state.value
  const live = ongoing.value?.sessions.find((s) => s.sessionId === id)
  const by = state ? state.holder : live?.holder ?? ''
  const holder = !by ? '' : by === here.window ? 'here' : live?.shared ? 'launcher' : 'other'
  return { can: state ? state.mine || !state.holder : undefined, holder }
}

/** The sessions that wait for the person, each followed while it waits. @type {import('../core/signal.js').Signal<Session[]>} */
export const waitingSessions = signal(/** @type {Session[]} */ ([]))

root(() => {
  /** @type {Map<string, { session: Session, end: () => void }>} */
  const held = new Map()
  effect(() => {
    const now = new Map((ongoing.value?.sessions ?? []).filter((s) => s.waiting).map((s) => [s.profile + ' ' + s.sessionId, s]))
    untrack(() => {
      for (const [key, h] of held) if (!now.has(key)) { h.end(); held.delete(key) }
      for (const [key, s] of now) {
        if (!held.has(key)) root((end) => held.set(key, { session: follow(s.profile, s.sessionId), end }))
      }
      waitingSessions.value = [...held.values()].map((h) => h.session)
    })
  })
})
