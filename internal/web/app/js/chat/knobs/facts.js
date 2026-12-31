// What holds for a conversation beside chat.now and chat.knobs: the settings behind it with the server's words and choices, when the agent
// asks, and what the stored session keeps for itself. Every control of one conversation reads the same copy.

import { computed, onCleanup, provide, root, signal, untrack } from '../../core/signal.js'
import { ApprovalsService } from '../../gen/approvals.js'
import { ConfigService } from '../../gen/config.js'
import { SessionService } from '../../gen/sessions.js'
import { live } from '../../link/live.js'
import { SHOWN, load } from '../../link/load.js'
import { parseValue } from '../../settingsform/yaml.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/config.js').Setting} Setting */
/** @typedef {import('../../gen/config.js').Option} Option */
/** @typedef {'model' | 'effort' | 'speed' | 'account' | 'limit' | 'mixture' | 'personality' | 'approvals' | 'edits' | 'busy' | 'project'} Knob limit is what happens when the account runs out. */
/** @typedef {ReturnType<typeof make>} Facts */

/** The settings of the profile the controls stand on. The server titles and describes each and lists its choices. @type {Partial<Record<Knob, string>>} */
export const KEYS = {
  effort: 'agent.reasoning_effort', speed: 'agent.service_tier', mixture: 'agent.moa.active_preset', personality: 'agent.prompt.personality',
  approvals: 'approvals.mode', edits: 'tools.edit_approval', busy: 'agent.busy_input_mode',
}
const all = /** @type {[Knob, string][]} */ (Object.entries(KEYS))

/** @type {WeakMap<Chat, { facts: Facts, dispose: () => void, holds: number }>} */
const made = new WeakMap()

/** The facts of a conversation, for as long as the component lives. @param {Chat} chat @returns {Facts} */
export function factsOf(chat) {
  const held = made.get(chat) ?? begin(chat)
  made.set(chat, held)
  held.holds++
  onCleanup(() => {
    held.holds--
    setTimeout(() => { if (held.holds === 0 && made.get(chat) === held) { made.delete(chat); held.dispose() } }, 1000)
  })
  return held.facts
}
/** @param {Chat} chat */
const begin = (chat) => root((dispose) => {
  provide(SHOWN, { get value() { return chat.shown() } })
  return { facts: make(chat), dispose, holds: 0 }
})
/** The facts another part of the page follows already. @param {Chat} chat */
export const knownOf = (chat) => made.get(chat)?.facts

/** The value of a setting as text, an empty one for none. @param {Setting | undefined} s */
export function valueOf(s) {
  if (!s) return ''
  const v = parseValue(s.value || s.defaultValue || 'null')
  return v === null || v === undefined ? '' : String(v)
}
/** @param {string} text */
export const capital = (text) => text.charAt(0).toUpperCase() + text.slice(1)
/** The server's title in the middle of a sentence. @param {string} text */
export const lower = (text) => (/^[A-Z][^A-Z]*$/.test(text) ? text.charAt(0).toLowerCase() + text.slice(1) : text)
/** @param {Setting | undefined} s @param {string} value */
const optionOf = (s, value) => s?.options.find((o) => o.value === value)
/** What the server calls a choice, and the choice itself when it has no name. @param {Setting | undefined} s @param {string} value */
export const titled = (s, value) => optionOf(s, value)?.title || capital(value)
/** @param {Setting | undefined} s @param {string} value */
export const described = (s, value) => optionOf(s, value)?.description ?? ''
/** The policies for edits a conversation can have, the strictest first. The profile alone can turn asking off. @param {Setting | undefined} s */
export const editChoices = (s) => (s?.options ?? []).map((o) => o.value).filter((v) => v !== 'off')

