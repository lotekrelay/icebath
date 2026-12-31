// The server's settings as the server describes them: one copy for the whole window, brought up to date by every save, and by what another
// client or an editor changes while a form shows. Nothing here knows a key, a group or a choice by name.

import { computed, root, signal, untrack } from '../core/signal.js'
import { ConfigService, Kind, Source } from '../gen/config.js'
import { act } from '../link/act.js'
import { send } from '../link/call.js'
import { load } from '../link/load.js'
import { here, press, stayed } from '../link/here.js'
import { live } from '../link/live.js'
import { did, partly } from '../link/outcome.js'
import { Detail } from '../link/refusal.js'
import { ask, tell } from '../link/desk.js'
import { writeValue } from './yaml.js'

/** @typedef {import('../gen/config.js').Setting} Setting */
/** @typedef {import('../gen/config.js').Section} Section */
/** @typedef {import('../gen/config.js').ListResponse} ListResponse */
/** @typedef {{ key: string, value: string, tag?: string }} Change */

/** The settings, read when they are first asked for. */
export const schema = () => (one ??= root(make))
/** @type {ReturnType<typeof make> | null} */
let one = null

/** @returns {{ source: import('../link/load.js').Source<ListResponse>, check: import('../link/load.js').Source<import('../gen/config.js').CheckResponse>, all: import('../core/signal.js').Reaction<Setting[]>,
 *   byKey: import('../core/signal.js').Reaction<Map<string, Setting>>, sections: import('../core/signal.js').Reaction<Map<string, Section>>, listed: import('../core/signal.js').Reaction<Setting[]>, byArea: import('../core/signal.js').Reaction<Map<string, Setting[]>>, mask: () => string,
 *   setting: (key: string) => Setting | undefined, merge: (settings: (Setting | null)[]) => void, broken: (s: Setting) => boolean }} */
function make() {
  /** @type {import('../core/signal.js').Signal<Map<string, Setting>>} What was read or saved since the list was. */
  const newer = signal(new Map())
  const source = load(async (call) => { const all = await call(ConfigService.List({})); newer.value = new Map(); return all }, { name: 'The settings' })
  const check = load(() => ConfigService.Check({}), { name: 'The check of the settings' })

  /** @type {import('../core/signal.js').Reaction<Setting[]>} */
  const all = computed(() => {
    const n = newer.value
    return (source.value?.settings ?? []).map((/** @type {Setting} */ s) => n.get(s.key) ?? s)
  })
  /** @type {import('../core/signal.js').Reaction<Map<string, Setting>>} */
  const byKey = computed(() => new Map(all.value.map((/** @type {Setting} */ s) => [s.key, s])))
  /** @type {import('../core/signal.js').Reaction<Map<string, Section>>} */
  const sections = computed(() => new Map((source.value?.sections ?? []).map((/** @type {Section} */ s) => [s.key, s])))
  /** @type {import('../core/signal.js').Reaction<Setting[]>} The settings a person sees: neither icebath's own nor set by the picker of another one. */
  const listed = computed(() => all.value.filter((/** @type {Setting} */ s) => !s.internal && !s.coveredBy && !s.entryOf))
  /** @type {import('../core/signal.js').Reaction<Map<string, Setting[]>>} The settings of each area, in the order of the server. */
  const byArea = computed(() => {
    /** @type {Map<string, Setting[]>} */
    const map = new Map()
    for (const s of listed.value) {
      const area = sections.value.get(s.place)?.areaOf || s.place
      const list = map.get(area)
      if (list) list.push(s)
      else map.set(area, [s])
    }
    return map
  })

  return {
    source, check, all, byKey, sections, listed, byArea,
    /** The text that stands for a secret that is set. */
    mask: () => source.value?.mask ?? '',
    /** A setting by its key, a field of a table's entry included when it was read. @param {string} key */
    setting: (key) => byKey.value.get(key),
    /** Takes settings a save or a read gave back. @param {(Setting | null)[]} settings */
    merge(settings) {
      // What was saved or read in the profile before says nothing about this one.
      if (!stayed()) return
      const good = /** @type {Setting[]} */ (settings.filter(Boolean))
      if (good.length) newer.update((m) => { const next = new Map(m); for (const s of good) next.set(s.key, s); return next })
    },
    /** Whether a person should look at it. @param {Setting} s */
    broken: (s) => s.invalid || (s.variable !== '' && s.source !== Source.ENVIRONMENT),
  }
}

/** Follows the settings a form shows, so a change made anywhere else appears in it. @param {() => Setting[]} shown */
export function followShown(shown) {
  const { merge, source } = schema()
  // The stream carries values as they are, so secrets are never asked for.
  const keys = computed(() => shown().filter((s) => !s.secret && !s.custom).map((s) => s.key), (a, b) => a.length === b.length && a.every((k, i) => k === b[i]))
  let first = true
  /** @type {Map<string, string>} */
  let held = new Map()
  const read = act('Read a changed setting', (/** @type {string} */ key) => ConfigService.Get({ key }), (a) => { merge([a.setting]); return did() })
  live(() => (source.value && keys.value.length ? ConfigService.Watch({ keys: keys.value }) : null), {
    start: () => { first = true; return 0 },
    take: (n, m) => {
      const changed = m.changes.filter((c) => held.get(c.key) !== c.json)
      for (const c of m.changes) held.set(c.key, c.json)
      if (first) { first = false; return n + 1 }
      if (changed.length > 12) source.reload()
      else (async () => { for (const c of changed) await read.run(c.key) })()
      return n + 1
    },
    name: 'Changes to the settings',
  })
}

