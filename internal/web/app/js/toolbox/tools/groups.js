// The tools by what they are for: what each does, what it lacks, what it adds to every request, and turning it on and off.

import { h, when } from '../../core/dom.js'
import { computed } from '../../core/signal.js'
import { GroupManagement } from '../../gen/tools.js'
import { openTarget, settingLink } from '../../shell/nav.js'
import { search, toggle } from '../../ui/fields.js'
import { number, short } from '../../ui/format.js'
import { browse, intoList, table } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, facts, kv, label, meter, note, show, st, tag } from '../../ui/parts.js'
import { written } from '../parts.js'
import { tied } from '../tied.js'
import { turning } from './shared.js'

/** @typedef {import('../../gen/tools.js').Tool} Tool */
/** @typedef {import('../../gen/tools.js').Group} Group */
/** @typedef {import('./shared.js').Listing} Listing */

/** What tools add to every request. One that is off, or that is looked up when it is needed, adds nothing. @param {Tool[]} all */
const weight = (all) => all.reduce((n, t) => n + (t.disabled || t.search ? 0 : t.tokens), 0)
/** @param {Group} g @returns {import('../../ui/parts.js').Mark} */
const markOf = (g) => (g.blocked.length ? 'warn' : g.on ? 'ok' : 'off')

/** @param {import('../../shell/registry.js').Visit} visit @param {import('./shared.js').Source} list */
export function groupsPart(visit, list) {
  const query = visit.param('q'), turn = turning(list), went = tied([[turn, (_, __, at) => at]])
  const now = () => /** @type {Listing} */ (list.value)
  /** @type {HTMLElement} */
  let el
  const fits = (/** @type {Tool} */ t) => { const words = query.value.trim().toLowerCase(); return !words || `${t.name} ${t.title} ${t.about}`.toLowerCase().includes(words) }
  const of = (/** @type {string} */ title) => (list.value?.tools ?? []).filter((t) => t.group === title && fits(t))
  const rows = computed(() => (list.value?.groups ?? []).filter((g) => of(g.title).length || (!query.value.trim() && g.total === 0)))
  return show(list, () => h('div.w-fill', { ref: (/** @type {any} */ x) => { el = x } },
    () => now().problems.map((p) => h('div.w-pagesaid', note('warn', p))),
    h('div.set-h', search({ value: query, label: 'Filter tools', ondown: () => intoList(el.querySelector('.split')) }), h('span.grow'), h('span.muted.count', () => `${short(weight(now().tools))} tokens in every request`)),
    when(() => now().searching, () => h('div.w-pagesaid', st(() => (now().searching?.on ? 'on' : 'off'), () => (now().searching?.on ? 'Tool search is on' : 'Tool search is off')), h('span.help', () => ` ${now().searching?.about}`))),
    browse({
      label: 'Tool groups', items: () => rows.value, key: (g) => g.title, chosen: visit.item, focus: true,
      row: (g) => [h('b.clip', () => g().title), st(() => markOf(g()), () => g().managedState || g().state), h('span.muted.clip', () => g().note || `${short(weight(of(g().title)))} tokens`)],
      detail: (g) => group(g, now, of, turn, went),
      empty: () => empty('No tool has that in it', null, button({ title: 'Clear the filter', run: () => { query.value = '' } })),
    })), { what: 'The tools' })
}

/** @param {() => Group} g @param {() => Listing} now @param {(title: string) => Tool[]} of @param {import('../../link/act.js').Action<any, any>} turn @param {ReturnType<typeof tied>} went */
function group(g, now, of, turn, went) {
  const tools = () => of(g().title), inline = () => g().management !== GroupManagement.EXTERNAL
  const all = (/** @type {boolean} */ on) => { turn.run(tools().map((t) => t.name), on, g().title) }
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => g().title), st(() => markOf(g()), () => g().managedState || g().state)), when(inline, () => h('div.row', button({ title: 'Turn all on', run: () => all(true) }, { action: turn, disabled: () => tools().every((t) => !t.disabled) }), button({ title: 'Turn all off', run: () => all(false) }, { action: turn, disabled: () => tools().every((t) => t.disabled) })))),
      () => (g().managedNote ? h('p.help', g().managedNote) : null)),
    went.shown(g().title),
    () => { const share = weight(tools()), whole = weight(now().tools); return facts([['Tools', `${number(g().on)} of ${number(g().total)} on`], ['Adds to every request', h('span.row', `${number(share)} tokens`, whole ? h('span.w-weight', meter(() => [share / whole], `${number(share)} of ${number(whole)} tokens`, { small: true })) : null)]]) },
    () => (g().blocked.length ? h('div.pad', note('warn', h('strong', 'Turned on, and cannot run:'), g().blocked.map((b) => h('p', h('b', b.tool), `: ${b.why}`)))) : null),
    () => { const link = g().link, where = link && settingLink(link.configSection); return link ? h('div.pad.row', where ? h('a.btn.sm', { href: where }, link.label) : h('span.help', link.guidance), link.resourceId && link.slashCommand ? button({ title: `Open ${link.resourceId}`, run: () => { openTarget(link.slashCommand, `show ${link.resourceId}`) } }, { small: true }) : null) : null },
    () => (g().sectionRefs.length ? h('div.pad.row.w-cats', h('span.muted', 'Settings'), g().sectionRefs.map((s) => h('a', { href: settingLink(s.key) ?? '' }, s.title))) : null),
    h('div.scroll', table({
      label: `Tools of ${g().title}`, items: tools, key: (t) => t.name, open: (t) => tool(t),
      commands: (t) => (inline() ? [{ title: t.disabled ? `Turn ${t.title} on` : `Turn ${t.title} off`, key: 'Space', run: () => { turn.run([t.name], t.disabled, g().title) } }] : []),
      columns: [
        { title: 'On', width: '62px', cell: (t) => when(inline, () => toggle({ label: t().title, bare: true, tab: false, on: () => !t().disabled, run: (on) => { turn.run([t().name], on, g().title) }, disabled: () => turn.pending.value }), () => st(() => (t().disabled ? 'off' : 'ok'), () => (t().disabled ? 'off' : 'on'))) },
        { title: 'Tool', class: 'name', cell: (t) => h('div.w-two', () => t().title, h('div.muted.w-toolname', () => t().name)) },
        { title: 'What it does', class: 'desc', wide: true, cell: (t) => [h('span.w-lines', () => t().about), () => (t().lacks && !t().disabled ? h('p.e', t().lacks) : null)] },
        { title: '', wide: true, cell: (t) => () => (t().search ? tag('looked up', { title: t().search }) : null) },
        { title: 'Tokens', right: true, cell: (t) => () => number(t().tokens) },
      ],
    })),
  ]
}

/** Everything about one tool. @param {Tool} t */
function tool(t) {
  dialog(t.title, () => h('div.confirm', h('p.prose', t.about), kv([['Name', t.name], ['Toolset', t.toolset], ['State', t.disabled ? st('off', 'off') : t.available ? st('ok', 'can run') : st('warn', t.lacks || 'cannot run')], ['Adds to every request', `${number(t.tokens)} tokens`], ['Looked up when needed', t.search]]),
    label('What the model is told'), written(t.description)), { focus: 'self' })
}
