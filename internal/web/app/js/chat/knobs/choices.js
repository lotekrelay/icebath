// What can be chosen for a control, in the server's words and order, and how far a choice goes.

import { ProviderGroup, ProviderService } from '../../gen/provider.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { ConfigService } from '../../gen/config.js'
import { ProjectService } from '../../gen/plugins_projects.js'
import { load } from '../../link/load.js'
import { refused } from '../../link/refusal.js'
import { money, short, when } from '../../ui/format.js'
import { widens } from './change.js'
import { described, editChoices, titled, valueOf } from './facts.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('./facts.js').Facts} Facts */
/** @typedef {import('./facts.js').Knob} Knob */
/** @typedef {import('./change.js').Pick} Pick */
/** @typedef {import('./change.js').Reach} Reach */
/**
 * @typedef {object} Choice
 * @property {string} group
 * @property {string} title
 * @property {string} about
 * @property {string} end Facts such as a price.
 * @property {string} words More words it is found by.
 * @property {string} off Why it cannot be chosen, empty when it can.
 * @property {boolean} [warn] The about says what is wrong with it.
 * @property {Pick} pick
 */
/** @typedef {{ choices: Choice[], troubles: string[], closed: number, here?: string }} Shelf What was read. closed counts the providers that are not connected. */

/** The account that stands for taking the accounts in turn, as SetAccountRequest names it. */
const ROTATION = '@rotate'

/** @param {Partial<Choice> & { title: string, pick: Pick }} c @returns {Choice} */
const choice = (c) => ({ group: '', about: '', end: '', words: '', off: '', ...c })
/** @param {Choice} c */
export const keyOf = (c) => (c.pick.clear ? 'default' : `${c.group}\n${c.pick.provider ?? ''}\n${c.pick.value}`)
/** Whether a choice has every word. @param {Choice} c @param {string[]} words */
export const holds = (c, words) => { const text = [c.title, c.about, c.group, c.end, c.words].join(' ').toLowerCase(); return words.every((w) => text.includes(w)) }

/** How far a choice of a control may go, with the value that holds there. @param {Chat} chat @param {Facts} f @param {Knob} k @returns {{ value: Reach, title: string, now: string }[]} */
export function reaches(chat, f, k) {
  const c = chat.knobs.value, now = f.now(k)
  const here = { value: /** @type {Reach} */ ('here'), title: 'This conversation', now }
  switch (k) {
    case 'model': return [here, { value: 'once', title: 'The next reply', now: c?.modelOnce ?? '' }, { value: 'global', title: 'New ones too', now }]
    case 'effort': return [here, ...(c?.model ? [{ value: /** @type {Reach} */ ('always'), title: 'This model always', now: c.modelEffort }] : []), { value: 'profile', title: 'New ones', now: valueOf(f.setting(k)) }]
    case 'speed': return [here, { value: 'global', title: 'New ones too', now }]
    case 'mixture': case 'busy': case 'edits': return [here, { value: 'profile', title: 'New ones', now: valueOf(f.setting(k)) }]
  }
  return [here]
}

/** The choices that come with a setting. @param {Chat} chat @param {Facts} f @param {Knob} k @param {Reach} to @returns {Choice[]} */
export function offered(chat, f, k, to) {
  const s = f.setting(k)
  /** @param {string} value @param {Partial<Choice>} [more] @param {string} [ask] */
  const one = (value, more, ask) => {
    const o = s?.options.find((x) => x.value === value)
    return choice({ title: titled(s, value), about: o?.description ?? '', end: o?.badge ?? '', off: o?.unavailable ? 'It cannot be chosen now.' : '', pick: { knob: k, value, reach: to, ask }, ...more })
  }
  const all = () => (s?.options ?? []).map((o) => one(o.value))
  switch (k) {
    case 'effort': return to === 'profile' ? all() : (chat.knobs.value?.efforts ?? []).map((v) => one(v))
    case 'mixture': return [one('', { title: 'None', about: 'The model of the conversation answers alone.' }), ...all().filter((c) => c.pick.value)]
    case 'edits': {
      const strict = editChoices(s), held = reaches(chat, f, k).find((r) => r.value === to)?.now ?? ''
      return (s?.options ?? []).filter((o) => to === 'profile' || strict.includes(o.value)).map((o) => one(o.value, {}, !strict.includes(o.value) || widens(held, o.value, strict) ? `${o.title}: ${o.description}` : ''))
    }
    case 'approvals': {
      const { sessionChoices = [], effectiveMode = '' } = f.rules.value ?? {}
      const strict = sessionChoices.map((o) => o.value).filter(Boolean)
      return sessionChoices.map((o) => {
        const next = o.value || valueOf(s), about = o.value ? o.about : `${o.about.replace(/\.$/, '')}, which is ${titled(s, next)}.`
        return one(o.value, { title: o.title, about }, widens(effectiveMode, next, strict) ? `${o.title}: ${about}` : '')
      })
    }
  }
  return all()
}

