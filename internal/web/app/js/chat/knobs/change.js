// Changing what holds: every choice goes to the server with the one call that makes it, and the server's sentence says how it went.

import { signal, untrack } from '../../core/signal.js'
import { ApprovalsService } from '../../gen/approvals.js'
import { ConfigService } from '../../gen/config.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { ProjectService } from '../../gen/plugins_projects.js'
import { ProviderService } from '../../gen/provider.js'
import { Refusal, SessionService } from '../../gen/sessions.js'
import { act } from '../../link/act.js'
import { SURFACE } from '../../link/host.js'
import { did, failed, partly, worked } from '../../link/outcome.js'
import { writeValue } from '../../settingsform/yaml.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('./facts.js').Facts} Facts */
/** @typedef {import('./facts.js').Knob} Knob */
/** @typedef {import('../../link/outcome.js').Outcome} Outcome */
/** @typedef {'here' | 'once' | 'global' | 'always' | 'profile'} Reach How far a choice goes: this conversation, the next reply alone, this one and new
 *   ones, every conversation on the model in force, or new conversations. */
/**
 * @typedef {object} Pick
 * @property {Knob} knob
 * @property {string} value
 * @property {boolean} [clear] Takes the choice back.
 * @property {string} [provider] The provider of a model, or the one an account belongs to.
 * @property {Reach} [reach]
 * @property {string} [ask] What to confirm first: the server's words for what the choice allows.
 * @property {string} [token] Confirms a model the server warned about.
 * @property {At} [at] The conversation it was made in. It is noted when the choice is made, so everything the choice needs goes there, whatever shows meanwhile.
 */
/** @typedef {{ id: string, profile: string }} At A conversation, without an ID for one that has not begun. */
/** @typedef {Pick & { at: At }} Bound */
/** @typedef {{ pick: Bound, answer: import('../../gen/provider.js').GuardResponse }} Warning */

