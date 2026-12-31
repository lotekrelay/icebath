// Models to choose from: what every ready provider lists, with what decides between one and another, and the server's own guards before one is used.

import { h, when } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { GuardAnswer, ProviderService } from '../gen/provider.js'
import { act } from '../link/act.js'
import { ask } from '../link/desk.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { refused } from '../link/refusal.js'
import { search } from '../ui/fields.js'
import { number, short, when as moment } from '../ui/format.js'
import { growing, intoList } from '../ui/list.js'
import { button, empty, note, outcome, show, skeleton, st } from '../ui/parts.js'
import { pickList, takeFirst } from './signin.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../gen/provider.js').Provider} Provider */
/** @typedef {import('../gen/provider.js').Model & { provider: string, providerTitle: string }} Listed */
/** @typedef {{ models: Listed[], notes: string[] }} Offered */

/** The setting of the model new conversations start on, as the client contract names it. */
export const PRIMARY = 'agent.model'
/** The setting of the models that stand in for it. */
export const FALLBACKS = 'agent.fallback_providers'

/** How settings name a model. @param {string} provider @param {string} model */
export const nameOf = (provider, model) => `${provider}:${model}`
/** @param {string} name @returns {[provider: string, model: string]} */
export const partsOf = (name) => { const i = name.indexOf(':'); return i < 0 ? ['', name] : [name.slice(0, i), name.slice(i + 1)] }

/** The providers of a profile, the window's own when it is left out. They are read again when one can answer now or no longer can. @param {string} [profile] */
export const providers = (profile = '') => load(() => ProviderService.List({ profile }), { topics: ['readiness'], every: 10_000, name: 'The providers' })

/**
 * The models of the providers given, each asked only when the server keeps no list of it.
 * @param {() => Provider[]} from @param {{ refresh?: { value: number }, profile?: string }} [options] refresh asks every provider again when it changes.
 * @returns {import('../link/load.js').Source<Offered>}
 */
export function listModels(from, { refresh, profile = '' } = {}) {
  const wanted = computed(() => from().map((p) => ({ name: p.name, title: p.displayName })), (a, b) => JSON.stringify(a) === JSON.stringify(b))
  let asked = refresh?.value ?? 0
  return /** @type {any} */ (load(async (call) => {
    const all = wanted.value, now = refresh?.value ?? 0, fresh = now !== asked
    asked = now
    /** @type {Offered} */
    const out = { models: [], notes: [] }
    const answers = await Promise.all(all.map(async (p) => {
      try {
        let got = await call(ProviderService.Models({ profile, provider: p.name, cached: !fresh, refresh: fresh }))
        if (got.fallback && !fresh) got = await call(ProviderService.Models({ profile, provider: p.name }))
        return { p, got }
      } catch (error) { const r = refused(error); if (r.stopped) throw r; return { p, why: r.message } }
    }))
    for (const { p, got, why } of answers) {
      if (!got) { out.notes.push(`${p.title}: ${why}`); continue }
      if (got.unlisted) out.notes.push(`${p.title}: ${got.unlisted}`)
      out.models.push(...got.details.map((m) => ({ ...m, provider: p.name, providerTitle: p.title })))
    }
    return out
  }, { name: 'The models' }))
}

/** A price the server gives as a decimal text. @param {string} text */
export const price = (text) => (text ? number(Number(text), { style: 'currency', currency: 'USD', maximumFractionDigits: 4 }) : '')

/** What decides between a model and another, in a few words each. @param {import('../gen/provider.js').Model} m */
export function aboutModel(m) {
  return [
    m.limitedUntil && m.limitedUntil.getTime() > Date.now() ? `at its limit until ${moment(m.limitedUntil)}` : '', m.note, m.deprecated ? 'its provider retires it' : '', m.context ? `${short(m.context)} context` : '',
    m.inputPrice && m.outputPrice ? `${price(m.inputPrice)} in, ${price(m.outputPrice)} out per million` : '', m.abilities, m.trains ? 'may train on what you send' : '',
  ].filter(Boolean).join(' · ')
}

/** Whether a model has every word of a search in it. @param {Listed} m @param {string} query */
export const fits = (m, query) => query.toLowerCase().split(/\s+/).every((w) => `${m.id} ${m.title} ${m.canonical} ${m.description} ${m.providerTitle}`.toLowerCase().includes(w))

/**
 * Asks the server's guards about a model before it is saved to a setting, and the person where a guard wants to know. ok returns the token the save
 * needs, or null when the model is not to be used.
 * @param {string} [profile]
 */
