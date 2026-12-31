// Everything that waits for the person, in every conversation and outside of them, in one list. What stops waiting soonest comes first.

import { computed, effect, root, signal, untrack } from '../core/signal.js'
import { McpService } from '../gen/plugins_mcp.js'
import { SkillsService } from '../gen/plugins_skills.js'
import { SudoService } from '../gen/terminal.js'
import { here } from './here.js'
import { live } from './live.js'
import { followed, ongoing, ours, waitingSessions } from './sessions.js'

/**
 * One request. kind says which of the server's messages item is.
 * @typedef {{ key: string, session: string, profile: string, title: string, deadline: number } & (
 *   { kind: 'approval', item: import('../gen/plugins_agent.js').Approval } |
 *   { kind: 'questions', item: import('../gen/plugins_agent.js').Questions } |
 *   { kind: 'account', item: import('../gen/plugins_agent.js').AccountExhausted } |
 *   { kind: 'code', item: import('../gen/plugins_browser.js').CodeAsk } |
 *   { kind: 'sudo', item: import('../gen/terminal.js').SudoAsk } |
 *   { kind: 'secret', item: import('../gen/plugins_skills.js').SecretAsk } |
 *   { kind: 'connection', item: import('../gen/plugins_mcp.js').Operation })} Request title is the conversation's, and deadline is in Unix
 *   milliseconds, 0 for one that waits on.
 */

/**
 * The options of a stream of asks that sends what is open, then each ask and each settled ID.
 * @template {{ id: string }} I
 * @returns {import('./live.js').Following<{ ask: I | null, settled: string | null }, Map<string, I>>}
 */
const asks = () => ({
  start: () => new Map(),
  take(held, m) {
    if (m.settled) { if (!held.has(m.settled)) return new Map(held); const next = new Map(held); next.delete(m.settled); return next }
    return m.ask ? new Map(held).set(m.ask.id, m.ask) : held
  },
  // The server says at once which of the asks still shown were settled while the stream was down.
  resume: (held) => ({ shown: [...held.keys()] }),
  final: ['failed_precondition'],
  resting: true,
})

/** @typedef {Map<string, import('../gen/plugins_mcp.js').Operation>} Operations */

/** The options of a stream of connection requests, which sends what is open, then every change of each. @returns {import('./live.js').Following<import('../gen/plugins_mcp.js').Operation, Operations>} */
const operations = () => ({
  start: () => new Map(),
  mark: (op) => op.listed,
  take(held, op) {
    if (op.listed) return held
    const was = held.get(op.id)
    if (was && op.seq <= was.seq) return held
    const next = new Map(held)
    if (op.settled) next.delete(op.id)
    else next.set(op.id, op)
    return next
  },
  resting: true,
  name: 'Connection requests',
})

/** What is asked outside of the conversations' own streams, for one profile. @param {string} profile */
const follow = (profile) => ({
  sudo: live(() => SudoService.Asks({ profile }), { .../** @type {ReturnType<typeof asks<import('../gen/terminal.js').SudoAsk>>} */ (asks()), name: 'Password requests' }),
  secrets: live(() => SkillsService.Secrets({ scope: { profile } }), { .../** @type {ReturnType<typeof asks<import('../gen/plugins_skills.js').SecretAsk>>} */ (asks()), name: 'Skill secret requests' }),
  connections: live(() => McpService.Watch({ profile }), operations()),
})

/** The same for the window's profile and for each one a conversation with work in it belongs to. @type {import('../core/signal.js').Signal<Map<string, ReturnType<typeof follow> & { end: () => void }>>} */
const sources = signal(new Map())
root(() => {
  const profiles = computed(() => [...new Set([here.profile.value, ...(ongoing.value?.sessions ?? []).map((s) => s.profile)])].filter(Boolean).sort().join('\n'))
  effect(() => {
    const now = profiles.value.split('\n').filter(Boolean)
    untrack(() => {
      const next = new Map(sources.peek())
      for (const [profile, one] of next) if (!now.includes(profile)) { one.end(); next.delete(profile) }
      for (const profile of now) if (!next.has(profile)) root((end) => next.set(profile, { ...follow(profile), end }))
      sources.value = next
    })
  })
})