/** @param {Chat} chat @param {Facts} f */
export function changer(chat, f) {
  /** @param {Bound} p @param {number} revision @returns {import('../../link/schema.js').Unary<any, any>} */
  function call(p, revision) {
    const { knob, value, clear = false, provider = '', reach = 'here' } = p, { profile } = p.at, at = { sessionId: p.at.id, profile }
    if (reach === 'profile') return ConfigService.Set({ key: f.keyOf(knob), profile: profile, value: writeValue(value) })
    switch (knob) {
      case 'model': return AgentService.SetModel({ ...at, provider, model: value, clear, reach: reach === 'here' ? 'session' : reach, confirm: p.token ?? '' })
      case 'effort': return AgentService.SetEffort({ ...at, effort: value, clear, forModel: reach === 'always' })
      case 'speed': return AgentService.SetSpeed({ ...at, speed: value, clear, global: reach === 'global' })
      case 'mixture': return AgentService.SetMixture({ ...at, mixture: value, clear })
      case 'busy': return AgentService.SetBusy({ ...at, mode: value, clear })
      case 'account': return AgentService.SetAccount({ ...at, provider, account: value, clear })
      case 'limit': return AgentService.SetAccount({ ...at, provider, onExhausted: value, clear })
      case 'edits': return AgentService.SetEdits({ ...at, policy: value, clear, expectedRevision: revision })
      case 'approvals': return ApprovalsService.Skip({ session: p.at.id, profile: profile, mode: value })
      case 'personality': return AgentService.Command({ ...at, line: `/personality ${value || 'none'}`, surface: SURFACE })
      case 'project': return ProjectService.Enter({ profile: profile, project: value, session: p.at.id })
    }
  }
  const set = act('Change this conversation', (/** @type {Bound} */ p, /** @type {number} */ revision) => call(p, revision), (a, p) => {
    if (p.reach === 'profile') return did(a.note || 'New conversations start with it.')
    if (p.knob === 'personality') return a.outcome === 'ran' ? did(a.output) : failed(a.output)
    if (a.warning) return partly(a.said, { detail: a.warning })
    return did(a.said || a.note || a.message || '')
  }, { confirm: (p) => (p.ask ? { title: 'Let the agent do more without asking?', text: p.ask, yes: 'Allow it', danger: true } : null) })
  const read = act('Read the conversation', (/** @type {At} */ at) => SessionService.Resolve({ ref: at.id, profile: at.profile }), (a) => ({ ...did(), subject: a.session?.runtimeRevision ?? 0 }))
  const allow = act('Stop asking about the model', (/** @type {Bound} */ p) => ProviderService.Allow({ provider: p.provider ?? '', model: p.value, profile: p.at.profile }), () => did())
  const guard = act('Check the model', (/** @type {Bound} */ p) => ProviderService.Guard({ provider: p.provider ?? '', model: p.value, profile: p.at.profile, held: chat.knobs.value?.held ?? 0, from: chat.knobs.value?.model ?? '' }), (a, p) => {
    if (a.never) return failed(a.text, { next: 'Pick another model.' })
    if (a.warnings.length) warned.value = { pick: p, answer: a }
    return did()
  })
  const here = () => ({ id: chat.id, profile: chat.profile })
  /** What the server says about a model before it is used. @type {import('../../core/signal.js').Signal<Warning | null>} */
  const warned = signal(/** @type {any} */ (null))
  /** The last thing that ran, whose outcome counts. */
  const last = signal(/** @type {import('../../link/act.js').Action<any, any>} */ (set))
  /** @param {import('../../link/act.js').Action<any, any>} a @param {any[]} args @returns {Promise<Outcome>} */
  const run = (a, ...args) => { last.value = a; return a.run(...args) }

  /** @param {Bound} p @returns {Promise<Outcome>} */
  async function send(p) {
    if (p.knob !== 'edits' || p.reach === 'profile') return run(set, p, 0)
    // The policy for edits is set against the revision the session has, so a newer change is never overwritten unseen.
    for (let round = 0; ; round++) {
      const seen = await run(read, p.at)
      if (!worked(seen)) return seen
      const o = await run(set, round ? { ...p, ask: '' } : p, seen.subject)
      if (round > 0 || o.error?.detail(Refusal)?.reason !== 'revision_conflict') return o
    }
  }
  /** Starts the conversation first when it has no session yet. @param {Bound} p @returns {Promise<Outcome | null>} */
  const begun = (p) => (p.reach === 'profile' || p.at.id ? send(p) : new Promise((resolve) => {
    let there = false
    chat.begin((id) => { there = true; send({ ...p, at: { ...p.at, id } }).then(resolve) }).then(() => chat.begins.running).then(() => { if (!there) resolve(null) })
  }))
  /** @param {Bound} p */
  async function change(p) {
    const o = await begun(p)
    if (o && worked(o) && !o.error) f.refresh()
    return o
  }
  return {
    warned,
    pending: () => set.pending.value || guard.pending.value || read.pending.value || allow.pending.value || chat.begins.pending.value,
    /** How the last change went, for outcome(). */
    shown: { get outcome() { return last.value.outcome } },
    /** The same for a control that shows the change by itself: only what went wrong. */
    wrong: { outcome: { get value() { const o = last.value.outcome.value; return o && (o.tone === 'bad' || o.tone === 'warn') ? o : null } } },
    clear() { for (const a of [set, guard, read, allow]) a.clear(); warned.value = null },
    /**
     * Makes the choice. A model goes past the server's guards first. It returns whether the choice holds now, and what the server said.
     * @param {Pick} made @returns {Promise<{ holds: boolean, said: Outcome | null }>}
     */
    async run(made) {
      const p = { ...made, at: made.at ?? here() }
      warned.value = null
      if (p.knob === 'model' && !p.clear && p.provider && !p.token) {
        const checked = await run(guard, p)
        if (!worked(checked) || checked.error || untrack(() => warned.value)) return { holds: false, said: checked }
      }
      const said = await change(p)
      return { holds: !!said && worked(said) && !said.error, said }
    },
    /** Uses the model the server warned about. @param {boolean} lasting The server stops asking about it. */
    async confirm(lasting) {
      const w = warned.peek()
      if (!w) return { holds: false, said: null }
      const p = { ...w.pick, token: w.answer.token }
      if (lasting) { const o = await run(allow, p); if (!worked(o)) return { holds: false, said: o } }
      const said = await change(p)
      return { holds: !!said && worked(said) && !said.error, said }
    },
  }
}

/** Whether a choice lets the agent do more without asking than what holds. @param {string} from @param {string} to @param {string[]} strictest The choices, the strictest first. */
export const widens = (from, to, strictest) => { const was = strictest.indexOf(from), next = strictest.indexOf(to); return was >= 0 && next > was }