/** @param {Chat} chat */
function make(chat) {
  const again = signal(0)
  const changes = live(() => ConfigService.Watch({ profile: chat.profile, keys: all.map(([, key]) => key) }), { start: () => 0, take: (n) => n + 1, name: 'The settings behind the conversation' })
  const changed = computed(() => Math.max(1, changes.value ?? 1) + again.value)
  const settings = load(() => { changed.value; const { profile } = chat; return all.map(([, key]) => ConfigService.Get({ key, profile })) }, { name: 'The settings behind the conversation' })
  const byKnob = computed(() => new Map(all.map(([knob], i) => [knob, settings.value?.[i].setting ?? undefined])))

  const mode = computed(() => { const s = chat.now.state.value; return s ? `${s.approvalMode} ${s.yolo}` : '' })
  const rules = load(() => { changed.value; mode.value; return ApprovalsService.List({ profile: chat.profile, session: chat.id }) }, { name: 'When the agent asks' })
  const record = load(() => { again.value; return chat.id ? SessionService.Resolve({ ref: chat.id, profile: chat.profile }) : null }, { topics: ['sessions'], name: 'What the conversation keeps' })
  /** The values the session keeps: values were chosen for it, base is what the profile had when it began. @type {{ value: { values: Record<string, any>, base: Record<string, any> } }} */
  const own = computed(() => {
    const none = { values: {}, base: {} }
    try { return { ...none, ...JSON.parse(record.value?.session?.modelConfig || '{}')._settings } } catch { return none }
  })

  /** @param {Knob} k */
  const setting = (k) => byKnob.value.get(k)
  /** The key of what happens when an account of the provider in use runs out. */
  const limitKey = () => `providers.${chat.knobs.value?.provider ?? ''}.on_exhausted`
  /** @param {Knob} k */
  const keyOf = (k) => (k === 'limit' ? limitKey() : KEYS[k] ?? '')
  /** What the session keeps under a key. @param {string} key */
  const kept = (key) => String(own.value.values[key] ?? own.value.base[key] ?? '')

  /** The value in force. @param {Knob} k @returns {string} */
  function now(k) {
    const c = chat.knobs.value
    switch (k) {
      case 'model': return c?.model ?? ''
      case 'effort': return c?.effort ?? ''
      case 'speed': return c?.speed ?? ''
      case 'account': return c?.account ?? ''
      case 'mixture': return c?.mixture ?? ''
      case 'busy': return c?.busy ?? ''
      case 'approvals': return rules.value?.sessionMode ?? ''
      case 'limit': return kept(limitKey())
      case 'project': return chat.now.state.value?.project ?? ''
    }
    const key = KEYS[k] ?? ''
    return key in own.value.values || key in own.value.base ? kept(key) : valueOf(setting(k))
  }
  /** Whether it was chosen for this conversation. @param {Knob} k */
  function chosen(k) {
    const c = chat.knobs.value
    switch (k) {
      case 'model': return !!c?.ownModel
      case 'effort': return !!c?.ownEffort
      case 'speed': return !!c?.ownSpeed
      case 'mixture': return !!c?.ownMixture
      case 'busy': return !!c?.ownBusy
      case 'approvals': case 'account': return now(k) !== ''
      case 'project': return false
    }
    const v = own.value.values[keyOf(k)]
    return v !== undefined && v !== null
  }
  /** Where the value comes from, for the end of a sentence. @param {Knob} k */
  function source(k) {
    const c = chat.knobs.value, from = k === 'effort' ? c?.effortFrom : k === 'speed' ? c?.speedFrom : ''
    if (from === 'subagent') return 'set for this subagent'
    if (from === 'run') return 'set for this run'
    if (from === 'model') return `kept for ${c?.model}`
    if (chosen(k)) return 'chosen for this conversation'
    if (k === 'effort' && !from) return 'the model’s own default'
    if (k === 'account') return `chosen by ${c?.providerTitle || 'the provider'}`
    if (k === 'project') return 'the project of the working folder'
    return 'from the profile'
  }
  /** What a person calls the value in force. @param {Knob} k @returns {string} */
  function words(k) {
    const c = chat.knobs.value, value = now(k)
    switch (k) {
      case 'model': return value || 'No model'
      case 'account': return c?.accountTitle || 'The provider chooses'
      case 'approvals': return titled(setting(k), rules.value?.effectiveMode ?? '')
      case 'limit': return value ? capital(value) : 'As the provider says'
      case 'project': return value || 'None'
      case 'effort': return value ? titled(setting(k), value) : 'Default'
    }
    return value ? titled(setting(k), value) : 'None'
  }
  /** What the server calls the control, and what it says about it. @param {Knob} k @returns {[title: string, about: string]} */
  function title(k) {
    switch (k) {
      case 'model': return ['Model', 'The model that answers.']
      case 'account': return ['Account', `The account of ${chat.knobs.value?.providerTitle || 'the provider'} that pays for the replies.`]
      case 'limit': return ['Account limit', 'What happens when the account reaches its limit.']
      case 'approvals': return ['Ask before commands', setting(k)?.description ?? '']
      case 'edits': return ['Ask before edits', setting(k)?.description ?? '']
      case 'project': return ['Project', 'Going into a project moves the conversation to its main folder.']
    }
    return [setting(k)?.title ?? '', setting(k)?.description ?? '']
  }
  return {
    settings, rules, record, setting, keyOf, now, chosen, source, words, title,
    /** Whether risky commands run without asking. */
    unasked: () => !!chat.now.state.value?.yolo || !!rules.value?.skipped || !!rules.value?.launched || rules.value?.effectiveMode === 'off',
    /** Reads everything again after a change made here. */
    refresh() { untrack(() => { again.update((n) => n + 1); chat.knobs.reload() }) },
    /** Where the control of a knob stands on the page, the newest last. @type {Map<Knob, HTMLElement[]>} */
    places: new Map(),
  }
}
