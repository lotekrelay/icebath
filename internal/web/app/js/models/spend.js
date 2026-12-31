// What the models were used for and what it cost: the numbers the usage page and the providers page both show.

import { h } from '../core/dom.js'
import { computed } from '../core/signal.js'
import { ProviderService } from '../gen/provider.js'
import { SessionService } from '../gen/sessions.js'
import { load } from '../link/load.js'
import { refused } from '../link/refusal.js'
import { chart } from '../ui/chart.js'
import { money, number, short, when as moment } from '../ui/format.js'
import { meter, st } from '../ui/parts.js'
import { here } from '../link/here.js'

/** @typedef {import('../gen/sessions.js').UsageRow} UsageRow */
/** @typedef {{ insights: import('../gen/sessions.js').InsightsResponse, analytics: import('../gen/sessions.js').AnalyticsResponse, daily: UsageRow[] }} Usage daily goes back twice as far, to compare with. */

export const RANGES = [{ value: '7', title: '7 days' }, { value: '30', title: '30 days' }, { value: '90', title: '90 days' }]

/**
 * The totals of the last days and each day of them, with the same number of days before to compare with.
 * @param {() => number} days @param {() => string} [source]
 */
export const usage = (days, source = () => '') => /** @type {import('../link/load.js').Source<Usage>} */ (/** @type {any} */ (load(async (call) => {
  const [insights, analytics, wide] = await Promise.all([call(SessionService.Insights({ days: days(), source: source() })), call(SessionService.Analytics({ days: days() })), call(SessionService.Analytics({ days: days() * 2 }))])
  return { insights, analytics, daily: wide.daily }
}, { topics: ['sessions'], name: 'The usage' })))

const DAY = 86_400_000
const iso = (/** @type {number} */ t) => new Date(t).toISOString().slice(0, 10)

/** The days of a window, the last one today, each with its row or none. The server leaves out a day without use. @param {UsageRow[]} daily @param {number} days */
export function eachDay(daily, days) {
  const now = new Date(), mine = iso(Date.UTC(now.getFullYear(), now.getMonth(), now.getDate()))
  // The server counts days on its own clock, which may be a day ahead of this browser.
  const last = [mine, ...daily.map((r) => r.day)].sort().at(-1) ?? mine
  const by = new Map(daily.map((r) => [r.day, r])), end = Date.parse(last)
  const all = Array.from({ length: days * 2 }, (_, i) => { const day = iso(end - (days * 2 - 1 - i) * DAY); return { day, row: by.get(day) } })
  return { now: all.slice(days), before: all.slice(0, days) }
}

/** @param {string} day */
export const dayName = (day) => new Date(`${day}T00:00:00Z`).toLocaleDateString(here.language.value || undefined, { day: 'numeric', month: 'short', timeZone: 'UTC' })

/** @param {{ row?: UsageRow }[]} all @param {(r: UsageRow) => number | null} f */
export const sum = (all, f) => all.reduce((n, d) => n + (d.row ? f(d.row) ?? 0 : 0), 0)

export const cost = (/** @type {UsageRow} */ r) => r.estimatedCost
export const tokens = (/** @type {UsageRow} */ r) => (r.input ?? 0) + (r.output ?? 0) + (r.cacheRead ?? 0) + (r.cacheWrite ?? 0)

/** The series of tokens, in an order that never changes, so a color always means the same kind. */
const kinds = /** @type {{ name: string, of: (r: UsageRow) => number | null }[]} */ ([
  { name: 'Read', of: (r) => r.input }, { name: 'Written', of: (r) => r.output }, { name: 'From the cache', of: (r) => r.cacheRead }, { name: 'Into the cache', of: (r) => r.cacheWrite }])

