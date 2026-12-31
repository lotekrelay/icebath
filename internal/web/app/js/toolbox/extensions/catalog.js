// The catalog of extensions, and whether the program an extension drives is on the server's computer before it is installed.

import { h, when } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { ExtensionService } from '../../gen/extensions.js'
import { load } from '../../link/load.js'
import { choices, search, segments } from '../../ui/fields.js'
import { browse, commandButtons, intoList } from '../../ui/list.js'
import { button, empty, facts, kv, label, note, show, st, tag } from '../../ui/parts.js'
import { reviewExtension } from './review.js'
import { known, outside } from './shared.js'

/** @typedef {import('../../gen/extensions.js').Entry} Entry */
/** @typedef {import('../../gen/extensions.js').Presence} Presence */

/** @param {Presence} p @returns {[import('../../ui/parts.js').Mark, string]} */
const presence = (p) => (p.state === 'present' ? ['ok', 'its program is here'] : p.state === 'missing_app' ? ['warn', 'its program is missing'] : p.state === 'app_not_running' ? ['warn', 'its program does not run'] : ['off', 'whether its program is here is not known'])

/** @param {import('../../shell/registry.js').Visit} visit @param {(name: string) => void} installed */
export function catalog(visit, installed) {
  const query = visit.param('q'), kind = visit.param('kind'), under = visit.param('under'), chosen = visit.param('entry')
  const fresh = signal(false)
  const list = load(() => ExtensionService.Catalog({ fresh: fresh.value }), { name: 'The catalog' })
  const picks = load(() => (kind.value === 'picked' ? ExtensionService.Onboarding({}) : null), { name: 'The picks for new users' })
  const looked = settled(() => chosen.value, 300)
  // Installing or removing one changes what the catalog says of it.
  let was = ''
  effect(() => { const names = (known().value?.extensions ?? []).map((e) => e.name).join(' '); if (names !== was && was) list.reload(); was = names || ' ' })
  const rows = computed(() => {
    const words = query.value.trim().toLowerCase()
    return (list.value?.entries ?? []).filter((e) => (!words || [e.name, e.title, e.description, e.category, ...e.tags].join(' ').toLowerCase().includes(words)) && (!under.value || e.category === under.value)
      && (kind.value !== 'installed' || e.installed) && (kind.value !== 'picked' || (picks.value ? picks.value.entries.some((p) => p.name === e.name) : e.onboarding)))
  })
  const commands = (/** @type {Entry} */ e) => [{ title: e.installed ? 'Look at it again' : 'Look at it and install', key: 'i', when: () => !e.problem, run: () => reviewExtension({ source: e.name, title: e.title, done: installed }) }]
  /** @type {HTMLElement} */
  let el
  return h('div.tabfill', { ref: (/** @type {any} */ x) => { el = x } }, show(list, (now) => [
    h('div.set-h.filters', search({ value: query, label: 'Search the catalog', focus: true, ondown: () => intoList(el) }), segments({ label: 'Which ones', value: kind, options: [{ value: '', title: 'All' }, { value: 'picked', title: 'Picked for new users' }, { value: 'installed', title: 'Installed' }] }),
      choices({ value: under, label: 'Category', options: () => [{ value: '', title: 'Every category' }, ...[...new Set(now().entries.map((e) => e.category))].filter(Boolean).map((c) => ({ value: c, title: c }))] }), h('span.grow'),
      button({ title: 'Ask for the newest list', run: () => { if (fresh.peek()) list.reload(); else fresh.value = true } }, { small: true, disabled: () => list.busy })),
    () => (now().error ? note('warn', now().error, ' ', h('button.link', { type: 'button', onclick: () => list.reload() }, 'Try again')) : null),
    when(() => picks.error, () => show(picks, () => null, { what: 'The picks for new users' })),
    browse({
      label: 'Catalog', items: () => rows.value, key: (e) => e.name, chosen, commands,
      row: (e) => [h('b.clip', () => e().title), st(() => (e().installed ? 'ok' : e().problem ? 'off' : 'on'), () => (e().installed ? 'installed' : e().problem ? 'not here' : e().tier || 'available')), h('span.muted.clip', () => e().description)],
      detail: (e) => entry(e, () => !chosen.value || looked.value === e().name, () => commands(e())),
      empty: () => (query.value || kind.value || under.value ? empty('Nothing in the catalog fits that', null, button({ title: 'Show everything', run: () => { query.value = ''; kind.value = ''; under.value = '' } }))
        : empty('The catalog is empty', now().error ? 'It could not be fetched, and no earlier one is kept.' : 'It lists no extension. You can install one from a repository or a folder.', button({ title: 'Install from a source', run: () => reviewExtension({ done: installed }) }))) }),
    when(() => now().removed.length > 0, () => h('details.pad.gone-list', h('summary', () => `${now().removed.length} taken out of the catalog`), kv(() => now().removed.map((r) => [r.name, [r.reason, r.date].filter(Boolean).join(', ')])))),
  ], { what: 'The catalog' }))
}

/** @param {() => Entry} e @param {() => boolean} wanted @param {() => import('../../core/keys.js').Command[]} commands */
function entry(e, wanted, commands) {
  const once = signal(false)
  effect(() => { if (wanted()) once.value = true })
  const { name } = untrack(e)
  const there = load(() => (once.value ? ExtensionService.Presence({ names: [name] }) : null), { name: 'Whether its program is here' })
  return h('div.scroll', h('div.dh', h('div.row', h('h2', () => e().title), st(() => (e().installed ? 'ok' : 'off'), () => (e().installed ? 'installed' : 'not installed')), () => (e().default ? tag('installed by default') : null), () => (e().onboarding ? tag('picked for new users', { ice: true }) : null)), h('p.help', () => e().description)),
    facts([['Version', () => e().version || 'not given'], ['Listed under', () => e().category || 'nothing'], ['Tier', () => e().tier || 'not given'], ['License', () => e().license || 'not given'], ['Runs on', () => e().platforms.join(', ') || 'every system']]),
    h('div.inset', () => (e().problem ? note('warn', e().problem) : null), () => (e().disclosure ? note('warn', h('strong', 'What it sends. '), e().disclosure) : null), commandButtons(commands, { go: true })),
    h('div.pad.stack', show(there, (now) => { const p = () => now().entries[0]; return when(p, () => h('div.row', st(() => presence(p())[0], () => presence(p())[1]), h('span.help', () => p().sentence))) }, { loading: () => st('run', 'Looking for its program'), what: 'Whether its program is here' }),
      kv(() => [['Tools', e().tools.join(', ')], ['Hooks', e().hooks.join(', ')], ['Needs', e().needs.join(', ')], ['Repository', outside(e().repo)], ['Documentation', outside(e().docs)]]),
      () => (e().issues.length ? [label('Known issues'), h('ul.grants', e().issues.map((i) => h('li', i)))] : null), () => (e().tags.length ? h('div.row.wrap', e().tags.map((t) => tag(t))) : null)))
}
