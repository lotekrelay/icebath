// The settings form: any set of the server's sections as rows with editors. The Settings place shows all of them, and every other page shows
// the ones it owns as its Settings tab:
//
//   tabs({ ..., options: () => [..., { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }] })
//
// Which ones a page owns is decided in one place, home.js.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { enter } from '../core/rows.js'
import { ConfigService, HitKind } from '../gen/config.js'
import { load } from '../link/load.js'
import { intoList, growing } from '../ui/list.js'
import { search } from '../ui/fields.js'
import { button, empty, show } from '../ui/parts.js'
import { openSetting } from '../shell/nav.js'
import { homeOf, settingAt, settingsOf, under } from './home.js'
import { awayRow, settingRow } from './row.js'
import { followShown, schema } from './schema.js'

/** @typedef {import('./schema.js').Setting} Setting */
/** @typedef {import('../core/dom.js').Child} Child */

/**
 * Searches with the server, which knows the words of every section, choice and variable. It keeps the server's order.
 * @param {() => string} query
 */
export function finding(query) {
  const asked = settled(() => query().trim(), 160)
  const source = load(() => (asked.value ? ConfigService.Find({ query: asked.value }) : null), { name: 'The search in the settings' })
  const keys = computed(() => {
    const { byKey, sections } = schema()
    const out = new Set()
    for (const hit of source.value?.hits ?? []) {
      if (hit.kind === HitKind.SETTING && byKey.value.has(hit.key)) out.add(hit.key)
      // A section that was found stands for the settings in it, after the ones found themselves.
    }
    for (const hit of source.value?.hits ?? []) if (hit.kind === HitKind.SECTION && sections.value.has(hit.key)) for (const s of under([hit.key])) out.add(s.key)
    return /** @type {string[]} */ ([...out])
  })
  return { source, keys, active: () => query().trim() !== '' }
}

/**
 * Rows for a list of settings under the headings of their sections. The row of target opens and gets the focus.
 * @param {{ page: import('../shell/registry.js').Page, settings: () => Setting[], wide?: () => boolean, query?: () => string, target?: { value: string }, filter?: () => unknown, empty?: () => Child, label?: string, focus?: boolean }} o wide puts them under the headings
 *   of their areas, for a list from every group. page is the page the list is on: a setting at home on another one is a link to it there. The list starts over at
 *   its top when what filter gives changes.
 */
export function settingList({ page, settings, wide = () => false, query, target, filter = () => '', empty: nothing = () => empty('No settings here'), label = 'Settings', focus }) {
  const { sections, byKey } = schema()
  const { some, end, reach, reset } = growing(settings, 80)
  followShown(() => some.value)
  /** Which rows are open, kept while the list around them changes. @type {Map<string, import('../core/signal.js').Signal<boolean>>} */
  const open = new Map()
  const opened = (/** @type {string} */ key) => { const now = open.get(key) ?? signal(false); open.set(key, now); return now }
  /** @returns {{ k: string, title?: string, about?: string, key?: string }[]} */
  const lines = () => {
    const areas = wide()
    /** The section a setting is listed with: the one its own joins, where that is at home here too. @param {Setting} s */
    const placeOf = (s) => sections.value.get(areas || homeOf(s.place) === homeOf(s.key) ? s.place : s.section)
    // The page's own title stands over the settings of its one area. A page with several has a heading for each.
    const several = new Set(settings().map((s) => placeOf(s)?.areaOf || placeOf(s)?.key)).size > 1
    let last = ''
    return some.value.flatMap((s) => {
      const section = placeOf(s), area = sections.value.get(section?.areaOf ?? '')
      const at = areas ? area ?? section : section
      const line = { k: s.key, key: s.key }
      if (!at || at.key === last) return [line]
      last = at.key
      if (!areas && at.area && !several) return [line]
      return [{ k: `section ${at.key} ${s.key}`, title: [...(areas ? [] : at.trail.slice(1)), at.title].join(' / '), about: at.description }, line]
    })
  }
  /** @type {HTMLElement} */
  let el
  let was = ''
  // One effect does both, because starting over after the row of a link was brought in would take it away again.
  effect(() => {
    const now = JSON.stringify(filter()), key = target?.value ?? '', all = settings()
    untrack(() => {
      if (now !== was) { was = now; reset(); if (!key && el?.parentElement) el.parentElement.scrollTop = 0 }
      const i = key ? all.findIndex((s) => s.key === key) : -1
      if (!target || i < 0) return
      reach(i)
      opened(key).value = true
      target.value = ''
      setTimeout(() => {
        const row = /** @type {HTMLElement | null} */ (el?.querySelector(`[data-key="${CSS.escape(key)}"] > .l`))
        if (!row) return
        row.scrollIntoView({ block: 'center' })
        enter(row)
      })
    })
  })
  return {
    view: h('div.setlist', { ref: (/** @type {any} */ x) => { el = x }, 'data-rows': '', 'aria-label': label, role: 'group', 'data-focus': focus },
      each(lines, (l) => l.k, (l) => {
        const { key, title } = l.peek()
        if (!key) return h('div.sub', h('h2', title), h('span.help.clip', () => l.value.about))
        let last = /** @type {Setting} */ (byKey.peek().get(key))
        const setting = () => (last = byKey.value.get(key) ?? last)
        return homeOf(key) === page ? settingRow(setting, { open: opened(key), query }) : awayRow(setting, { query })
      }, nothing), end),
  }
}

/**
 * The settings a page is the home of, complete. visit.param('setting') opens one of them, which is where a link to a setting leads.
 * @param {{ visit: import('../shell/registry.js').Visit, sections?: string[] }} o sections narrows them to those under some sections or keys of the page's areas,
 *   for a page that shows its settings in parts.
 */
export function settingsForm({ visit, sections }) {
  const { source } = schema()
  const query = signal('')
  return show(source, () => {
    const mine = computed(() => settingsOf(visit.page, sections))
    const found = finding(() => query.value)
    const target = visit.param('setting')
    sendOn(visit)
    /** @type {HTMLElement} */
    let el
    const list = settingList({
      page: visit.page, settings: () => (found.active() ? found.keys.value.flatMap((k) => mine.value.filter((s) => s.key === k)) : mine.value), query: () => query.value,
      target: { get value() { return target.value && settingAt(target.value) }, set value(v) { target.value = v } },
      empty: () => (untrack(found.active) ? empty(`No setting here has “${query.peek()}” in it`, null, button({ title: 'Clear the search', run: () => { query.value = '' } })) : empty('No settings here')),
    })
    return h('div.setform', { ref: (/** @type {any} */ x) => { el = x } },
      when(() => mine.value.length > 12, () => h('div.set-h', search({ value: query, label: 'Search these settings', ondown: () => intoList(el) }), h('span.grow'), h('span.muted.num.count', () => `${mine.value.length} settings`))),
      list.view)
  }, { what: 'The settings' })
}

/**
 * Sends a link to a setting on to the page the setting is at home on, when it led to another one: an old address, or one that was made before the
 * settings were read. The page asks for it once it shows its settings. @param {import('../shell/registry.js').Visit} visit
 */
export function sendOn(visit) {
  const linked = visit.param('setting')
  effect(() => {
    const key = linked.value && settingAt(linked.value)
    if (!key || !visit.shown.value || homeOf(key) === visit.page) return
    untrack(() => { linked.value = ''; openSetting(key, { replace: true }) })
  })
}
