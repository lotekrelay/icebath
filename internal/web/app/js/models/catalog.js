// The models of the providers with what is known about each: a search over all of them, and what can be done with one.

import { h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, signal, untrack } from '../core/signal.js'
import { ProviderService } from '../gen/provider.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { did } from '../link/outcome.js'
import { search, toggle } from '../ui/fields.js'
import { number, short, when as moment } from '../ui/format.js'
import { intoList, table } from '../ui/list.js'
import { dialog } from './sheet.js'
import { button, empty, kv, note, outcome, show, st, tag } from '../ui/parts.js'
import { jobCard } from './jobs.js'
import { editLimit } from './limits.js'
import { fits, guards, listModels, nameOf, price, primary, FALLBACKS } from './pick.js'
import { fallbacks } from './route.js'

/** @typedef {import('./pick.js').Listed} Listed */
/** @typedef {import('../gen/provider.js').Provider} Provider */
/** @typedef {import('../link/load.js').Source<import('../gen/provider.js').ListResponse>} Providers */

/** Every model of every provider that is ready. @param {Providers} list @param {import('../shell/registry.js').Visit} visit */
export const catalog = (list, visit) => h('div.scroll', modelTable({ from: () => (list.value?.providers ?? []).filter((p) => p.ready), list, query: visit.param('q') }))

/** @param {{ from: () => Provider[], list: Providers, own?: () => Provider, query?: { value: string } }} o own is the one provider they are of, whose models are switched on and off here. */
export function modelTable({ from, list, own, query = signal('') }) {
  const again = signal(0)
  const source = listModels(from, { refresh: again })
  const asked = settled(() => query.value.trim(), 120)
  /** @type {HTMLElement} */
  let el
  const of = (/** @type {Listed} */ m) => list.value?.providers.find((p) => p.name === m.provider)
  const set = act('Choose the models', (/** @type {string} */ provider, /** @type {any} */ change) => ProviderService.SetModels({ provider, ...change }), () => { list.reload(); return did() })
  const all = act('Offer every model', (/** @type {string} */ provider) => ProviderService.SetModels({ provider, models: [] }), () => { list.reload(); return did() })
  const offered = (/** @type {Listed} */ m) => { const p = of(m); return !!p && !p.hidden && (!p.models.length || p.models.includes(m.id)) }
  const turn = (/** @type {Listed} */ m, /** @type {boolean} */ on) => {
    const p = untrack(() => of(m))
    if (!p) return
    // An empty list stands for every model, so the first one that is switched off makes it a list of the others.
    set.run(p.name, on ? { add: [m.id] } : p.models.length ? { remove: [m.id] } : { models: (source.peek()?.models ?? []).map((x) => x.id).filter((id) => id !== m.id) })
  }
  const isFirst = (/** @type {Listed} */ m) => list.value?.primaryProvider === m.provider && list.value.primaryModel === m.id
  return h('div', { ref: (/** @type {any} */ x) => { el = x } },
    h('div.set-h', search({ value: query, label: 'Search the models', focus: !own, ondown: () => intoList(el.querySelector('.grid')) }), h('span.grow'), h('span.muted.num.count', () => (source.value ? `${number(source.value.models.length)} models` : '')),
      when(() => own && own().models.length > 0, () => button({ title: 'Offer all of them', run: () => { all.run(/** @type {() => Provider} */ (own)().name) } }, { kind: 'ghost', action: all })),
      button({ title: 'Ask again', run: () => again.update((n) => n + 1) }, { kind: 'ghost', disabled: () => source.busy })), outcome(set), outcome(all),
    show(source, (now) => [
      () => now().notes.map((n) => h('div.pad', note('warn', n))),
      table({
        label: 'Models', items: () => { const q = asked.value ?? ''; return q ? now().models.filter((m) => fits(m, q)) : now().models }, key: (m) => nameOf(m.provider, m.id), group: own ? undefined : (m) => m.providerTitle,
        open: (m) => modelSheet(m, list),
        columns: [
          { title: 'Model', class: 'name', cell: (m) => [h('span.clip.cell', () => m().title || m().id), () => (isFirst(m()) ? [' ', tag('answers first', { ice: true })] : null), () => (of(m())?.defaultModel === m().id && !isFirst(m()) ? [' ', tag('default')] : null), () => (m().note ? [' ', tag(m().note)] : null), () => (m().deprecated ? [' ', st('warn', 'retired soon')] : null), () => (m().limitedUntil ? [' ', st('warn', `at its limit until ${moment(m().limitedUntil)}`)] : null)] },
          { title: 'Reads', right: true, width: '90px', cell: (m) => () => (m().context ? short(m().context) : '') },
          { title: 'Writes', right: true, wide: true, width: '90px', cell: (m) => () => (m().maxOutput ? short(m().maxOutput) : '') },
          { title: '$ in', right: true, wide: true, width: '90px', cell: (m) => () => price(m().inputPrice) },
          { title: '$ out', right: true, wide: true, width: '90px', cell: (m) => () => price(m().outputPrice) },
          { title: 'It can', wide: true, class: 'desc', cell: (m) => h('span.clip.cell', () => m().abilities) },
          ...(own ? [{ title: 'Offered', right: true, width: '80px', cell: (/** @type {() => Listed} */ m) => toggle({ label: `Offer ${untrack(m).id}`, bare: true, on: () => offered(m()), run: (/** @type {boolean} */ on) => turn(m(), on), disabled: () => set.pending.value }) }] : []),
        ],
        empty: () => (untrack(() => query.value) ? empty('No model has that in it', null, button({ title: 'Clear the search', run: () => { query.value = '' } })) : empty('No models', 'A provider that is ready lists its models here.', button({ title: 'Ask again', run: () => again.update((n) => n + 1) }))),
      })], { what: 'The models' }))
}

