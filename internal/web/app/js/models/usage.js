// Usage and cost: what the conversations used, day by day and by model, source, tool and skill, and what is left of the providers' limits.

import { choose, h, when } from '../core/dom.js'
import { choice } from '../core/store.js'
import { computed, untrack } from '../core/signal.js'
import { providers } from './pick.js'
import { layout, pageHead } from '../shell/layout.js'
import { openChat } from '../shell/nav.js'
import { choices, segments, tabs } from '../ui/fields.js'
import { chart } from '../ui/chart.js'
import { ago, number, short, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { button, empty, facts, label, note, show } from '../ui/parts.js'
import { accountMark } from './detail.js'
import { side } from './side.js'
import { RANGES, accountRow, compared, cost, dailyChart, dollars, eachDay, left, limits, quotas, sum, tokens, usage } from './spend.js'

/** @typedef {import('../gen/sessions.js').InsightsResponse} Insights */
/** @typedef {import('../gen/sessions.js').UsageRow} UsageRow */
/** @typedef {import('../gen/sessions.js').Tally} Tally */

/** @param {import('../shell/registry.js').Visit} visit */
export function usagePage(visit) {
  const range = choice('models.range', '30'), source = visit.param('source'), tab = visit.param('tab', 'models')
  const days = () => Number(range.value) || 30
  const list = providers()
  const spent = usage(days, () => source.value)
  const reached = quotas(() => list.value?.providers ?? [])
  const title = (/** @type {string} */ name) => list.value?.providers.find((p) => p.name === name)?.displayName ?? name
  return layout({
    sideLabel: 'Models', side: side(visit.page.id),
    head: pageHead({ title: 'Usage and cost', actions: [
      () => ((spent.value?.insights.sources.length ?? 0) > 1 || source.value ? h('div.pick-source', choices({ value: source, label: 'Where the conversations are from', options: () => [{ value: '', title: 'From everywhere' }, ...(spent.value?.insights.sources ?? []).map((s) => ({ value: s.name, title: s.title || s.name }))] })) : null),
      h('div', { 'data-focus': true }, segments({ label: 'Which days', value: range, options: RANGES })), button({ title: 'Read again', key: 'u', run: () => { spent.reload(); reached.reload() } }, { kind: 'ghost', class: 'spare', disabled: () => spent.busy })] }),
    main: h('div.scroll',
      show(spent, (now) => {
        const i = () => now().insights
        return when(() => i().calls > 0 || i().sessions > 0, () => [numbers(now, days, () => source.value), h('div.usage-tabs', tabs({ label: 'What it is made of', value: tab, options: () => [
          { value: 'models', title: 'Models', count: () => i().models.length || null, view: () => models(now, title) },
          { value: 'work', title: 'Main and helper work', view: () => work(now, title) },
          { value: 'tools', title: 'Tools', count: () => i().tools.length || null, view: () => tallies(() => i().tools, 'Tool', () => `Counted in the ${number(i().toolsRead)} most recent conversations.`, 'No tool was used') },
          { value: 'skills', title: 'Skills', view: () => skills(i) },
          { value: 'when', title: 'When and where', view: () => rhythm(i) }] }))],
        () => empty(source.value ? 'Nothing from there in this time' : 'Nothing was used in this time', 'The conversations, their tokens and what they cost show here once a model answered.', button({ title: 'Start a conversation', run: () => { openChat() } }, { kind: 'go' })))
      }, { what: 'The usage' }),
      h('div.pad', label('Limits of the accounts'), show(reached, (all) => [
        () => (all().length ? h('div.quota-grid', all().map((/** @type {import('./spend.js').Quota} */ q) => {
          const p = list.value?.providers.find((x) => x.name === q.provider), a = p?.accounts.find((x) => x.active) ?? p?.accounts[0]
          const { mark, word } = p && a ? accountMark(p, a) : { mark: 'on', word: '' }
          return h('div', accountRow({ title: q.title, sub: q.usage?.plan || a?.title || '', mark, word }), q.why ? note('warn', q.why) : limits(() => q.usage), q.usage?.fetched ? h('p.help', `Read ${ago(q.usage.fetched)}`) : null)
        })) : h('p.help', 'None of the connected providers says how much of its limit is left.'))], { what: 'The limits' }))),
  })
}

/** @param {() => import('./spend.js').Usage} now @param {() => number} days @param {() => string} source */
function numbers(now, days, source) {
  const i = () => now().insights
  const both = computed(() => eachDay(now().daily, days()))
  // The days are of every conversation. The totals above them follow the source.
  const all = () => !source()
  return [
    h('div.usage-top',
      h('div.stat', h('span.label.plain', 'Estimated cost'), h('span.big', () => (i().cost || i().unpriced < i().calls ? dollars(i().cost) : 'Not known')), h('p.help', () => (all() ? compared(i().cost, sum(both.value.before, cost), days(), dollars) : `in ${days()} days`))),
      h('div.stat', h('span.label.plain', 'Tokens'), h('span.big', () => short(i().input + i().output + i().cached + i().cacheWrite)), h('p.help', () => `${short(i().input)} read, ${short(i().output)} written, ${short(i().cached)} from the cache`)),
      h('div.stat', h('span.label.plain', 'Conversations'), h('span.big', () => number(i().sessions)), h('p.help', () => `${number(i().messages)} messages on ${i().activeDays} ${i().activeDays === 1 ? 'day' : 'days'}`)),
      h('div.stat', h('span.label.plain', 'Model calls'), h('span.big', () => number(i().calls)), h('p.help', () => `${number(i().toolCalls)} tool calls${i().finished ? `, ${span(i().activeHours * 3_600_000)} in all` : ''}`))),
    () => (left(i()) ? h('p.help.pad.slim', left(i())) : null),
    when(all, () => h('div.usage-charts',
      h('section', h('div.ch', h('h2', 'Cost of each day')), choose(() => String(days()), () => (untrack(() => i().cost) > 0 ? dailyChart({ daily: () => now().daily, days: () => untrack(days), what: () => 'cost' }) : h('p.help', 'No call of this time has a known price. A model on this computer costs nothing, and a server of your own names no price.')))),
      h('section', h('div.ch', h('h2', 'Tokens of each day')), choose(() => String(days()), () => dailyChart({ daily: () => now().daily, days: () => untrack(days), what: () => 'tokens' })))),
    () => h('p.help.pad.slim', 'The days are of conversations from everywhere. Choose "From everywhere" to see them.')),
  ]
}

/** @param {{ cost?: number, unpriced?: number, calls?: number }} m */
const priced = (m) => (m.cost || (m.unpriced ?? 0) < (m.calls ?? 1) ? dollars(m.cost ?? 0) : 'no price')

/** @param {() => import('./spend.js').Usage} now @param {(name: string) => string} title */
const models = (now, title) => table({
  label: 'Models', items: () => now().insights.models, key: (m) => `${m.provider}:${m.model}`,
  columns: [
    { title: 'Model', class: 'name', cell: (m) => h('span.clip.cell', () => m().model || 'Not recorded') }, { title: 'Provider', wide: true, cell: (m) => () => title(m().provider) },
    { title: 'Calls', right: true, cell: (m) => () => number(m().calls) }, { title: 'Read', right: true, wide: true, cell: (m) => () => short(m().input) }, { title: 'Written', right: true, wide: true, cell: (m) => () => short(m().output) },
    { title: 'Cache', right: true, wide: true, cell: (m) => () => short(m().cacheRead) }, { title: 'Reasoning', right: true, wide: true, cell: (m) => () => (m().reasoning ? short(m().reasoning) : '') }, { title: 'Conversations', right: true, wide: true, cell: (m) => () => number(m().sessions) },
    { title: 'Billed', right: true, wide: true, cell: (m) => () => (m().actual ? dollars(m().actual) : '') }, { title: 'Cost', right: true, cell: (m) => h('span.t', () => priced(m())) }],
  empty: () => empty('No model was called in this time'),
})

/** The work of the agent itself, and what helpers did beside it, such as compressing a conversation. @param {() => import('./spend.js').Usage} now @param {(name: string) => string} title */
function work(now, title) {
  /** @returns {(UsageRow & { group: string, key: string })[]} */
  const rows = () => [...now().analytics.callRoutes.map((r) => ({ ...r, group: 'The agent itself', key: `main ${r.provider} ${r.model}` })), ...now().analytics.tasks.map((r) => ({ ...r, group: 'Helpers', key: `${r.task} ${r.provider} ${r.model}` }))]
  return table({
    label: 'Main and helper work', items: rows, key: (r) => r.key, group: (r) => r.group,
    columns: [
      { title: 'Work', class: 'name', width: '200px', cell: (r) => () => r().task || 'Conversations' }, { title: 'Model', cell: (r) => h('span.clip.cell', () => r().model) }, { title: 'Provider', wide: true, cell: (r) => () => title(r().provider) },
      { title: 'Calls', right: true, cell: (r) => () => number(r().apiCalls ?? 0) }, { title: 'Tokens', right: true, wide: true, cell: (r) => () => short(tokens(r())) }, { title: 'A call', right: true, wide: true, cell: (r) => () => (r().averageTokens ? short(r().averageTokens ?? 0) : '') },
      { title: 'Last used', wide: true, right: true, cell: (r) => () => ago(r().lastUsed) }, { title: 'Cost', right: true, cell: (r) => h('span.t', () => dollars(r().estimatedCost)) }],
    empty: () => empty('No calls are recorded for this time'),
  })
}

/** @param {() => Tally[]} items @param {string} what @param {() => string} about @param {string} none */
const tallies = (items, what, about, none) => [table({
  label: `${what}s`, items, key: (t) => t.name,
  columns: [{ title: what, class: 'name', cell: (t) => () => t().title || t().name }, { title: 'Times', right: true, width: '120px', cell: (t) => () => number(t().count) }, { title: 'Share', right: true, width: '100px', cell: (t) => () => `${Math.round(t().share)}%` }],
  empty: () => empty(none),
}), h('p.help.pad', about)]

/** @param {() => Insights} i */
function skills(i) {
  const s = () => i().skills
  return [table({
    label: 'Skills', items: () => s()?.used ?? [], key: (x) => x.name,
    columns: [{ title: 'Skill', class: 'name', cell: (x) => () => x().name }, { title: 'Group', wide: true, cell: (x) => () => x().category }, { title: 'Read', right: true, width: '90px', cell: (x) => () => number(x().loads) }, { title: 'Edited', right: true, wide: true, width: '90px', cell: (x) => () => number(x().edits) },
      { title: 'Conversations', right: true, wide: true, width: '130px', cell: (x) => () => number(x().sessionCount) }, { title: 'Last used', right: true, width: '140px', cell: (x) => () => ago(x().last) }],
    empty: () => empty('No skill was used in this time'),
  }), () => (s()?.unused.length ? h('details.pad', h('summary', `${s()?.unused.length} of ${s()?.known} skills were not used`), h('p.help', s()?.unused.map((u) => u.name).join(', '))) : null)]
}

/** @param {() => Insights} i */
function rhythm(i) {
  const day = (/** @type {number} */ d) => new Date(Date.UTC(2024, 0, 7 + d)).toLocaleDateString(undefined, { weekday: 'short', timeZone: 'UTC' })
  return h('div.usage-charts',
    h('section', h('div.ch', h('h2', 'Conversations by hour')), chart({ label: 'Conversations started in each hour of the day', points: Array.from({ length: 24 }, (_, x) => `${x}:00`), series: () => [{ name: 'Conversations', values: i().hours }], format: (n) => number(n) })),
    h('section', h('div.ch', h('h2', 'Conversations by weekday')), chart({ label: 'Conversations started on each weekday', points: Array.from({ length: 7 }, (_, x) => day(x)), series: () => [{ name: 'Conversations', values: i().weekdays }], format: (n) => number(n) })),
    h('section', h('div.ch', h('h2', 'Where they were')), () => places(i().sources, 'From'), () => places(i().directories, 'Folder')),
    h('section', h('div.ch', h('h2', 'Those that stand out')), facts([['Days in a row', number(untrack(i).streak)], ['Longest', untrack(i).longest?.title || untrack(i).longest?.preview || '']]),
      () => h('ul.notable', i().notable.map((n) => h('li.row.apart', h('button.link.clip', { type: 'button', onclick: () => { if (n.session) openChat({ session: n.session.id }) } }, n.session?.title || n.session?.preview || n.session?.id || ''), h('span.muted', what(n)))))))
}

/** @param {import('../gen/sessions.js').NotableSession} n */
const what = (n) => (n.kind === 'longest' ? `took ${span(n.value * 1000)}` : n.kind === 'tokens' ? `${short(n.value)} tokens` : n.kind === 'tools' ? `${number(n.value)} tool calls` : `${number(n.value)} ${n.kind}`)

/** @param {Tally[]} all @param {string} title */
const places = (all, title) => (all.length ? h('table.tb', h('thead', h('tr', h('th', title), h('th.r', 'Conversations'))), h('tbody', all.slice(0, 8).map((t) => h('tr', h('td.name', h('span.clip.cell', t.title || t.name)), h('td.r.num', number(t.count)))))) : null)
