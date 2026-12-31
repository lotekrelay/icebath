// Connecting a provider from nothing, and what the window shows when an action needs a sign-in or a model first.

import { choose, h } from '../core/dom.js'
import { arrive } from '../core/focus.js'
import { computed, signal, untrack } from '../core/signal.js'
import { LocalModelsService } from '../gen/plugins_llamacpp.js'
import { ProviderService } from '../gen/provider.js'
import { SignInService, State } from '../gen/signin.js'
import { act } from '../link/act.js'
import { here } from '../link/here.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { openPage } from '../shell/nav.js'
import { input, search } from '../ui/fields.js'
import { intoList } from '../ui/list.js'
import { dialog } from './sheet.js'
import { button, outcome, show, st } from '../ui/parts.js'
import { choosePrimary, providers } from './pick.js'
import { pickList, signInMark, signInPanel, takeFirst, welcome, whose } from './signin.js'

/** @typedef {import('../gen/provider.js').Spec} Spec */
/** @typedef {import('../gen/plugins_llamacpp.js').Other} Other */
/** @typedef {{ key: string, title: string, about: string, group: string, end: string, words: string, spec?: Spec, at?: Other, run?: () => void }} Offer */

/** The setting of a sign-in that gives the address of the server a provider is added for (Spec.needs_address). */
const ADDRESS = 'base_url'

/**
 * Everything that can be connected, then connecting it.
 * @param {{ done: (provider: string) => void, spec?: string, back?: () => void, local?: () => void, profile?: string }} o spec starts with one kind of provider. local offers a model on the server's computer.
 */
export function connectPanel({ done, spec: first = '', back, local, profile: asked }) {
  const profile = asked || here.profile.peek()
  const specs = load(() => ProviderService.Specs({ profile }), { name: 'The kinds of provider' })
  // Other model servers of the computer are a help and no more, so a search for them that fails stops nothing.
  const found = load(async (call) => { try { return (await call(LocalModelsService.Servers({ profile }))).servers } catch { return /** @type {Other[]} */ ([]) } }, { name: 'The model servers that run' })
  const chosen = signal(first), query = signal('')
  const add = adding(done, profile)
  /** @type {HTMLElement} */
  let el
  const come = () => arrive(() => el)
  const all = computed(() => {
    /** @type {Offer[]} */
    const out = []
    for (const o of found.value ?? []) if (!o.provider) out.push({ key: `at ${o.address}`, title: o.title || o.kind, about: [o.address, o.models.slice(0, 3).join(', ')].filter(Boolean).join(', serves '), group: 'Running on the server\'s computer', end: o.keyed ? 'needs a key' : '', words: 'local', at: o })
    if (local) out.push({ key: 'local', title: 'A model on this computer', about: 'Runs on the server\'s computer. It needs no account, and nothing you write leaves it.', group: out[0]?.group ?? 'Without an account', end: '', words: 'local llama download', run: local })
    for (const s of specs.value?.specs ?? []) if (s.usable) out.push({ key: s.name, title: s.displayName, about: s.description, group: s.groupTitle, end: s.detectedSource ? `found in ${s.detectedSource}` : s.providers.length ? 'added' : '', words: [s.name, ...s.aliases].join(' '), spec: s })
    return out
  })
  const matching = () => {
    const words = query.value.trim().toLowerCase().split(/\s+/).filter(Boolean)
    if (!words.length) return all.value
    const has = (/** @type {string} */ text) => words.every((w) => text.toLowerCase().includes(w))
    return [...all.value.filter((o) => has(o.title)), ...all.value.filter((o) => !has(o.title) && has(`${o.title} ${o.about} ${o.words}`))]
  }
  come()
  return h('div.connecting', { onkeydown: takeFirst, ref: (/** @type {any} */ x) => { el = x } }, show(specs, () => choose(() => chosen.value, (name) => {
    const spec = all.peek().find((o) => o.spec?.name === name)?.spec
    if (spec) return kind(spec, profile, done, first && !back ? undefined : () => { if (first) back?.(); else { chosen.value = ''; come() } })
    return [
      search({ value: query, label: 'Search what can be connected', focus: true, ondown: () => intoList(el.querySelector('.ways')) }), outcome(add),
      h('div.modelscroll', pickList({
        label: 'What to connect', items: matching, key: (o) => o.key, title: (o) => o.title, about: (o) => o.about, group: (o) => (query.value.trim() ? '' : o.group), end: (o) => (add.pending.value && add.args.value?.[2] === o.at?.address && add.args.value?.[0] === (o.at?.spec ?? o.spec?.name) ? st('run', 'Adding') : o.end), off: () => add.pending.value,
        pick: (o) => {
          if (o.run) return o.run()
          if (o.at && !o.at.keyed) return void add.run(o.at.spec, o.at.title, o.at.address)
          if (o.spec?.skipsCredentials && !o.spec.needsAddress) return void add.run(o.spec.name, '', '')
          chosen.value = o.spec?.name ?? o.at?.spec ?? ''
          come()
        },
        none: () => h('p.help.none', 'Nothing that can be connected has that in it.'),
      })),
      back ? h('div.row.acts', button({ title: 'Back', run: back }, { kind: 'ghost' })) : null]
  }), { what: 'What can be connected' }))
}