/** What a change is called in the question the server wants answered first. @param {Change[]} changes @param {(key: string) => Setting | undefined} of */
function worded(changes, of) {
  const [{ key, value }] = changes, title = of(key)?.title ?? key
  if (value === 'true') return { title: `Turn on ${title}?`, yes: 'Turn on' }
  if (value === 'false') return { title: `Turn off ${title}?`, yes: 'Turn off' }
  if (value === 'null') return { title: `Put ${title} back to its default?`, yes: 'Put it back' }
  return { title: `Change ${title}?`, yes: 'Change it' }
}

/**
 * Asks before something is removed that cannot simply be typed again. Where the server asks before that change by itself, in words of its own, this asks
 * nothing, so nobody answers twice. It returns the press to go on with (actIn of link/here.js), or null for a no.
 * @param {string} key @param {string} value What the setting would be after it, null for its default. @param {import('../link/desk.js').Question} question
 * @returns {Promise<import('../link/here.js').Press | null>}
 */
export async function sure(key, value, question) {
  const by = press()
  const itself = await send(ConfigService.Validate({ key, value })).then((a) => a.refusal === Detail.CONSENT, () => false)
  if (by.at !== here.at) return null
  if (itself) return by
  return (await ask(question, by.since)) ? { at: by.at, since: press().since } : null
}

/**
 * Saves settings, the one way every editor saves: at once, with what the server says about it, and with an undo that puts the earlier values
 * back. The server says which change needs a yes first, and act asks for it in the server's words, for the undo as well. The outcome
 * carries the server's refusal for the editor to show at the field.
 */
export function saving() {
  const s = schema()
  const save = act('Save the setting', (/** @type {Change[]} */ changes, /** @type {{ title?: string, undo?: Change[] | null }} */ options) => ConfigService.SetAll({ values: changes.map(({ key, value, tag }) => ({ key, value, tag: tag ?? '' })), consented: false }), (a, changes, options) => {
    s.merge(a.settings)
    s.check.reload()
    const undo = options.undo
    tell({ tone: 'good', said: a.note || `Saved ${options.title ?? 'the setting'}.`, undo: undo ? () => { back.run(undo) } : undefined })
    return did()
  }, { worded: (changes) => worded(changes, s.setting) })
  const back = act('Undo the change', (/** @type {Change[]} */ changes) => ConfigService.SetAll({ values: changes.map(({ key, value, tag }) => ({ key, value, tag: tag ?? '' })), consented: false }), (a) => {
    s.merge(a.settings)
    s.check.reload()
    return did('It is as it was before.')
  }, { worded: (changes) => worded(changes, s.setting) })
  return save
}

/**
 * Removes the saved value of a setting. A value in the profile's keys file is removed there, which saving null does not do: the variable would
 * go on giving it.
 */
export function clearing() {
  const s = schema()
  const read = act('Read the setting', (/** @type {string} */ key) => ConfigService.Get({ key }), (a) => { s.merge([a.setting]); return did() })
  return act('Remove the value', (/** @type {string} */ key, /** @type {string} */ _) => ConfigService.Unset({ key }), (a, key, title) => {
    s.check.reload()
    read.run(key)
    return a.found ? did(a.note || `${title} is at its default.`) : partly(`${title} has no saved value.`, { detail: a.note || 'What it has comes from the environment of the server.' })
  }, { worded: (_, title) => ({ title: `Remove ${title}?`, yes: 'Remove' }) })
}

/** Whether saving null does not take a setting back to its default. @param {Setting} s */
export const inVariable = (s) => s.secret || s.source === Source.ENVIRONMENT

/** What puts settings back to what they are now, null when that is not possible: a secret that is replaced cannot be read back. @param {string[]} keys @returns {Change[] | null} */
export function restore(keys) {
  const { byKey } = schema()
  const all = keys.map((key) => untrack(() => byKey.value.get(key)))
  if (all.some((s) => !s || s.secret)) return null
  return all.map((s) => ({ key: /** @type {Setting} */ (s).key, value: s?.source === Source.DEFAULT || s?.source === Source.ENVIRONMENT ? 'null' : s?.value ?? 'null' }))
}

/** What puts a setting and what its picker sets beside it back to the default. @param {Setting} s @returns {Change[]} */
export const toDefault = (s) => [s.key, ...(s.picker?.beside ?? [])].map((key) => ({ key, value: 'null' }))

/** The kinds a value is typed for. @param {Setting} s */
export const typed = (s) => s.kind === Kind.NUMBER || s.kind === Kind.DURATION

/** What a typed value is saved as. A number goes as text with its unit, so the server reads 2GiB, 50% and 90s alike. @param {Setting} s @param {string} text @returns {Omit<Change, 'key'>} */
export function typedValue(s, text) {
  const t = text.trim()
  if (typed(s)) {
    if (!t) return { value: s.nullable ? 'null' : "''" }
    return { value: writeValue(t), tag: s.inputTag }
  }
  return { value: writeValue(text) }
}
