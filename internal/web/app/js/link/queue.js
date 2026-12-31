// Everything that waits for the person, in every conversation and outside of them, in one list. What stops waiting soonest comes first.

import { computed, effect, root } from '../core/signal.js'
import { McpService } from '../gen/plugins_mcp.js'
import { SkillsService } from '../gen/plugins_skills.js'
import { SudoService } from '../gen/terminal.js'
import { live } from './live.js'
import { ongoing, waitingSessions } from './sessions.js'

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

const sources = root(() => ({
  sudo: live(() => SudoService.Asks({}), { .../** @type {ReturnType<typeof asks<import('../gen/terminal.js').SudoAsk>>} */ (asks()), name: 'Password requests' }),
  secrets: live(() => SkillsService.Secrets({}), { .../** @type {ReturnType<typeof asks<import('../gen/plugins_skills.js').SecretAsk>>} */ (asks()), name: 'Skill secret requests' }),
  connections: live(() => McpService.Watch({}), {
    /** @returns {Map<string, import('../gen/plugins_mcp.js').Operation>} */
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
  }),
}))

/** @type {{ readonly value: Request[], peek(): Request[], readonly observed: boolean }} */
export const waiting = root(() => computed(() => {
  /** @type {Request[]} */
  const all = []
  const titles = new Map((ongoing.value?.sessions ?? []).map((s) => [s.sessionId, s.title || s.preview]))
  const add = (/** @type {any} */ r) => all.push({ title: titles.get(r.session) ?? '', ...r, deadline: r.deadline || 0 })
  for (const s of waitingSessions.value) {
    const at = { session: s.id, profile: s.profile }
    for (const item of s.approvals.value) add({ ...at, key: `approval ${s.id} ${item.id}`, kind: 'approval', item, deadline: item.deadline?.getTime() })
    if (s.questions.value) add({ ...at, key: `questions ${s.id} ${s.questions.value.id}`, kind: 'questions', item: s.questions.value })
    if (s.exhausted.value) add({ ...at, key: `account ${s.id}`, kind: 'account', item: s.exhausted.value })
    for (const item of s.codes.value) add({ ...at, key: `code ${item.id}`, kind: 'code', item, deadline: item.deadline * 1000 })
  }
  for (const item of sources.sudo.value?.values() ?? []) add({ key: `sudo ${item.id}`, session: item.session, profile: item.profile, kind: 'sudo', item })
  for (const item of sources.secrets.value?.values() ?? []) add({ key: `secret ${item.id}`, session: item.session, profile: item.profile, kind: 'secret', item, deadline: item.expires })
  for (const item of sources.connections.value?.values() ?? []) add({ key: `connection ${item.id}`, session: item.session, profile: '', kind: 'connection', item, deadline: item.deadline?.getTime() })
  return all.sort((a, b) => (a.deadline || Infinity) - (b.deadline || Infinity) || a.key.localeCompare(b.key))
}))

/** Keeps the list followed while no page shows it. */
export function keepWaiting() { root(() => effect(() => { waiting.value })) }