/** The connection requests of each conversation of this window. The server asks the person only while somebody watches with the conversation's own
 * ID, and a request nobody hears is refused by itself. */
const connecting = signal(/** @type {{ profile: string, source: import('./load.js').Source<Operations> }[]} */ ([]))
root(() => {
  /** @type {Map<string, { profile: string, source: import('./load.js').Source<Operations>, end: () => void }>} */
  const held = new Map()
  effect(() => {
    const now = new Map(ours().map((s) => [`${s.profile} ${s.id}`, s]))
    untrack(() => {
      let changed = false
      for (const [key, h] of held) if (!now.has(key)) { h.end(); held.delete(key); changed = true }
      for (const [key, { profile, id }] of now) {
        if (held.has(key)) continue
        root((end) => held.set(key, { profile, source: live(() => McpService.Watch({ profile, session: id }), operations()), end }))
        changed = true
      }
      if (changed) connecting.value = [...held.values()]
    })
  })
})

/** Every connection request once, as it was told last, with the profile it belongs to. */
function connections() {
  /** @type {Map<string, { profile: string, op: import('../gen/plugins_mcp.js').Operation }>} */
  const all = new Map()
  for (const { profile, source } of [...[...sources.value].map(([profile, from]) => ({ profile, source: from.connections })), ...connecting.value]) {
    for (const op of source.value?.values() ?? []) if ((all.get(`${profile} ${op.id}`)?.op.seq ?? -1) < op.seq) all.set(`${profile} ${op.id}`, { profile, op })
  }
  return all.values()
}

/** @type {{ readonly value: Request[], peek(): Request[], readonly observed: boolean }} */
export const waiting = root(() => computed(() => {
  /** @type {Request[]} */
  const all = []
  const titles = new Map((ongoing.value?.sessions ?? []).map((s) => [s.sessionId, s.title || s.preview]))
  const add = (/** @type {any} */ r) => all.push({ title: titles.get(r.session) ?? '', ...r, deadline: r.deadline || 0 })
  // The server does not say that a conversation waits for a one-time code, so the ones on screen are asked too.
  for (const s of new Set([...waitingSessions.value, ...followed()])) {
    const at = { session: s.id, profile: s.profile }
    for (const item of s.approvals.value) add({ ...at, key: `approval ${s.id} ${item.id}`, kind: 'approval', item, deadline: item.deadline?.getTime() })
    if (s.questions.value) add({ ...at, key: `questions ${s.id} ${s.questions.value.id}`, kind: 'questions', item: s.questions.value })
    if (s.exhausted.value) add({ ...at, key: `account ${s.id}`, kind: 'account', item: s.exhausted.value })
    for (const item of s.codes.value) add({ ...at, key: `code ${item.id}`, kind: 'code', item, deadline: item.deadline * 1000 })
  }
  for (const [profile, from] of sources.value) {
    for (const item of from.sudo.value?.values() ?? []) add({ key: `sudo ${item.id}`, session: item.session, profile: item.profile || profile, kind: 'sudo', item })
    for (const item of from.secrets.value?.values() ?? []) add({ key: `secret ${item.id}`, session: item.session, profile: item.profile || profile, kind: 'secret', item, deadline: item.expires })
  }
  for (const { profile, op: item } of connections()) add({ key: `connection ${item.id}`, session: item.session, profile, kind: 'connection', item, deadline: item.deadline?.getTime() })
  return all.sort((a, b) => (a.deadline || Infinity) - (b.deadline || Infinity) || a.key.localeCompare(b.key))
}))

/** Keeps the list followed while no page shows it. */
export function keepWaiting() { root(() => effect(() => { waiting.value })) }