/** The choice that takes the conversation's own value back, null when it has none. @param {Chat} chat @param {Facts} f @param {Knob} k @param {Reach} [to] @returns {Choice | null} */
export function back(chat, f, k, to = 'here') {
  const c = chat.knobs.value, s = f.setting(k)
  const of = (/** @type {string} */ about, /** @type {Partial<Pick>} */ more = {}) => choice({ title: 'Use the default', about, pick: { knob: k, value: '', clear: true, reach: 'here', ...more } })
  // The server lists it among their choices.
  if (k === 'approvals' || k === 'personality' || k === 'project') return null
  if (to === 'always') return c?.modelEffort ? of(`Forget the effort kept for ${c.model}.`, { reach: 'always' }) : null
  if (to !== 'here' || !(f.chosen(k) || (k === 'model' && c?.modelOnce))) return null
  if (k === 'account' || k === 'limit') return of(`Let ${c?.providerTitle || 'the provider'} choose the account and what happens at its limit.`, { provider: c?.provider ?? '' })
  if (k === 'edits') {
    const strict = editChoices(s), next = valueOf(s)
    return of('Take back what was chosen for this conversation.', { ask: !strict.includes(next) || widens(f.now(k), next, strict) ? `${titled(s, next)}: ${described(s, next)}` : '' })
  }
  return of('Take back what was chosen for this conversation.')
}

/** @param {string} price */
const priced = (price) => (Number.isFinite(Number(price)) ? money(Number(price)) : price)

/** A model as a row. @param {import('../../gen/provider.js').Model | undefined} m @returns {Partial<Choice>} */
function modelRow(m) {
  if (!m) return {}
  const note = m.note.toLowerCase()
  return {
    about: [m.title !== m.id && m.title, m.note, m.deprecated && !note.includes('deprecated') && 'deprecated', m.trains && !note.includes('train') && 'may train on what you send', m.limitedUntil && `at its limit until ${when(m.limitedUntil)}`, m.abilities].filter(Boolean).join(', '),
    end: [m.inputPrice && m.outputPrice && `${priced(m.inputPrice)} / ${priced(m.outputPrice)}`, m.context > 0 && short(m.context)].filter(Boolean).join('  '),
    words: `${m.description} ${m.canonical}`, warn: !!m.limitedUntil || m.deprecated,
  }
}

/**
 * Every model of the connected providers, the provider in use first, after the shortcuts of the profile.
 * @param {Chat} chat @param {() => boolean} anew Whether the providers ask their services for new lists.
 */
export const models = (chat, anew) => load(async (call) => {
  const { profile } = chat, refresh = anew(), using = chat.knobs.value?.provider ?? ''
  const [listed, named] = await Promise.all([call(ProviderService.List({ profile })), call(AgentService.Aliases({ profile }))])
  /** @type {Shelf} */
  const shelf = { choices: [], troubles: [], closed: 0 }
  for (const a of named.aliases) {
    const about = a.baseUrl ? `${a.model} at ${a.baseUrl}` : a.provider ? `${a.model} on ${a.provider}` : a.model
    // The server finds the address and the key of a shortcut with an address of its own by the name of the shortcut.
    shelf.choices.push(choice({ group: 'Shortcuts', title: a.name, about, pick: a.baseUrl ? { knob: 'model', value: a.name } : { knob: 'model', provider: a.provider || using, value: a.model } }))
  }
  const open = listed.providers.filter((p) => {
    if (p.ready && !p.disabled) return !p.hidden
    if (p.group === ProviderGroup.NOT_CONNECTED) shelf.closed++
    else if (!p.disabled && p.why) shelf.troubles.push(`${p.displayName}: ${p.why}`)
    return false
  }).sort((a, b) => Number(b.name === using) - Number(a.name === using))
  const answers = await Promise.all(open.map((p) => call(ProviderService.Models({ provider: p.name, profile, refresh, cached: !refresh })).catch((/** @type {unknown} */ error) => refused(error))))
  open.forEach((p, i) => {
    const got = answers[i]
    if (got instanceof Error) { shelf.troubles.push(`The models of ${p.displayName} could not be listed. ${got.message}`); return }
    if (got.unlisted) shelf.troubles.push(`${p.displayName}: ${got.unlisted}`)
    const details = new Map(got.details.map((m) => [m.id, m]))
    for (const id of new Set(got.models)) shelf.choices.push(choice({ group: p.displayName, title: id, ...modelRow(details.get(id)), pick: { knob: 'model', provider: p.name, value: id } }))
  })
  return shelf
}, { name: 'The models' })

/** The accounts of the provider in use with the way to take them in turn, or what can happen at the limit. @param {Chat} chat @param {Knob} k */
export const accounts = (chat, k) => load(async (call) => {
  const { profile } = chat, provider = chat.knobs.value?.provider ?? ''
  const { setting } = await call(ConfigService.Get({ key: `providers.${provider}.${k === 'limit' ? 'on_exhausted' : 'account'}`, profile }))
  /** @type {Shelf} */
  const shelf = { choices: (setting?.options ?? []).filter((o) => k === 'limit' || o.value === ROTATION).map((o) => choice({ title: o.title, about: o.description, pick: { knob: k, provider, value: o.value } })), troubles: [], closed: 0 }
  if (k === 'limit') return shelf
  const { providers } = await call(ProviderService.List({ profile }))
  for (const a of providers.find((p) => p.name === provider)?.accounts ?? []) {
    shelf.choices.push(choice({ title: a.title, about: a.trouble || a.state, warn: !!a.trouble, end: a.identity, words: a.standing, pick: { knob: k, provider, value: a.name } }))
  }
  return shelf
}, { name: 'The accounts' })

/** The projects a conversation can go into. @param {Chat} chat */
export const projects = (chat) => load(async (call) => {
  const got = await call(ProjectService.List({ profile: chat.profile, session: chat.id }))
  /** @type {Shelf} */
  const shelf = { choices: got.projects.map((p) => choice({ title: p.name, about: p.description || p.folders[0]?.path || '', words: p.slug, pick: { knob: 'project', value: p.id } })), troubles: [], closed: 0, here: got.here }
  return shelf
}, { name: 'The projects' })
