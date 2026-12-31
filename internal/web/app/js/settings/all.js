// The settings that are at home on no other page, a search and two views over every setting of the server, and all of them as a form, as the files it is kept in, and as the variables it reads.

import { choose, h, when } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { address } from '../core/router.js'
import { ConfigService } from '../gen/config.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { finding, sendOn, settingList } from '../settingsform/form.js'
import { homeOf, settingAt } from '../settingsform/home.js'
import { schema } from '../settingsform/schema.js'
import { layout, pageHead } from '../shell/layout.js'
import { settingLink } from '../shell/nav.js'
import { search, segments } from '../ui/fields.js'
import { intoList } from '../ui/list.js'
import { button, empty, note, outcome, show } from '../ui/parts.js'
import { files } from './files.js'
import { side } from './side.js'
import { variables } from './variables.js'

/** @param {import('../shell/registry.js').Visit} visit */
export function allSettings(visit) {
  const { source, byArea, sections, listed, byKey, broken, check } = schema()
  /** What of an area is at home here. @param {string} key */
  const own = (key) => (byArea.value.get(key) ?? []).filter((s) => homeOf(s.key) === visit.page)
  const face = visit.param('view', 'form'), only = visit.param('show', 'all'), query = visit.param('q')
  const first = () => source.value?.sections.find((s) => (s.area || !s.parent) && own(s.key).length)?.key ?? ''
  const area = computed(() => (own(visit.item.value).length ? visit.item.value : first()))
  const section = () => sections.value.get(area.value)

  // A link names a setting or a section. The area it is in opens first, then its row.
  const linked = visit.param('setting')
  sendOn(visit)
  const target = signal('')
  effect(() => {
    const key = linked.value
    if (!key || !source.value) return
    untrack(() => {
      const at = settingAt(key), s = byKey.value.get(at)
      if (s && homeOf(at) !== visit.page) return
      const area = s ? sections.value.get(s.place)?.areaOf || s.place : ''
      linked.value = ''
      face.value = 'form'
      only.value = 'all'
      query.value = ''
      if (s) visit.item.value = area
      else query.value = key
      target.value = at
    })
  })

  const found = finding(() => query.value)
  const wide = () => found.active() || only.value !== 'all'
  const shown = computed(() => {
    let all = wide() ? listed.value : own(area.value)
    if (only.value === 'changed') all = all.filter((s) => s.changed)
    if (only.value === 'fix') all = all.filter(broken)
    if (!found.active()) return all
    const by = new Map(all.map((s) => [s.key, s]))
    return found.keys.value.flatMap((k) => by.get(k) ?? [])
  })
  const missing = () => check.value?.required.filter((v) => !v.set).length ?? 0
  const faults = () => listed.value.filter(broken).length + (check.value?.diagnostics.length ?? 0) + (check.value?.strays.length ?? 0)
  const title = () => (face.value === 'files' ? 'Files' : face.value === 'variables' ? 'Variables' : found.active() ? 'Search' : only.value === 'changed' ? 'Changed' : only.value === 'fix' ? 'Needs fixing' : section()?.title ?? '')
  const about = () => (face.value === 'files' ? 'The same settings as they are kept' : face.value === 'variables' ? 'Keys and passwords from the environment' : wide() ? 'in every group' : section()?.description ?? '')
  /** The settings of the area that are at home on other pages, one of each page. */
  const elsewhere = () => (wide() ? [] : [...new Map((byArea.value.get(area.value) ?? []).filter((s) => homeOf(s.key) !== visit.page).map((s) => [homeOf(s.key), s])).entries()])

  /** @type {HTMLElement} */
  let el
  const form = () => {
    const list = settingList({
      page: visit.page, settings: () => shown.value, wide, query: () => query.value, target, filter: () => [area.value, only.value, query.value], focus: true, label: 'Settings',
      empty: () => untrack(() => (found.active() ? empty(`No setting has “${query.value}” in it`, 'Titles, descriptions, choices, keys and variables were searched in every group.', button({ title: 'Clear the search', run: () => { query.value = '' } }))
        : only.value === 'changed' ? empty('Everything is at its default', 'What you change is listed here, from every group.') : only.value === 'fix' ? (faults() ? null : empty('Nothing needs fixing', 'Values the server cannot use and variables that are missing are listed here.')) : empty('No settings here'))),
    })
    return [
      h('div.set-h', search({ value: query, label: 'Search every setting', placeholder: `Search ${untrack(() => listed.value.length).toLocaleString()} settings`, ondown: () => intoList(el) }),
        segments({ label: 'Which settings', value: only, options: () => [
          { value: 'all', title: 'All' }, { value: 'changed', title: 'Changed', count: () => listed.value.filter((s) => s.changed).length || null },
          { value: 'fix', title: 'Needs fixing', bad: true, count: () => faults() || null }] }),
        h('span.grow'), h('span.muted.num.count', () => (wide() ? `${shown.value.length.toLocaleString()} of ${listed.value.length.toLocaleString()}` : `${shown.value.length.toLocaleString()} settings, ${shown.value.filter((s) => s.changed).length} changed`))),
      h('div.scroll', { ref: (/** @type {any} */ x) => { el = x } }, when(() => only.value === 'fix' && !found.active(), () => findings(missing)),
        () => (found.active() && found.source.error ? h('div.pad', note('warn', found.source.error.message)) : null), list.view,
        () => { const more = elsewhere(); return more.length ? h('p.help.pad', 'More of this is on ', more.map(([page, s], i) => [i ? ', ' : '', h('a', { href: settingLink(s.key) }, page?.title)]), '.') : null }),
    ]
  }

  return layout({
    sideLabel: 'Groups of settings', side: side(() => (wide() || face.value !== 'form' ? '' : area.value), visit.page.id),
    head: pageHead({
      title, up: () => [{ title: 'Settings', href: address('general') }], about,
      actions: segments({ label: 'How to show them', value: face, options: [{ value: 'form', title: 'Form' }, { value: 'files', title: 'YAML' }, { value: 'variables', title: 'Variables' }] }),
    }),
    main: choose(() => face.value, (now) => (now === 'files' ? files(visit) : now === 'variables' ? variables(visit) : show(source, form, { what: 'The settings' }))),
  })
}

/** What the server's check found beside single settings. @param {() => number} missing */
function findings(missing) {
  const { check } = schema()
  const drop = act('Remove the unused key', (/** @type {string} */ key) => ConfigService.Unset({ key }), (a) => { check.reload(); return did(a.note || (a.found ? `Removed from ${a.destination}.` : 'It was gone already.')) })
  return show(check, (now) => h('div.findings',
    () => now().diagnostics.map((line) => note('warn', line)),
    () => (now().strays.length ? h('div.strays', h('p.help', 'The profile keeps these values, and nothing reads them.'), now().strays.map((key) => h('div.row', h('code', key), button({ title: 'Remove', run: () => { drop.run(key) } }, { small: true, action: drop })))) : null),
    () => (missing() ? note('need', `${missing()} ${missing() === 1 ? 'variable that a setting names has' : 'variables that settings name have'} no value. `, h('a', { href: address('general', '', { view: 'variables' }) }, 'Set them')) : null), outcome(drop)), { what: 'The check of the settings' })
}
