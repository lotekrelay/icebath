// Looking for skills in the hub: every registry page by page, or a search in them, with what a skill says before it is installed.

import { choose, h, when } from '../../core/dom.js'
import { settled } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { SkillsService } from '../../gen/plugins_skills.js'
import { live } from '../../link/live.js'
import { load } from '../../link/load.js'
import { choices, search } from '../../ui/fields.js'
import { browse, commandButtons, intoList } from '../../ui/list.js'
import { button, empty, facts, note, show, st, tag } from '../../ui/parts.js'
import { installSkill } from './install.js'
import { known, log, skillText, some } from './shared.js'

/** @typedef {import('../../gen/plugins_skills.js').HubSkill} HubSkill */
/** @typedef {import('../../gen/plugins_skills.js').SourceCount} SourceCount */
/** @typedef {{ answered: SourceCount[], page: import('../../gen/plugins_skills.js').BrowsePage | null }} Found */

const PER_PAGE = 50

/** @param {import('../../shell/registry.js').Visit} visit */
export function hub(visit) {
  const query = visit.param('find'), source = visit.param('from'), page = visit.param('page'), chosen = visit.param('hub')
  const asked = settled(() => query.value.trim(), 350)
  const searching = () => !!asked.value
  const hits = load(() => (asked.value ? SkillsService.Search({ query: asked.value, source: source.value || 'all', limit: 100 }) : null), { name: 'The search in the hub' })
  const pages = live(() => (asked.value ? null : SkillsService.Browse({ page: Number(page.value) || 1, size: PER_PAGE, source: source.value || 'all' })), {
    start: () => /** @type {Found} */ ({ answered: [], page: null }), take: (held, m) => ({ answered: m.answered ? [...held.answered, m.answered] : held.answered, page: m.page ?? held.page }), complete: (held) => !!held.page, name: 'The hub' })
  /** Every registry that answered once, for the list to pick from. The names are the server's. */
  const seen = signal(/** @type {string[]} */ ([]))
  effect(() => {
    const now = [...(pages.value?.page?.counts ?? []), ...(pages.value?.answered ?? [])].map((c) => c.source).concat((hits.value?.skills ?? []).map((s) => s.source), source.value || [])
    untrack(() => { const all = [...new Set([...seen.peek(), ...now])].sort(); if (all.length !== seen.peek().length) seen.value = all })
  })
  const key = (/** @type {HubSkill} */ s) => `${s.source} ${s.identifier}`
  /** One registry may list a skill twice. @param {HubSkill[]} all */
  const once = (all) => [...new Map(all.map((s) => [key(s), s])).values()]
  const again = () => { known().reload(); hits.reload(); pages.reload() }
  const install = (/** @type {HubSkill} */ s) => installSkill({ identifier: s.identifier, source: s.source, name: s.name, installed: again })
  const commands = (/** @type {HubSkill} */ s) => [{ title: s.installed ? 'Install it again' : 'Install it', key: 'i', run: () => install(s) }]
  /** What was looked at last. A skill the arrows only pass is not fetched. */
  const looked = settled(() => chosen.value, 400)
  /** @type {HTMLElement} */
  let el
  const turn = (/** @type {number} */ by) => { page.value = String((Number(page.value) || 1) + by); chosen.value = '' }
  const list = (/** @type {() => HubSkill[]} */ items, /** @type {() => any} */ nothing) => browse({
    label: 'Skills in the hub', items, key, chosen, commands, empty: nothing,
    row: (s) => [h('b.clip', () => s().name), st(() => (s().installed ? 'ok' : s().trust === 'community' ? 'off' : 'on'), () => (s().installed ? 'installed' : s().trust)), h('span.muted.clip', () => s().description || s().repo || s().identifier)],
    detail: (s) => skill(s, () => !chosen.value || looked.value === key(s()), () => commands(s())) })
  return h('div.tabfill', { ref: (/** @type {any} */ x) => { el = x } },
    h('div.set-h.filters', search({ value: { get value() { return query.value }, set value(v) { query.value = v; page.value = ''; chosen.value = '' } }, label: 'Search the hub', focus: true, ondown: () => intoList(el) }),
      choices({ value: { get value() { return source.value }, set value(v) { source.value = v; page.value = ''; chosen.value = '' } }, label: 'Registry', options: () => [{ value: '', title: 'Every registry' }, ...seen.value.map((s) => ({ value: s, title: s }))] }),
      h('span.grow'),
      when(() => !searching() && pages.value?.page?.pages, () => { const p = () => pages.value?.page; return h('span.row', h('span.help.num', () => (p()?.total ? `${p()?.start} to ${(p()?.start ?? 0) + (p()?.skills.length ?? 0) - 1} of ${p()?.total}` : '')),
        button({ title: 'Back', run: () => turn(-1) }, { small: true, disabled: () => (p()?.page ?? 1) <= 1 }), button({ title: 'Next', run: () => turn(1) }, { small: true, disabled: () => (p()?.page ?? 1) >= (p()?.pages ?? 1) })) }),
      button({ title: 'Ask again', run: again }, { small: true })),
    () => { const late = !searching() ? pages.value?.page?.timedOut ?? [] : []; return late.length ? note('warn', `${late.join(', ')} did not answer in time, so what ${late.length === 1 ? 'it has' : 'they have'} is missing here.`) : null },
    choose(searching, (on) => (on
      ? show(hits, (now) => list(() => once(now().skills), () => empty('No registry has a skill like that', 'Other words may find it. A skill on GitHub or at an address of its own can be installed directly.', button({ title: 'Install from an address', run: () => installSkill({ installed: again }) }))), { what: 'The search in the hub' })
      : show(pages, (now) => choose(() => !!now().page, (there) => (there ? list(() => once(now().page?.skills ?? []), () => empty('The hub has nothing to show', answeredNone(now()), button({ title: 'Ask again', run: () => pages.reload() }), button({ title: 'Install from an address', run: () => installSkill({ installed: again }) })))
        : h('div.pad.stack', st('run', 'Asking the registries'), () => now().answered.map((c) => h('p.help', `${c.source}: ${some(c.count, 'skill')}`))))), { what: 'The hub' }))))
}

