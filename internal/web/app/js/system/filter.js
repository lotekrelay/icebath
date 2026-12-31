// The form for a filter of conversations. The server says which conditions there are, reads what was typed, and says it back in words, so this
// has no rules of its own.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ConditionKind, SessionService } from '../gen/sessions.js'
import { load } from '../link/load.js'
import { choices, input, toggle } from '../ui/fields.js'
import { show } from '../ui/parts.js'

/** @typedef {import('../gen/sessions.js').Condition} Condition */

/** How many conditions show before the rest is asked for. The server puts the ones most filters set first. */
const FIRST = 6

/** @type {Record<string, string>} */
const hints = { [ConditionKind.TIME]: '30, 2w or 2026-05-01', [ConditionKind.RANGE]: '10-200, 10+ or -200', [ConditionKind.AMOUNT]: '0.50-2 or 1+', [ConditionKind.FOLDER]: '~/code/app' }

/**
 * A filter as it is typed. view draws the form, filter() is what the server made of it, null while it is not usable, and settled() says that what the
 * server said is about what stands in the form now.
 * @param {string} use What the filter is for, a FilterUse.
 */
export function conversationFilter(use) {
  const known = load(() => SessionService.Conditions({ use: /** @type {any} */ (use) }), { name: 'The conditions' })
  const values = signal(/** @type {Record<string, string>} */ ({})), touched = signal(false), all = signal(false)
  effect(() => { const now = known.value; if (now && !untrack(() => touched.value)) values.value = Object.fromEntries(now.conditions.map((c) => [c.key, c.value])) })
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone
  const typed = settled(() => values.value, 300)
  const parsed = load(() => (known.value ? SessionService.ParseFilter({ use: /** @type {any} */ (use), values: Object.fromEntries(Object.entries(typed.value ?? {}).filter(([, v]) => v.trim())), zone }) : null), { name: 'The filter' })
  const current = () => typed.value === values.value && parsed.state === 'ready' && !parsed.busy
  const set = (/** @type {string} */ key, /** @type {string} */ v) => { touched.value = true; values.value = { ...values.peek(), [key]: v } }
  const problem = (/** @type {string} */ key) => () => parsed.value?.problems.find((p) => p.key === key)?.error ?? ''

  /** @param {{ readonly value: Condition, peek(): Condition }} c */
  const control = (c) => {
    const { key, kind, title, unit } = c.peek()
    const value = { get value() { return values.value[key] ?? '' }, set value(v) { set(key, v) } }
    if (kind === ConditionKind.SWITCH) return h('div.f', h('div.row.apart.sys-check', h('div', h('b', () => c.value.title), h('div.help', () => c.value.help)), toggle({ label: title, bare: true, on: () => value.value === 'true', run: (on) => { value.value = on ? 'true' : '' } })), when(() => !!problem(key)(), () => h('p.e', problem(key))))
    if (kind === ConditionKind.CHOICE) return h('div.f', h('label', { 'aria-hidden': 'true' }, title), choices({ label: title, value, options: () => [{ value: '', title: 'Any' }, ...c.value.choices.map((o) => ({ value: o.value, title: o.title || o.value }))] }), h('p.help', () => c.value.choices.find((o) => o.value === value.value)?.help || c.value.help), when(() => !!problem(key)(), () => h('p.e', problem(key))))
    return input({ label: unit ? `${title}, in ${unit}` : title, value, help: () => c.value.help, placeholder: hints[kind], error: problem(key) })
  }
  const shown = computed(() => {
    const list = known.value?.conditions ?? []
    return all.value ? list : list.filter((c, i) => i < FIRST || !!values.value[c.key])
  })
  return {
    parsed,
    filter: () => (current() && !parsed.value?.problems.length ? parsed.value?.filter ?? null : null),
    summary: () => parsed.value?.summary ?? '',
    settled: current,
    view: () => h('div.sys-filter', show(known, (now) => [h('div.sys-conditions', each(shown, (c) => c.key, control)),
      h('div.row', when(() => now().conditions.length > shown.value.length || all.value, () => h('button.link', { type: 'button', 'aria-expanded': () => String(all.value), onclick: () => { all.value = !all.peek() } }, () => (all.value ? 'Fewer conditions' : `${now().conditions.length - shown.value.length} more conditions`)))),
      when(() => !!problem('')(), () => h('p.e', problem('')))], { what: 'The conditions' })),
  }
}
