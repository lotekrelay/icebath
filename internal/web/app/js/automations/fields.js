// The fields the forms of Automations share: where a result goes, a conversation, several of what the server lists, a model, and a schedule.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { CronService } from '../gen/plugins_cron.js'
import { SkillsService } from '../gen/plugins_skills.js'
import { RunnerService } from '../gen/runner.js'
import { SessionService } from '../gen/sessions.js'
import { ToolService } from '../gen/tools.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { parseValue } from '../settingsform/yaml.js'
import { choices, field, input, select } from '../ui/fields.js'
import { ago } from '../ui/format.js'
import { button, iconButton, note, show } from '../ui/parts.js'
import { runTime } from './parts.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @template T @typedef {import('../core/signal.js').Signal<T>} Signal */

/** What a select holds for an address no option names, which no address can be. */
const TYPED = '\u0000'

/**
 * Asks the server what is wrong with one part of a form, for a save it refused: a refusal says what is wrong and not which field it is about, so the
 * field whose own check says the same sentence is the one.
 * @param {string} name @param {() => import('../link/schema.js').Unary<any, any>} describe @returns {() => Promise<string>}
 */
function asking(name, describe) {
  const ask = act(name, describe, (a) => (a.problem ? failed(a.problem) : did()))
  // The form shows what it says.
  effect(() => { ask.outcome.value })
  return async () => { const o = await ask.run(); return o.tone === 'bad' ? o.said : '' }
}

/**
 * Puts the refusal of a form on the field it is about.
 * @param {import('../link/act.js').Action<any, any>} action @param {Record<string, () => Promise<string>>} checks The check of each field by its name.
 */
export async function place(action, checks) {
  const refused = action.outcome.peek()
  if (refused?.tone !== 'bad' || refused.field) return
  for (const [name, check] of Object.entries(checks)) {
    if ((await check()) !== refused.said) continue
    if (action.outcome.peek() === refused) action.outcome.value = { ...refused, field: name }
    return
  }
}

/**
 * Where results go: one place or several, each picked from what the server offers, with the rest of its address where the place takes one. The
 * server reads and checks what is chosen while the person works on it.
 * @param {{ label: string, value: Signal<string>, help?: Child, unset?: string, without?: string[], events?: boolean, error?: () => string }} o value is the addresses with a comma
 *   between them, as the server keeps them. unset names what an empty value means, for a field that may be empty. without are addresses the server
 *   takes nowhere in this feature. events says that an address may name fields of an event in braces.
 * @returns {{ view: Child, problem: () => string, check: () => Promise<string> }}
 */
