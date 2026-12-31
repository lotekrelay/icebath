// The providers: the route a message takes, what they cost, the limits of their accounts, and every provider the server knows with how it stands.

import { choose, h, when } from '../core/dom.js'
import { choice } from '../core/store.js'
import { address } from '../core/router.js'
import { computed, effect, untrack } from '../core/signal.js'
import { ProviderGroup, ProviderService } from '../gen/provider.js'
import { load } from '../link/load.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead } from '../shell/layout.js'
import { search, segments } from '../ui/fields.js'
import { short } from '../ui/format.js'
import { intoList, table } from '../ui/list.js'
import { button, empty, show, st } from '../ui/parts.js'
import { catalog } from './catalog.js'
import { codex } from './codex.js'
import { connectProvider } from './connect.js'
import { accountMark, detail } from './detail.js'
import { overrides } from './limits.js'
import { providers } from './pick.js'
import { route } from './route.js'
import { partTitle, side, troubleOf } from './side.js'
import { RANGES, accountRow, compared, cost, dailyChart, dollars, eachDay, left, quotas, sum, tokens, usage } from './spend.js'

/** @typedef {import('../gen/provider.js').Provider} Provider */
/** @typedef {import('../gen/provider.js').Spec} Spec */
/** @typedef {{ key: string, group: string, p?: Provider, s?: Spec }} Row */

/** How a provider stands, as a mark. @param {Provider} p @returns {any} */
export const markOf = (p) => (p.disabled ? 'off' : p.ready ? (troubleOf(p) ? 'warn' : 'ok') : p.accounts.length || p.group === ProviderGroup.UNAVAILABLE ? 'fail' : 'off')

/** @param {import('../shell/registry.js').Visit} visit */
export function providersPage(visit) {
  const view = visit.param('view'), connect = visit.param('connect')
  const list = providers()
  // A link such as the one of /login asks for the sheet. The person set that off. It opens once the page shows, since a change of page closes what is open.
  effect(() => { const spec = connect.value; if (!spec || !visit.shown.value) return; untrack(() => { connect.value = '' }); queueMicrotask(() => { connectProvider({ spec: spec === 'any' ? undefined : spec, done: (name) => { list.reload(); visit.go(name) } }) }) })
  const parts = /** @type {Record<string, () => any>} */ ({ catalog: () => catalog(list, visit), overrides: () => overrides(list), codex: () => codex(), settings: () => settingsForm({ visit }) })
  return layout({
    sideLabel: 'Models', side: side(visit.page.id, () => view.value),
    main: choose(() => (visit.item.value ? `item ${visit.item.value}` : view.value in parts ? view.value : ''), (now) => {
      if (now.startsWith('item ')) return detail({ name: now.slice(5), list, visit })
      if (!now) return overview(visit, list)
      return [pageHead({ title: partTitle(now), up: () => [{ title: 'Models', href: address('providers') }] }), parts[now]()]
    }),
  })
}