/** @param {(provider: string) => void} done @param {string} profile */
const adding = (done, profile) => act('Add the provider', (/** @type {string} */ spec, /** @type {string} */ title, /** @type {string} */ baseUrl) => ProviderService.Add({ profile, spec, title, baseUrl }), (a) => { done(a.provider?.name ?? ''); return did() })

/** One kind of provider: the address of its server where it has none of its own, then its sign-in. @param {Spec} spec @param {string} profile @param {(provider: string) => void} done @param {(() => void) | undefined} back */
function kind(spec, profile, done, back) {
  const typed = signal(''), address = signal('')
  const add = adding(done, profile)
  /** @type {HTMLElement} */
  let el
  const to = (/** @type {string} */ at) => { address.value = at; arrive(() => el) }
  return h('div.kind', { ref: (/** @type {any} */ x) => { el = x } }, h('div', h('h3', spec.displayName), spec.description ? h('p.help', spec.description) : null,
    spec.signupUrl ? h('p.help', h('a', { href: spec.signupUrl, target: '_blank', rel: 'noopener noreferrer' }, 'Where to get a key')) : null),
  choose(() => spec.needsAddress && !address.value, (asks) => (asks
    ? h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (typed.peek().trim()) to(typed.peek().trim()) } },
      input({ label: 'Server address', value: typed, focus: true, type: 'url', placeholder: 'http://127.0.0.1:8080/v1', help: 'Where its API answers, as the server\'s computer reaches it.' }),
      h('div.row.acts', button({ title: 'Go on', run: () => {} }, { kind: 'go', type: 'submit', disabled: () => !typed.value.trim() }), back ? button({ title: 'Back', run: back }, { kind: 'ghost' }) : null))
    : [outcome(add), signInPanel({
      subject: { kind: 'provider_kind', name: spec.name }, profile, told: true, settings: address.peek() ? { [ADDRESS]: address.peek() } : undefined, back: spec.needsAddress ? () => to('') : back,
      instead: spec.skipsCredentials ? [{ title: 'Connect without a key', about: 'For a server that asks for none', run: () => { add.run(spec.name, '', address.peek()) } }] : [],
      done: (s) => { welcome(s, profile, spec.displayName); done(s.signIn.subject?.name ?? '') },
    })])))
}

/** Opens the sheet that connects a provider. done gets its name. @param {{ spec?: string, done: (provider: string) => void }} o */
export function connectProvider({ spec, done }) {
  dialog('Connect a provider', (close) => h('div.confirm', connectPanel({ spec, back: spec ? close : undefined, local: spec ? undefined : () => { close(); openPage('local-models', '', { tab: 'get' }) }, done: (name) => { close(); done(name) } })), { wide: true })
}

/**
 * The profile a need is about: the one its subject names, else the one the action's own request names, such as that of a conversation in another
 * profile. Empty is the window's.
 * @param {import('../link/desk.js').Wanted} wanted @returns {string}
 */
const profileOf = (wanted) => wanted.subject?.profile || wanted.subject?.call?.request.profile || ''

/**
 * What the window shows when an action needs a model: connecting a provider when none is ready, then choosing a model. The action runs again once
 * the server has one. A message that was sent is still in its field until then.
 * @param {import('../link/desk.js').Wanted} wanted
 */