export function destinations({ label, value, help, unset, without = [], events, error = () => '' }) {
  const offered = load(() => ConfigService.Options({ picks: 'deliver' }), { name: 'The places results can go to' })
  const targets = load(() => RunnerService.Targets({}), { name: 'What the places take' })
  const first = load(() => RunnerService.Check({ addresses: untrack(() => value.value) }), { name: 'The places chosen now' })
  /** @typedef {{ id: number, pick: string, rest: string }} Row */
  const rows = signal(/** @type {Row[]} */ ([]))
  let last = 0
  const options = computed(() => (offered.value?.options ?? []).filter((o) => !without.includes(o.value)))
  /** The address of a row: a place whose value ends in a colon is completed by the person. @param {Row} r */
  const address = (r) => (r.pick === TYPED ? r.rest.trim() : r.pick.endsWith(':') ? r.pick + r.rest.trim() : r.pick)
  const row = (/** @type {string} */ pick, rest = '') => ({ id: ++last, pick, rest })
  // The rows are made once, from how the server reads what is saved, as soon as it said both.
  effect(() => {
    if (!offered.value || !first.value || untrack(() => rows.value.length)) return
    untrack(() => {
      const known = (/** @type {string} */ v) => options.peek().some((o) => o.value === v)
      const now = first.value?.addresses.map((a) => (known(a.address) ? row(a.address) : known(`${a.kind}:`) ? row(`${a.kind}:`, a.rest) : row(TYPED, a.address))) ?? []
      rows.value = now.length ? now : [row(unset !== undefined ? '' : options.peek().find((o) => !o.unavailable)?.value ?? '')]
    })
  })
  const write = () => { value.value = rows.peek().map(address).filter(Boolean).join(', ') }
  const change = (/** @type {number} */ id, /** @type {Partial<Row>} */ to) => { rows.update((all) => all.map((r) => (r.id === id ? { ...r, ...to } : r))); write() }
  const resting = settled(() => value.value, 300)
  // A field of an event is filled in once the event came, so such an address is checked by the feature when it is saved.
  const checked = load(() => (resting.value && !(events && resting.value.includes('{')) ? RunnerService.Check({ addresses: resting.value }) : null), { name: 'The check of the places' })
  const problem = () => (checked.value && resting.value === value.value ? checked.value.problem : '')
  const unfinished = () => rows.value.some((r) => r.pick.endsWith(':') && !r.rest.trim())
  const said = () => error() || (unfinished() ? '' : problem())
  const restOf = (/** @type {Row} */ r) => targets.value?.targets.find((t) => `${t.kind}:` === r.pick)?.rest ?? ''
  const view = h('div.f.places-field', h('div.flabel', label),
    show(offered, () => h('div.stackish', each(() => rows.value, (r) => r.id, (r) => {
      const id = r.peek().id
      const pick = { get value() { return r.value.pick }, set value(v) { change(id, { pick: v, rest: '' }) } }
      const rest = { get value() { return r.value.rest }, set value(v) { change(id, { rest: v }) } }
      return h('div.placerow', choices({
        label, value: pick, options: () => [...(unset !== undefined ? [{ value: '', title: unset }] : []), ...options.value.map((o) => ({ value: o.value, title: o.title, group: o.group, badge: o.badge, off: o.unavailable })), ...(offered.value?.allowCustom ? [{ value: TYPED, title: 'An address I type' }] : [])],
      }), when(() => r.value.pick === TYPED || r.value.pick.endsWith(':'), () => h('input.in', {
        type: 'text', value: rest, 'aria-label': () => `${label}: ${restOf(r.value) || 'the address'}`, placeholder: () => restOf(r.value) || 'kind:rest', autocomplete: 'off', spellcheck: false, class: () => (said() ? 'bad' : ''),
        oninput: (/** @type {any} */ e) => { rest.value = e.target.value },
      })), when(() => rows.value.length > 1, () => iconButton('close', 'Remove this place', () => { rows.update((all) => all.filter((x) => x.id !== id)); write() })),
      () => { const about = options.value.find((o) => o.value === r.value.pick)?.description; return about ? h('p.help', about) : null })
    }), h('div', button({ title: 'Add another place', run: () => { rows.update((all) => [...all, row(options.peek().find((o) => o.value.endsWith(':'))?.value ?? TYPED)]) } }, { kind: 'ghost', small: true })))),
    h('div', { 'aria-live': 'polite' }, () => (said() ? h('p.e', said()) : null)), help ? h('p.help', help) : null)
  return {
    view, problem: said,
    /** What is wrong with the addresses as they stand now, asked of the server. */
    check: asking('Check the places', () => RunnerService.Check({ addresses: events && value.peek().includes('{') ? '' : value.peek() })),
  }
}

/** The conversations of the profile, the last used first, with a search in all of them.
 * @param {{ label: string, value: Signal<string>, help?: Child, error?: () => string, fresh?: string, focus?: boolean }} o fresh names the choice of a new one, whose value is empty. */
export function conversation({ label, value, help, error, fresh, focus }) {
  const query = signal('')
  const asked = settled(() => query.value.trim(), 200)
  const list = load(() => SessionService.List({ filter: { limit: 100, search: asked.value ?? '' } }), { name: 'The conversations' })
  const options = () => {
    const all = (list.value?.sessions ?? []).map((s) => ({ value: s.id, title: `${s.title || s.preview || s.id}, ${ago(s.updated)}` }))
    if (value.value && !all.some((o) => o.value === value.value)) all.unshift({ value: value.value, title: value.value })
    return [...(fresh ? [{ value: '', title: fresh }] : all.length ? [{ value: '', title: 'Choose one', off: true }] : [{ value: '', title: 'There is no conversation yet', off: true }]), ...all]
  }
  return h('div.stackish', select({ label, value, options, help, error, focus }),
    when(() => (list.value?.more ?? false) || query.value !== '', () => input({ label: 'Find a conversation', value: query, placeholder: 'Words from its title or its first message' })),
    () => (list.state === 'broken' ? h('p.e', list.error?.message ?? '') : null))
}

/**
 * Several of what the server lists, each switched on and off.
 * @param {{ label: string, value: Signal<string[]>, source: import('../link/load.js').Source<any>, options: () => { value: string, title: string, about?: string }[], help?: Child, none?: string }} o
 */
