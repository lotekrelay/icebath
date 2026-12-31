// What the parts about conversations share: the server's word that one changed, what goes on without a window, and what this browser remembers
// of the visits of the person.

import { effect, onCleanup, root, signal, untrack } from '../../core/signal.js'
import { choice } from '../../core/store.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { SessionService } from '../../gen/sessions.js'
import { here } from '../../link/here.js'
import { live } from '../../link/live.js'
import { load } from '../../link/load.js'
import { ongoing } from '../../link/sessions.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/sessions.js').Session} Session */

/** @type {Set<(ids: string[]) => void>} */
const hearers = new Set()
/** Follows which conversations changed, for the whole window. Nothing polls. */
export const watched = root(() => live(() => SessionService.Watch({}), {
  start: () => 0, take: (n) => n + 1, each: (m) => { for (const f of [...hearers]) f(m.ids) }, resting: true, name: 'The changes of the conversations',
}))
/** Says that conversations changed, after a change this window made itself. An empty list is any of them. @param {string[]} [ids] */
export const changed = (ids = []) => { for (const f of [...hearers]) f(ids) }

/**
 * Reads a source again when a conversation changed. While a reply runs that is all the time, so a reading always ends before the next one
 * starts, and a list that takes long is never cut off by the change after.
 * @template T
 * @param {import('../../link/load.js').Source<T>} source @param {(ids: string[]) => boolean} [mine]
 * @returns {import('../../link/load.js').Source<T>}
 */
export function fresh(source, mine = () => true) {
  const due = signal(false)
  const hear = (/** @type {string[]} */ ids) => { if (untrack(() => mine(ids))) due.value = true }
  hearers.add(hear)
  /** @type {ReturnType<typeof setTimeout> | undefined} */
  let timer
  onCleanup(() => { hearers.delete(hear); clearTimeout(timer) })
  effect(() => {
    if (!due.value || source.busy || source.state === 'loading') return
    clearTimeout(timer)
    timer = setTimeout(() => { due.value = false; source.reload() }, 200)
  })
  return source
}

/** The conversations with subagents or commands that still run, whether or not a window shows them. */
export function rosters() {
  const source = load(() => AgentService.Roster({}), { name: 'What runs in the conversations' })
  // The roster changes with what the live sessions do, and nothing else tells it.
  let was = ''
  effect(() => {
    const now = (ongoing.value?.sessions ?? []).map((s) => `${s.sessionId} ${s.busy} ${s.activity}`).join('\n')
    if (was !== now) { const first = was === ''; was = now; if (!first) untrack(() => source.reload()) }
  })
  return fresh(source)
}

/** Until when the person has read each conversation in this browser, for what happened since. */
export const seen = choice('chat seen', /** @type {Record<string, number>} */ ({}))
/** How many conversations this browser remembers the last visit of. */
const REMEMBERED = 200
/** The person leaves a conversation. @param {string} id */
export function left(id) {
  const all = Object.entries({ ...seen.peek(), [id]: Date.now() }).sort((a, b) => b[1] - a[1])
  seen.value = Object.fromEntries(all.slice(0, REMEMBERED))
}

/**
 * What the store has of the conversation a pane shows.
 * @typedef {object} Facts
 * @property {import('../../link/load.js').Source<import('../../gen/sessions.js').ResolveResponse>} stored
 * @property {import('../../link/load.js').Source<import('../../gen/sessions.js').LostResponse>} lost
 * @property {() => number} since Until when the person had read it before this visit, 0 for the first one.
 */
/** @type {WeakMap<Chat, import('../../core/signal.js').Signal<Facts | null>>} */
const all = new WeakMap()
/** @param {Chat} chat */
function slot(chat) {
  let s = all.get(chat)
  if (!s) all.set(chat, (s = signal(/** @type {Facts | null} */ (null))))
  return s
}
/** @param {Chat} chat @returns {Facts | null} */
export const factsOf = (chat) => slot(chat).value
/** The stored conversation a pane shows, null before it was read and for a new one. @param {Chat} chat @returns {Session | null} */
export const storedOf = (chat) => { const s = factsOf(chat)?.stored.value?.session; return s && s.id === chat.id ? s : null }

/** Reads what the store has of a conversation for as long as its pane shows. @param {Chat} chat @returns {Facts} */
export function keep(chat) {
  const mine = (/** @type {string[]} */ ids) => !ids.length || ids.includes(chat.id)
  const stored = fresh(load(() => (chat.id ? SessionService.Resolve({ ref: chat.id, profile: chat.profile }) : null), { name: 'The conversation' }), mine)
  // Another profile sends no changes, so the end of a reply and a new title count too.
  let was = ''
  effect(() => {
    const now = `${chat.id} ${chat.now.busy.value} ${chat.now.title.value}`
    if (chat.id && chat.profile !== here.profile.value && was && was !== now) untrack(() => stored.reload())
    was = now
  })
  // A conversation that is gone is told by the transcript.
  effect(() => { stored.state })
  const lost = fresh(load(() => (chat.id && !chat.now.busy.value ? SessionService.Lost({ session: chat.id, profile: chat.profile }) : null), { name: 'The interrupted replies' }), mine)
  const since = signal(0)
  effect(() => {
    const id = chat.id
    if (!id || !chat.shown()) return
    untrack(() => { since.value = seen.peek()[id] ?? 0 })
    onCleanup(() => left(id))
  })
  const facts = { stored, lost, since: () => since.value }
  slot(chat).value = facts
  return facts
}