/** @param {import('../shell/registry.js').Visit} visit @param {import('../link/load.js').Source<import('../gen/provider.js').ListResponse>} list */
function overview(visit, list) {
  const range = choice('models.range', '30'), query = visit.param('q')
  const days = () => Number(range.value) || 30
  const specs = load(() => ProviderService.Specs({}), { name: 'The kinds of provider' })
  const spent = usage(days)
  const reached = quotas(() => list.value?.providers ?? [])
  const connect = (/** @type {string} */ spec = '') => connectProvider({ spec: spec || undefined, done: (name) => { list.reload(); specs.reload(); visit.go(name) } })
  /** @type {HTMLElement} */
  let el
  const rows = computed(() => {
    const words = query.value.trim().toLowerCase()
    const has = (/** @type {{ name: string, displayName: string, description: string, aliases: string[] }} */ x) => !words || [x.name, x.displayName, x.description, ...x.aliases].join(' ').toLowerCase().includes(words)
    /** @type {Row[]} */
    const mine = (list.value?.providers ?? []).filter(has).map((p) => ({ key: `p ${p.name}`, group: p.groupTitle, p }))
    /** @type {Row[]} */
    const rest = (specs.value?.specs ?? []).filter((s) => s.usable && !s.providers.length && has(s)).map((s) => ({ key: `s ${s.name}`, group: `${s.groupTitle}, not connected`, s }))
    return [...mine, ...rest]
  })
  /** What a provider was used for in the window. @param {Provider} p */
  const used = (p) => (spent.value?.insights.models ?? []).filter((m) => m.provider === p.name).reduce((a, m) => ({ calls: a.calls + m.calls, tokens: a.tokens + m.input + m.output, cost: a.cost + m.cost, unpriced: a.unpriced + m.unpriced }), { calls: 0, tokens: 0, cost: 0, unpriced: 0 })
  const signed = (/** @type {Provider} */ p) => (p.accounts.length > 1 ? `${p.accounts.length} accounts` : p.accounts[0] ? p.accounts[0].identity || p.accounts[0].title : p.outsideUsed ? p.outsideSource : p.credentialSource)
  return [
    pageHead({ title: 'Providers', actions: [
      search({ value: query, label: 'Filter providers', ondown: () => intoList(el?.querySelector('.grid')) }), segments({ label: 'Which days', value: range, options: RANGES }),
      button({ title: 'Connect a provider', key: 'c', run: () => connect() }, { kind: 'go' })] }),
    h('div.scroll', { ref: (/** @type {any} */ x) => { el = x } }, route({ list }),
      h('div.two', h('section', show(spent, (now) => spend(now, days), { what: 'The usage' })), h('section', h('div.ch', h('h2', 'Accounts and limits'), h('span.grow'), h('a', { href: address('usage') }, 'All of them')), show(list, (now) => accounts(now, reached), { what: 'The accounts' }))),
      show(list, () => table({
        label: 'Providers', items: () => rows.value, key: (r) => r.key, group: (r) => r.group,
        open: (r) => { if (r.p) visit.go(r.p.name); else if (r.s) connect(r.s.name) },
        columns: [
          { title: 'Provider', class: 'name', width: '210px', cell: (r) => () => r().p?.displayName ?? r().s?.displayName },
          { title: 'State', width: '190px', cell: (r) => () => { const p = r().p; return p ? st(markOf(p), p.state) : r().s?.detectedSource ? st('on', 'found') : st('off', 'not connected') } },
          { title: 'Signed in with', wide: true, cell: (r) => () => { const { p, s } = r(); return h('span.clip.cell', p ? signed(p) : s?.detectedSource || h('span.muted.sans', s?.description)) } },
          { title: 'Default model', wide: true, cell: (r) => () => { const p = r().p; return !p ? null : list.value?.primaryProvider === p.name ? list.value.primaryModel : p.defaultModel } },
          { title: 'Calls', right: true, wide: true, cell: (r) => () => { const p = r().p; return p && used(p).calls ? short(used(p).calls) : '' } },
          { title: 'Tokens', right: true, wide: true, cell: (r) => () => { const p = r().p; return p && used(p).calls ? short(used(p).tokens) : '' } },
          { title: 'Cost', right: true, cell: (r) => () => {
            const { p, s } = r()
            if (s) return button({ title: 'Connect', run: () => connect(s.name) }, { kind: 'ghost', small: true, class: 'inline' })
            const u = used(/** @type {Provider} */ (p))
            return !u.calls ? '' : u.cost || u.unpriced < u.calls ? h('span.t', dollars(u.cost)) : h('span.muted', 'no price')
          } },
        ],
        empty: () => (query.value ? empty('No provider has that in it', null, button({ title: 'Clear the filter', run: () => { query.value = '' } })) : empty('No providers', 'Connect one, and the agent can answer.', button({ title: 'Connect a provider', run: () => connect() }))),
      }), { what: 'The providers' }),
      when(() => specs.error, () => show(specs, () => null, { what: 'The kinds of provider' }))),
  ]
}

/** @param {() => import('./spend.js').Usage} now @param {() => number} days */
function spend(now, days) {
  const both = computed(() => eachDay(now().daily, days()))
  // A server whose models have no price has nothing to say about dollars, and its tokens are worth more than a row of zeros.
  const what = () => (now().insights.cost > 0 || !now().insights.calls ? 'cost' : 'tokens')
  const total = () => (what() === 'cost' ? dollars(now().insights.cost) : short(sum(both.value.now, tokens)))
  const before = () => sum(both.value.before, what() === 'cost' ? cost : tokens)
  return [
    h('div.ch', h('h2', () => (what() === 'cost' ? 'Spend' : 'Tokens')), h('span.big', total), h('span.help', () => compared(what() === 'cost' ? now().insights.cost : sum(both.value.now, tokens), before(), days(), what() === 'cost' ? dollars : short))),
    when(() => now().insights.calls > 0, () => [choose(() => `${what()} ${days()}`, () => dailyChart({ daily: () => now().daily, days: () => untrack(days), what: () => untrack(what) })), () => (left(now().insights) ? h('p.help', left(now().insights)) : null)],
      () => h('div.quiet', h('p.help', () => `No conversation used a model in the last ${days()} days. What each day cost shows here once one did.`))),
  ]
}

/** @param {() => import('../gen/provider.js').ListResponse} now @param {import('../link/load.js').Source<import('./spend.js').Quota[]>} reached */
function accounts(now, reached) {
  const all = () => now().providers.filter((p) => !p.disabled).flatMap((p) => p.accounts.map((a) => ({ p, a })))
  const quota = (/** @type {string} */ name) => reached.value?.find((q) => q.provider === name)
  return [
    () => all().slice(0, 5).map(({ p, a }) => {
      const { mark, word } = accountMark(p, a), q = a.active ? quota(p.name) : undefined
      return accountRow({ title: p.displayName, sub: a.identity || a.title, mark, word, of: q ? () => q.usage ?? p.accountUsage ?? (q.why ? { unavailable: q.why, windows: [], details: [] } : null) : undefined })
    }),
    () => (all().length > 5 ? h('p.help', h('a', { href: address('usage') }, `${all().length - 5} more`)) : !all().length ? h('p.help', 'No account yet. A provider you connect shows here with what is left of its limit.') : null)]
}