/** What is known about a model and what can be done with it. @param {Listed} m @param {Providers} list */
export function modelSheet(m, list) {
  dialog(m.title || m.id, (close) => {
    const first = primary(() => list.reload()), guard = guards(), chain = fallbacks()
    const name = nameOf(m.provider, m.id)
    const p = () => list.value?.providers.find((x) => x.name === m.provider)
    const standard = act('Set the default of the provider', (/** @type {string} */ model) => ProviderService.SetDefaultModel({ provider: m.provider, model }), () => { list.reload(); return did() })
    const load = act('Load the model', () => ProviderService.Load({ provider: m.provider, model: m.id }), (a) => { job.value = a.job; return did() })
    const unload = act('Unload the model', () => ProviderService.Unload({ provider: m.provider, model: m.id }), (a) => did(a.said))
    const job = signal(/** @type {import('../gen/runner.js').Job | null} */ (null))
    const followed = live(() => (job.value ? RunnerService.FollowJob({ owner: job.value.owner, id: job.value.id }) : null), { complete: () => true, name: 'Loading the model' })
    const isFirst = () => list.value?.primaryProvider === m.provider && list.value.primaryModel === m.id
    const onRoute = () => !!chain.source.value?.includes(name)
    const about = computed(() => /** @type {[string, any][]} */ ([
      ['Name', m.id], ['Also known as', m.canonical], ['Provider', m.providerTitle], ['Reads at once', m.context ? `${number(m.context)} tokens` : ''], ['Writes at most', m.maxOutput ? `${number(m.maxOutput)} tokens` : ''],
      ['Price', m.inputPrice && m.outputPrice ? `${price(m.inputPrice)} in and ${price(m.outputPrice)} out for a million tokens${m.cacheReadPrice ? `, ${price(m.cacheReadPrice)} from the cache` : ''}` : 'not known'], ['It can', m.abilities], ['Effort', m.efforts.join(', ')], ['Speeds', m.speeds.join(', ')],
      ['Your data', m.trains ? 'Its maker may train on what you send' : ''], ['At its limit until', m.limitedUntil ? moment(m.limitedUntil) : ''], ['State', m.deprecated ? 'Its provider retires it' : '']]))
    return h('div.confirm', m.description ? h('p.prose', m.description) : null, kv(() => about.value),
      h('div.row.acts',
        button({ title: 'Answer first', run: () => { first.use(m.provider, m.id) } }, { kind: 'go', focus: true, disabled: () => isFirst() || first.pending(), label: () => (isFirst() ? 'It answers first' : 'Let it answer first') }),
        button({ title: 'Add to the route', run: async () => { if (!untrack(onRoute) && (await guard.ok(m.provider, m.id, FALLBACKS)) !== null) chain.set((now) => [...now, name]) } }, { disabled: () => isFirst() || onRoute() || chain.source.value === undefined, label: () => (onRoute() ? 'On the route' : 'Try it when others fail') }),
        button({ title: 'Default of its provider', run: () => { standard.run(p()?.defaultModel === m.id ? '' : m.id) } }, { action: standard, label: () => (p()?.defaultModel === m.id ? 'No longer the default' : 'Default of its provider') }),
        button({ title: 'Limits and timeouts', run: () => { close(); editLimit({ provider: m.provider, title: m.providerTitle, model: m.id, list }) } }),
        when(() => p()?.loads, () => [button({ title: 'Load it', run: () => { load.run() } }, { action: load }), button({ title: 'Unload it', run: () => { unload.run() } }, { action: unload })])),
      when(() => job.value, () => jobCard(() => followed.value ?? /** @type {import('../gen/runner.js').Job} */ (job.value))),
      outcome(first.guard.look), outcome(first.guard.allow), outcome(first.save), outcome(guard.look), outcome(guard.allow), outcome(chain.save), outcome(standard), outcome(load), outcome(unload))
  }, { wide: true })
}
