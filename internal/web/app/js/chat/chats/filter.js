// A filter of conversations, made of the conditions the server offers. The server reads what is typed and says what is wrong with it.

import { each, h } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { computed, untrack } from '../../core/signal.js'
import { ConditionKind, FilterUse, SessionService } from '../../gen/sessions.js'
import { load } from '../../link/load.js'
import { input, select, toggle } from '../../ui/fields.js'
import { show } from '../../ui/parts.js'
import { count, zone } from './words.js'

/** @typedef {import('../../gen/sessions.js').Condition} Condition */
/** @typedef {import('../../gen/sessions.js').Filter} Filter */
/** @template T @typedef {import('../../core/signal.js').Signal<T>} Signal */

/**
 * The conditions a person set, and the filter the server makes of them.
 * @param {Signal<Record<string, string>>} values What is typed, by the key of its condition.
 * @param {() => string} [use] What the filter is for, one of FilterUse.
 * @param {{ shown?: boolean }} [o] shown: the person sees everything the filter takes before anything happens to it.
 */
export function filtering(values, use = () => FilterUse.UNSPECIFIED, { shown = false } = {}) {
  const kinds = load(() => SessionService.Conditions({ use: /** @type {any} */ (use()) }), { name: 'The conditions of the filter' })
  const set = computed(() => Object.fromEntries(Object.entries(values.value).filter(([, v]) => v.trim() && v !== 'false')), (a, b) => JSON.stringify(a) === JSON.stringify(b))
  const asked = settled(() => set.value, 250)
  const read = (/** @type {string} */ for_) => SessionService.ParseFilter({ values: asked.value, use: /** @type {any} */ (for_), zone: zone() })
  /** @type {import('../../link/load.js').Source<import('../../gen/sessions.js').ParseFilterResponse>} */
  const parsed = load((call) => {
    if (!Object.keys(asked.value).length) return /** @type {any} */ (null)
    const first = read(use())
    if (!shown) return first
    // A problem without a condition is a rule of the use, such as that an archive needs more than the idle time. It keeps a person from taking
    // more than they see, and here they see all of it first.
    const wide = read(FilterUse.UNSPECIFIED)
    return call(first).then((got) => (got.problems.length && got.problems.every((p) => !p.key) ? call(wide) : got))
  }, { name: 'The filter' })
  return {
    kinds, parsed,
    /** Whether any condition is set. */
    on: () => Object.keys(set.value).length > 0,
    /** Whether the server read what is typed now. */
    ready: () => asked.value === set.value && (!Object.keys(set.value).length || (parsed.state === 'ready' && !parsed.busy && !parsed.value?.problems.length)),
    /** The filter, null without a condition and while something is wrong with it. @returns {Filter | null} */
    filter: () => parsed.value?.filter ?? null,
    /** The filter in the server's words. */
    summary: () => (parsed.value?.problems.length ? '' : parsed.value?.summary ?? ''),
    problem: (/** @type {string} */ key) => parsed.value?.problems.filter((p) => p.key === key).map((p) => p.error).join(' ') ?? '',
    clear: () => { values.value = {} },
  }
}

/** How many conditions show at once. The server puts the ones most filters set first. */
const FIRST = 4

/** The fields of a filter, one for each condition: the usual ones and the switches at once, the others on demand. @param {ReturnType<typeof filtering>} filter @param {Signal<Record<string, string>>} values @param {{ focus?: boolean }} [o] */
export const conditionFields = (filter, values, { focus } = {}) => show(filter.kinds, (now) => {
  const usual = (/** @type {Condition} */ c, /** @type {number} */ i) => i < FIRST || c.kind === ConditionKind.SWITCH
  const rest = () => now().conditions.filter((c, i) => !usual(c, i))
  const fields = (/** @type {() => Condition[]} */ list, first = false) => h('div.conds', each(list, (c) => c.key, (c, i) => one(c.peek(), first && i.value === 0)))
  return [
    fields(() => now().conditions.filter(usual), focus),
    h('details.moreconds', { open: untrack(() => rest().some((c) => values.value[c.key])) }, h('summary', () => `${count(rest().length, 'more condition')}`), fields(rest)),
    () => { const all = filter.problem(''); return all ? h('p.e', all) : null },
  ]

  /** @param {Condition} c @param {boolean} first */
  function one({ key, title, help, kind, choices, unit, value: starts }, first) {
    const value = { get value() { return values.value[key] ?? '' }, set value(v) { values.value = { ...values.value, [key]: v } } }
    const error = () => filter.problem(key)
    if (kind === ConditionKind.SWITCH) return h('div.f', h('div.row.apart', h('span.flabel', title), toggle({ label: title, bare: true, on: () => value.value === 'true', run: (on) => { value.value = String(on) } })), h('p.help', help))
    if (kind === ConditionKind.CHOICE) return select({ label: title, value, help, error, options: () => [{ value: '', title: 'Any' }, ...choices.map((x) => ({ value: x.value, title: x.help ? `${x.title}: ${x.help}` : x.title }))] })
    return input({ label: unit ? `${title}, in ${unit}` : title, value, help, error, focus: first, placeholder: starts })
  }
}, { what: 'The conditions' })