export function needModel(wanted) {
  const profile = profileOf(wanted)
  const list = providers(profile)
  const part = signal(/** @type {'' | 'connect' | 'choose'} */ (''))
  const provider = signal('')
  // The page of local models is about the window's own profile.
  const own = !profile || profile === here.profile.peek()
  /** @type {HTMLElement} */
  let el
  const to = (/** @type {'connect' | 'choose'} */ next) => { part.value = next; arrive(() => el) }
  const ready = () => (list.value?.providers ?? []).some((p) => p.ready && !p.hidden)
  // Decided once: a provider that gets ready meanwhile does not take away what the person is at.
  const start = computed(() => (list.value ? (untrack(ready) ? 'choose' : 'connect') : ''), (a, b) => a === b || !!a)
  arrive(() => el)
  return h('div.needing', { data: { place: 'models' }, ref: (/** @type {any} */ x) => { el = x } }, whose(profile), show(list, () => choose(() => part.value || start.value, (now) => (now === 'choose'
    ? choosePrimary({ profile, provider: provider.peek(), list, done: () => wanted.done(true), more: [button({ title: 'Connect something else', run: () => { provider.value = ''; to('connect') } }, { kind: 'ghost' })] })
    : connectPanel({ profile, back: untrack(ready) ? () => to('choose') : undefined, local: own ? () => { wanted.done(false); openPage('local-models', '', { tab: 'get' }) } : undefined, done: (name) => { provider.value = name; list.reload(); to('choose') } }))), { what: 'The providers' }))
}

/** Opens the way to a model that answers first: connecting a provider when none is ready, then choosing. done runs once the server has it. @param {() => void} [done] */
export function chooseModel(done = () => {}) {
  dialog('The model that answers first', (close) => h('div.confirm', h('p.help', 'New conversations start on it. A single conversation can still use another one.'),
    needModel({ need: 'model', said: '', done: (settled) => { close(); if (settled) done() } })), { wide: true })
}

/**
 * What the window shows when an action needs a sign-in. The subject of the need is the one to sign in to when the action named it. Otherwise it is
 * chosen from those whose sign-in is missing or no longer works.
 * @param {import('../link/desk.js').Wanted} wanted
 */
export function needSignIn(wanted) {
  const profile = profileOf(wanted)
  const settled = () => wanted.done(true)
  const { kind: named, name } = wanted.subject ?? {}
  if (typeof named === 'string' && typeof name === 'string') return signInPanel({ subject: wanted.subject, profile, back: () => wanted.done(false), done: settled })
  const list = load(() => SignInService.List({ profile }), { name: 'What can be signed in to' })
  const chosen = signal(/** @type {import('../gen/signin.js').SignIn | null} */ (null)), other = signal(false)
  /** @type {HTMLElement} */
  let el
  const come = () => arrive(() => el)
  /** Those that worked before come first. A kind of provider is something to add, not something that lacks a sign-in. */
  const missing = computed(() => {
    const order = [State.REVOKED, State.CHANGED, State.SIGNED_OUT]
    return (list.value?.signIns ?? []).filter((s) => s.subject?.kind !== 'provider_kind' && order.includes(/** @type {any} */ (s.state)) && (s.state !== State.SIGNED_OUT || s.subject?.kind === 'provider'))
      .sort((a, b) => order.indexOf(/** @type {any} */ (a.state)) - order.indexOf(/** @type {any} */ (b.state)))
  })
  come()
  return h('div.needing', { data: { place: 'models' }, ref: (/** @type {any} */ x) => { el = x } }, whose(profile), show(list, () => choose(() => (other.value || !missing.value.length ? 'connect' : chosen.value ? chosen.value : 'list'), (now) => {
    if (now === 'connect') return connectPanel({ profile, back: untrack(() => missing.value.length) ? () => { other.value = false; come() } : undefined, done: settled })
    if (now !== 'list') { const s = /** @type {import('../gen/signin.js').SignIn} */ (now); return [h('h3', s.title), signInPanel({ subject: /** @type {any} */ (s.subject), profile, told: true, back: () => { chosen.value = null; come() }, done: settled })] }
    return [pickList({ label: 'What needs a sign-in', items: () => missing.value, key: (s) => `${s.subject?.kind} ${s.subject?.name}`, title: (s) => s.title, about: (s) => s.detail || s.about, end: (s) => { const { mark, word } = signInMark(s); return st(mark, word) }, pick: (s) => { chosen.value = s; come() } }),
      h('div.row.acts', button({ title: 'Connect another provider', run: () => { other.value = true; come() } }, { kind: 'ghost' }))]
  }), { what: 'What can be signed in to' }))
}