/** @param {Found} found */
const answeredNone = (found) => (found.page?.timedOut.length ? 'The registries that hold the most did not answer.' : 'No registry answered with a skill. The server may have no way to the internet.')

/** @param {() => HubSkill} s @param {() => boolean} wanted @param {() => import('../../core/keys.js').Command[]} commands */
function skill(s, wanted, commands) {
  /** @typedef {{ lines: import('./shared.js').Line[], done: boolean, preview: string, found: boolean }} Look */
  const identifier = untrack(s).identifier
  const once = signal(false)
  effect(() => { if (wanted()) once.value = true })
  const look = live(() => (once.value ? SkillsService.Inspect({ identifier }) : null), {
    start: () => /** @type {Look} */ ({ lines: [], done: false, preview: '', found: false }), complete: (held) => held.done, name: 'The preview',
    take: (held, m) => ({ lines: m.line ? [...held.lines, m.line] : held.lines, done: m.done, preview: m.preview, found: !!m.skill }) })
  const site = computed(() => (s().repo ? `https://github.com/${s().repo}` : ''))
  return h('div.scroll', h('div.dh', h('div.row', h('h2', () => s().name), st(() => (s().installed ? 'ok' : 'off'), () => (s().installed ? 'installed' : 'not installed'))), h('p.help', () => s().description)),
    facts([['Registry', () => s().label || s().source], ['Trust', () => s().trust], ['Listed under', () => s().category || 'nothing'], ['Repository', () => (site.value ? h('a', { href: site.value, target: '_blank', rel: 'noopener noreferrer' }, s().repo) : 'none')]]),
    h('div.inset', h('p.help', h('code', () => s().identifier))),
    h('div.inset', commandButtons(commands, { go: true })),
    () => (s().tags.length ? h('div.row.inset.wrap', s().tags.map((t) => tag(t))) : null),
    () => (s().details.length ? h('ul.inset.help', s().details.map((d) => h('li', d))) : null),
    h('div.pad', show(look, (now) => choose(() => (now().preview ? 'text' : now().done ? 'none' : 'wait'), (at) => (at === 'text' ? skillText(now().preview) : at === 'wait' ? st('run', 'Reading what it says') : h('div.stack', h('p.help', 'It could not be read before the install.'), log(() => now().lines, 'What the registries said')))), { what: 'The preview' })))
}