export function several({ label, value, source, options, help, none = 'There is nothing to choose from.' }) {
  const query = signal('')
  // What was chosen and is on no list any more stays, so it can be taken out.
  const all = computed(() => { const listed = options(); return [...value.value.filter((v) => !listed.some((o) => o.value === v)).map((v) => ({ value: v, title: v, about: 'It is not on the list any more.' })), ...listed] })
  const found = () => { const q = query.value.trim().toLowerCase(); return q ? all.value.filter((o) => `${o.title} ${o.value} ${o.about ?? ''}`.toLowerCase().includes(q)) : all.value }
  const on = (/** @type {string} */ v) => value.value.includes(v)
  return h('div.f', h('div.flabel', label, () => (value.value.length ? h('span.muted', ` ${value.value.length} chosen`) : null)),
    show(source, () => h('div.several', when(() => all.value.length > 10, () => h('input.in', { type: 'text', value: query, 'aria-label': `Search in ${label}`, placeholder: 'Search', autocomplete: 'off', spellcheck: false, oninput: (/** @type {any} */ e) => { query.value = e.target.value }, onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Enter') e.preventDefault() } })),
      h('div.opts.many', { role: 'group', 'aria-label': label, 'data-rows': '' }, each(found, (o) => o.value, (o) => h('button', {
        type: 'button', role: 'checkbox', 'data-row': '', tabindex: -1, 'aria-checked': () => String(on(o.value.value)), onclick: () => { const v = o.peek().value; value.update((now) => (now.includes(v) ? now.filter((x) => x !== v) : [...now, v])) },
      }, h('span.clip', () => o.value.title), h('span.help.clip', () => o.value.about)), () => h('p.help.none', () => (query.value ? `Nothing on the list has “${query.value}” in it.` : none))))), { what: label }),
    help ? h('p.help', help) : null)
}

/** The skills of the profile. @param {{ label?: string, value: Signal<string[]>, help?: Child }} o */
export function skills({ label = 'Skills', value, help }) {
  const source = load(() => SkillsService.List({}), { name: 'The skills', topics: ['skills'] })
  return several({ label, value, source, help, options: () => (source.value?.skills ?? []).map((s) => ({ value: s.name, title: s.name, about: s.description })), none: 'This profile has no skills.' })
}

/** The toolsets of the profile. @param {{ label?: string, value: Signal<string[]>, help?: Child }} o */
export function toolsets({ label = 'Toolsets', value, help }) {
  const source = load(() => ToolService.List({}), { name: 'The toolsets' })
  return several({ label, value, source, help, options: () => (source.value?.sets ?? []).map((s) => ({ value: s.name, title: s.title || s.name, about: s.about })) })
}

/** The choices of a setting or of a kind of picker, as the options of a select. @param {{ key?: string, picks?: string }} of @param {string} name */
export function choicesOf(of, name) {
  const source = load(() => ConfigService.Options(of), { name })
  return { source, options: () => (source.value?.options ?? []).map((o) => ({ value: o.value, title: o.title || o.value, about: o.description, group: o.group, badge: o.badge, off: o.unavailable })) }
}

/**
 * A provider with one of its models. The server lists both, and an empty model follows what the feature uses by itself.
 * @param {{ label?: string, provider: Signal<string>, model: Signal<string>, unset: string, help?: Child }} o
 */
export function modelField({ label = 'Model', provider, model, unset, help }) {
  const query = signal('')
  const asked = settled(() => query.value.trim(), 200)
  const source = load(() => ConfigService.Options({ key: MODEL, query: asked.value ?? '' }), { name: 'The models' })
  const setting = load(() => ConfigService.Get({ key: MODEL }), { name: 'What a choice of a model sets' })
  const problem = signal('')
  const join = (/** @type {string} */ p, /** @type {string} */ m) => (m ? `${p} ${m}` : '')
  const listed = computed(() => (setting.value ? source.value?.options ?? [] : []).filter((o) => o.value).map((o) => ({ o, ...chosenModel(o, setting.value?.setting?.picker?.beside ?? []) })))
  const at = {
    get value() { return join(provider.value, model.value) },
    set value(v) { const x = listed.peek().find((l) => join(l.provider, l.model) === v); problem.value = x?.problem ?? ''; if (x?.problem) return; provider.value = x?.provider ?? ''; model.value = x?.model ?? '' },
  }
  return h('div.stackish', select({ label, help, value: at, error: () => problem.value || (setting.state === 'broken' ? setting.error?.message ?? '' : ''), options: () => {
    const all = listed.value.map((l) => ({ value: join(l.provider, l.model), title: l.o.title || l.model, group: l.o.group || l.provider, badge: l.o.badge, off: l.o.unavailable }))
    return [{ value: '', title: unset }, ...(at.value && !all.some((o) => o.value === at.value) ? [{ value: at.value, title: `${model.value} (${provider.value})` }] : []), ...all]
  } }), when(() => listed.value.length > 30 || query.value !== '', () => input({ label: 'Find a model', value: query })), () => (source.state === 'broken' ? h('p.e', source.error?.message ?? '') : null))
}
/** The setting whose picker lists the models, with what a choice of it sets beside it. */
const MODEL = 'cron.model'

/**
 * What a choice of a model means: the model, and the provider it belongs to. The server declares which keys a choice sets (Picker.beside) and names each
 * with its value in the choice (Option.sets). They are read key for key: a choice that leaves a declared one out is not taken, and this says why.
 * @param {import('../gen/config.js').Option} option @param {string[]} beside @returns {{ model: string, provider: string, problem: string }}
 */
export function chosenModel(option, beside) {
  const missing = beside.filter((key) => !(key in option.sets))
  if (!beside.length || missing.length) return { model: option.value, provider: '', problem: `The server does not say which provider ${option.title || option.value} belongs to${missing.length ? `: ${missing.join(', ')} is not in its answer` : ''}. Nothing was chosen.` }
  return { model: option.value, provider: String(parseValue(option.sets[beside[0]]) ?? ''), problem: '' }
}

/**
 * The times a schedule means. The server reads it while the person types: what it means in words and when it runs next, or what is wrong with it.
 * @param {{ value: Signal<string>, zone: Signal<string>, job?: string, error?: () => string, focus?: boolean }} o
 */
export function schedule({ value, zone, job = '', error = () => '', focus }) {
  const resting = settled(() => value.value.trim(), 250)
  const read = load(() => (resting.value ? CronService.Preview({ schedule: resting.value, timezone: zone.value.trim(), job }) : null), { name: 'What the schedule means' })
  const now = () => (read.value && resting.value === value.value.trim() ? read.value : null)
  const problem = () => now()?.problem ?? ''
  const view = h('div.schedule-field',
    input({ label: 'When it runs', value, focus, required: true, placeholder: 'every weekday at 9am', error: () => error() || problem(), help: ['Such as ', h('code', 'every 2h'), ', ', h('code', 'every weekday at 9am'), ', ', h('code', 'in 30m'), ', ', h('code', '2027-02-03T14:00'), ' or ', h('code', '0 9 * * 1-5'), '.'] }),
    h('div', { 'aria-live': 'polite' }, () => {
      const p = now()
      if (read.state === 'broken') return h('p.e', read.error?.message ?? '')
      if (!p || p.problem) return null
      return h('div.meaning', h('p', h('b', p.meaning)), p.next.length ? h('ol.nexts', p.next.map((at) => h('li', runTime(at), h('span.muted', ` ${ago(at)}`)))) : note('warn', 'No run is left in this schedule.'), p.note ? h('p.help', p.note) : null)
    }))
  return { view, problem, none: () => { const p = now(); return !!p && !p.problem && !p.next.length },
    /** What is wrong with the schedule as it stands, asked of the server. */
    check: asking('Read the schedule', () => CronService.Preview({ schedule: value.peek().trim(), timezone: zone.peek().trim(), job })) }
}

/** A time zone by its name, from the ones the browser knows. @param {{ value: Signal<string>, help?: Child, error?: () => string }} o */
export const zoneField = ({ value, help, error }) => field({ label: 'Time zone', help, error }, (tied) => [
  h('input.in', { ...tied, type: 'text', list: 'zones', value, placeholder: 'The profile\'s', autocomplete: 'off', spellcheck: false, class: () => (error?.() ? 'bad' : ''), oninput: (/** @type {any} */ e) => { value.value = e.target.value } }),
  h('datalist', { id: 'zones' }, Intl.supportedValuesOf('timeZone').map((z) => h('option', { value: z })))])


/** Puts whatever a form with one field was refused for on that field. @param {import('../link/act.js').Action<any, any>} action @param {string} name */
export function onto(action, name) {
  const refused = action.outcome.peek()
  if (refused?.tone === 'bad' && !refused.field && !refused.error?.lost) action.outcome.value = { ...refused, field: name }
}