export function guards(profile = '') {
  /** @type {import('../gen/provider.js').GuardResponse | null} */
  let answer = null
  const look = act('Check the model', (/** @type {string} */ provider, /** @type {string} */ model, /** @type {string} */ setting) => ProviderService.Guard({ profile, provider, model, setting }), (a) => {
    answer = a
    return a.never ? failed(a.text, { next: 'Choose another model.' }) : did()
  })
  const allow = act('Allow the model', (/** @type {string} */ provider, /** @type {string} */ model) => ProviderService.Allow({ profile, provider, model }), () => did())
  return {
    look, allow,
    /** @param {string} provider @param {string} model @param {string} setting @returns {Promise<string | null>} */
    async ok(provider, model, setting) {
      if ((await look.run(provider, model, setting)).tone === 'bad' || !answer) return null
      const { answers, title, text, token } = answer
      if (!answers.length) return token
      if (!(await ask({ title, text, yes: 'Use it', danger: true }))) return null
      // A setting is used with nobody there to ask, so its model can only be allowed for good.
      if (!answers.includes(GuardAnswer.ONCE) && (await allow.run(provider, model)).tone === 'bad') return null
      return token
    },
  }
}

/** Makes a model the one new conversations start on. @param {() => void} [saved] @param {string} [profile] */
export function primary(saved = () => {}, profile = '') {
  const guard = guards(profile)
  const save = act('Choose the model', (/** @type {string} */ provider, /** @type {string} */ model, /** @type {string} */ token) => ProviderService.SetPrimary({ profile, provider, model, token }), (a) => did(a.said))
  return {
    guard, save,
    pending: () => guard.look.pending.value || guard.allow.pending.value || save.pending.value,
    /** @param {string} provider @param {string} model */
    async use(provider, model) {
      const token = await guard.ok(provider, model, PRIMARY)
      if (token === null || (await save.run(provider, model, token)).tone === 'bad') return false
      saved()
      return true
    },
  }
}

/**
 * Models in a list with a search.
 * @param {{ from: () => Provider[], now?: () => string, skip?: () => string[], pick: (m: Listed) => void, busy?: () => boolean, more?: Child, label?: string, profile?: string }} o now is the model in use. skip leaves some out.
 */
export function modelList({ from, now = () => '', skip = () => [], pick, busy = () => false, more, label = 'Models', profile }) {
  const again = signal(0), query = signal(''), picked = signal('')
  const source = listModels(from, { refresh: again, profile })
  /** @type {HTMLElement} */
  let el
  return h('div.modelpick', { onkeydown: takeFirst, ref: (/** @type {any} */ x) => { el = x } }, show(source, (all) => {
    const found = computed(() => all().models.filter((m) => !skip().includes(nameOf(m.provider, m.id)) && (!query.value.trim() || fits(m, query.value.trim())))
      .sort((a, b) => Number(nameOf(b.provider, b.id) === now()) - Number(nameOf(a.provider, a.id) === now()) || 0))
    const { some, end, reset } = growing(() => found.value, 80)
    effect(() => { query.value; untrack(reset) })
    const several = () => new Set(all().models.map((m) => m.provider)).size > 1
    return [
      () => all().notes.map((n) => note('warn', n)),
      () => (all().models.length > 8 ? search({ value: query, label: 'Search the models', ondown: () => intoList(el.querySelector('.ways')) }) : null),
      h('div.modelscroll', pickList({
        label, items: () => some.value, key: (m) => nameOf(m.provider, m.id), title: (m) => m.title || m.id, about: aboutModel, off: busy, group: (m) => (several() && !query.value ? m.providerTitle : ''),
        end: (m) => (busy() && picked.value === nameOf(m.provider, m.id) ? st('run', 'Working') : now() === nameOf(m.provider, m.id) ? st('on', 'in use') : several() && query.value ? m.providerTitle : null),
        pick: (m) => { picked.value = nameOf(m.provider, m.id); pick(m) },
        none: () => (untrack(() => query.value) ? h('p.help.none', 'No model has that in it.') : empty('No model to choose', 'The provider lists none. Ask it again, or connect another one.', button({ title: 'Ask again', run: () => again.update((n) => n + 1) }))),
      }), end),
      h('div.row.acts', button({ title: 'Ask the providers again', run: () => again.update((n) => n + 1) }, { kind: 'ghost', disabled: () => source.busy }), more)]
  }, { what: 'The models' }))
}

/**
 * Chooses the model new conversations start on.
 * @param {{ provider?: string, list: import('../link/load.js').Source<import('../gen/provider.js').ListResponse>, done: () => void, more?: Child, profile?: string }} o provider shows its models alone.
 */
export function choosePrimary({ provider = '', list, done, more, profile }) {
  const p = primary(done, profile)
  // A provider that was connected just now is asked for its models once the list of providers has it.
  const known = () => !provider || !!list.value?.providers.some((x) => x.name === provider)
  return [when(() => !known(), () => skeleton()), when(known, () => modelList({
    profile,
    from: () => (list.value?.providers ?? []).filter((x) => (provider ? x.name === provider : x.ready && !x.hidden)), now: () => (list.value?.primaryModel ? nameOf(list.value.primaryProvider, list.value.primaryModel) : ''),
    busy: p.pending, pick: (m) => { p.use(m.provider, m.id) }, more,
  })), outcome(p.guard.look), outcome(p.guard.allow), outcome(p.save)]
}