/** Each day as bars: what it cost, or its tokens by kind. @param {{ daily: () => UsageRow[], days: () => number, what: () => string, height?: number }} o */
export function dailyChart({ daily, days, what, height }) {
  const all = computed(() => eachDay(daily(), days()).now)
  return () => (what() === 'cost'
    ? chart({ label: `Cost of each of the last ${days()} days`, points: () => all.value.map((d) => dayName(d.day)), format: dollars, height, series: () => [{ name: 'Cost', values: all.value.map((d) => (d.row ? cost(d.row) : 0)) }] })
    : chart({ label: `Tokens of each of the last ${days()} days`, points: () => all.value.map((d) => dayName(d.day)), format: short, height, series: () => kinds.map((k) => { const values = all.value.map((d) => (d.row ? k.of(d.row) ?? 0 : 0)); return { name: k.name, values, note: short(values.reduce((a, b) => a + b, 0)) } }) }))
}

/** Money as a person reads it: a sum below a dollar keeps a digit more, so small ones differ. @param {number} usd */
export const dollars = (usd) => (usd > 0 && usd < 1 ? number(usd, { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: usd < 0.01 ? 4 : 3 }) : money(usd))

/** What the cost leaves out, in sentences. @param {{ unpriced: number, included: number, actual: number }} i */
export const left = (i) => [
  i.unpriced ? `${number(i.unpriced)} ${i.unpriced === 1 ? 'call has' : 'calls have'} no known price and ${i.unpriced === 1 ? 'is' : 'are'} not in it.` : '',
  i.included ? `${number(i.included)} ${i.included === 1 ? 'call was' : 'calls were'} covered by a subscription.` : '', i.actual ? `Providers billed ${dollars(i.actual)} where they say so.` : '',
].filter(Boolean).join(' ')

/** How a window compares with the one before it. @param {number} now @param {number} before @param {number} days @param {(n: number) => string} format */
export const compared = (now, before, days, format) => (before <= 0 ? `in ${days} days` : Math.abs(now - before) < before / 200 ? `in ${days} days, as much as in the ${days} before` : `in ${days} days, ${format(Math.abs(now - before))} ${now < before ? 'less' : 'more'} than in the ${days} before`)

/** @typedef {{ provider: string, title: string, usage: import('../gen/provider.js').AccountUsage | null, why: string }} Quota */
/** What the providers that report a limit say about it, each by itself, so one that does not answer hides no other. @param {() => import('../gen/provider.js').Provider[]} from */
export function quotas(from) {
  const wanted = computed(() => from().filter((p) => p.usage && p.ready).map((p) => ({ name: p.name, title: p.displayName })), (a, b) => JSON.stringify(a) === JSON.stringify(b))
  return load(async (call) => Promise.all(wanted.value.map(async (p) => {
    /** @type {Quota} */
    const out = { provider: p.name, title: p.title, usage: null, why: '' }
    try { out.usage = (await call(ProviderService.Usage({ provider: p.name }))).usage } catch (error) { const r = refused(error); if (r.stopped) throw r; out.why = r.message }
    return out
  })), { name: 'The limits' })
}

/** The windows of an account's limit, each as a meter where the provider gives a share. @param {() => import('../gen/provider.js').AccountUsage | null | undefined} of */
export const limits = (of) => [
  () => (of()?.unavailable ? h('p.help', of()?.unavailable) : null),
  () => (of()?.windows ?? []).map((w) => {
    const near = (w.used ?? 0) >= 80
    return h('div.lim', h('span.clip', { title: w.label }, w.label), w.used === null ? h('span', w.detail) : meter(() => [(w.used ?? 0) / 100], `${w.label}: ${Math.round(w.used)}% used`, { small: true, warn: () => near }),
      h('span.num', [w.used === null ? '' : `${Math.round(w.used)}%`, w.resets ? `until ${moment(w.resets)}` : w.used === null ? '' : w.detail].filter(Boolean).join(', ')))
  }),
  () => of()?.details.map((d) => h('p.help', d)) ?? null,
]

/** A row for an account and its limits. @param {{ title: import('../core/dom.js').Child, sub: import('../core/dom.js').Child, mark: any, word: string, of?: () => any }} o */
export const accountRow = ({ title, sub, mark, word, of }) => h('div.acct', h('div.row', h('span.clip', h('b', title), ' ', h('span.muted', sub)), st(mark, word)), of ? limits(of) : null)

