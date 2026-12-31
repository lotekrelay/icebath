// The left column of the Settings place: its other pages, then the server's own groups and areas with how many settings each has.

import { address } from '../core/router.js'
import { homeOf, settingAt } from '../settingsform/home.js'
import { schema } from '../settingsform/schema.js'
import { sideNav } from '../shell/layout.js'
import { settingLink } from '../shell/nav.js'
import { pageOf } from '../shell/registry.js'
import { show, skeleton } from '../ui/parts.js'

/** @param {() => string} area The area that shows, empty on the other pages. @param {string} page */
export function side(area, page) {
  const { source, byArea, sections } = schema()
  const pages = () => (pageOf(page)?.place.pages ?? []).filter((p) => p.id !== 'general').map((p) => ({ id: p.id, title: p.title, href: address(p.id), current: p.id === page, count: p.count?.()?.n, need: p.count?.()?.need }))
  const groups = () => {
    const all = source.value
    if (!all) return []
    const areas = all.sections.filter((s) => s.area || !s.parent)
    return all.groups.map((g) => ({
      title: g.title,
      items: areas.filter((s) => s.group === g.id && byArea.value.has(s.key)).map((s) => {
        const all = byArea.value.get(s.key) ?? [], own = all.filter((x) => homeOf(x.key)?.id === 'general')
        const title = sections.value.get(s.key)?.title ?? s.key
        // An area another page is the home of leads there.
        if (!own.length) return { id: s.key, title, href: settingLink(s.key) ?? '', count: all.length.toLocaleString(), changed: all.filter((x) => x.changed).length, away: homeOf(settingAt(s.key))?.title }
        return { id: s.key, title, href: address('general', s.key), current: page === 'general' && area() === s.key, count: own.length.toLocaleString(), changed: own.filter((x) => x.changed).length }
      }),
    })).filter((g) => g.items.length)
  }
  return [sideNav(() => [{ title: 'Set up', items: pages() }], 'Set up'), show(source, () => sideNav(groups, 'Groups of settings'), { loading: () => skeleton(12), what: 'The settings' })]
}
