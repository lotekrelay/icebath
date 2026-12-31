// The page Web search: which service searches the web and which one reads pages, each apart, with the plan of a service and what it still needs.

import { h, when } from '../../core/dom.js'
import { Needs, Use, WebService } from '../../gen/plugins_web.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { openOutside } from '../../shell/nav.js'
import { tabs } from '../../ui/fields.js'
import { browse } from '../../ui/list.js'
import { button, empty, inline, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { acts, settingsPart } from '../browser/shared.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { signIn } from '../signin.js'

/** @typedef {import('../../gen/plugins_web.js').Backend} Backend */
/** @typedef {import('../../gen/plugins_web.js').Plan} Plan */

/** @param {import('../../shell/registry.js').Visit} visit */
export function webPage(visit) {
  return frame(visit, {
    about: 'Which services find and read web pages for the agent',
    main: tabs({ label: 'About web search', value: visit.param('tab', 'services'), options: () => [{ value: 'services', title: 'Services', view: () => services(visit) }, settingsTab(visit)] }),
  })
}

/** The choices that name no service: the best one that is set up, and the ones that take no key. /web takes the same words. */
const AUTO = 'auto', FREE = 'free'

/** What a service does now. @param {Backend} b */
const work = (b) => (b.searching && b.reading ? 'Searches and reads pages now' : b.searching ? 'Searches now' : b.reading ? 'Reads pages now' : '')
/** What a service can do. @param {Backend} b */
const can = (b) => (b.search && b.extract ? 'Searches and reads pages' : b.search ? 'Searches only' : b.extract ? 'Reads pages only' : 'Does neither')
/** @param {Backend} b */
const mark = (b) => (b.searching || b.reading ? 'on' : b.usable ? 'ok' : 'off')

/** @param {import('../../shell/registry.js').Visit} visit */
function services(visit) {
  const all = load(() => WebService.List({}), { name: 'The web services' })
  const choose = act('Choose the service', (/** @type {string} */ backend, /** @type {Use} */ use, /** @type {string} */ plan) => WebService.Choose({ backend, use, plan }), (a) => { all.reload(); return did(a.note) })
  /** @param {Backend} b @returns {import('../../core/keys.js').Command[]} */
  const commands = (b) => [
    { title: 'Use it for both', key: 'b', when: () => b.search && b.extract && !(b.searching && b.reading), run: () => { choose.run(b.name, Use.BOTH, '') } },
    { title: 'Use it to search', key: 'u', when: () => b.search && !b.searching, run: () => { choose.run(b.name, Use.SEARCH, '') } },
    { title: 'Use it to read pages', key: 'r', when: () => b.extract && !b.reading, run: () => { choose.run(b.name, Use.PAGES, '') } },
  ]
  return show(all, (now) => {
    const auto = () => !now().searchBackend && !now().extractBackend && (!now().backend || now().backend === AUTO)
    const free = () => !now().searchBackend && !now().extractBackend && now().backend === FREE
    return [
      h('div.set-h', st(() => (now().available ? 'ok' : 'warn'), () => now().serving), h('span.grow'),
        when(auto, () => h('span.muted', 'chosen by icebath')), when(free, () => h('span.muted', 'free services alone')),
        when(() => !free(), () => button({ title: 'Use free services alone', run: () => { choose.run(FREE, Use.BOTH, '') } }, { small: true, kind: 'ghost', action: choose })),
        when(() => !auto(), () => button({ title: 'Let icebath choose', run: () => { choose.run('', Use.BOTH, '') } }, { small: true, action: choose }))),
      outcome(choose),
      browse({
        label: 'Web services', items: () => now().backends, key: (b) => b.name, chosen: visit.item, focus: true, commands,
        row: (b) => [h('b.clip', () => b().title || b().name), st(() => mark(b()), () => b().state), h('span.muted.clip.o-wide', () => [work(b()) || can(b()), b().free ? 'free' : ''].filter(Boolean).join(', '))],
        detail: (b) => detail(b, commands, choose, all),
        empty: () => empty('No web service is known', 'An extension or a plugin can bring one.'),
      }),
    ]
  }, { what: 'The web services' })
}

/** @param {() => Backend} b @param {(b: Backend) => import('../../core/keys.js').Command[]} commands @param {import('../../link/act.js').Action<any, any>} choose @param {import('../../link/load.js').Source<any>} all */
function detail(b, commands, choose, all) {
  const { section, settings, plans } = b()
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => b().title || b().name), st(() => mark(b()), () => b().state)),
      acts(() => commands(b()).map((c) => ({ ...c, action: choose })))), h('p.help', () => b().description)),
    h('div.o-where-used', h('span', st(() => (b().searching ? 'on' : b().search ? 'off' : ''), () => (b().searching ? 'Searches the web now' : b().search ? 'Can search the web' : 'Cannot search the web'))),
      h('span', st(() => (b().reading ? 'on' : b().extract ? 'off' : ''), () => (b().reading ? 'Reads pages now' : b().extract ? 'Can read pages' : 'Cannot read pages'))),
      () => (b().rotating ? h('span.muted', 'Takes its turn among the free services') : null), () => (b().explicit ? h('span.muted', 'Only used when you choose it') : null)),
    h('div.scroll.pad.o-parts',
      plans.length ? h('section.o-part', label(plans.length > 1 ? 'Its plans' : 'Its plan'), h('div.o-plans', plans.map((p) => plan(b, p, choose, all)))) : null,
      settings.length || section ? settingsPart({ sections: section ? [section] : [], keys: settings }) : null),
  ]
}

/** @param {() => Backend} b @param {Plan} p @param {import('../../link/act.js').Action<any, any>} choose @param {import('../../link/load.js').Source<any>} all */
function plan(b, p, choose, all) {
  const pinned = () => p.tier !== '' && b().tier === p.tier
  const asks = p.needs !== Needs.NOTHING && p.needs !== Needs.UNSPECIFIED
  /** Where the thing that is asked for comes from. */
  const how = () => [p.prompt ? h('p.help', p.prompt) : null, p.link ? h('button.link', { type: 'button', onclick: () => openOutside(p.link) }, p.link) : null]
  const needs = p.needs === Needs.API_KEY ? 'Needs an API key' : p.needs === Needs.ADDRESS ? 'Needs the address of your server' : p.needs === Needs.SIGN_IN ? 'Needs a sign-in' : ''
  return h('div.o-plan', h('div.row.apart', h('div.row', h('b', p.title), p.badge ? tag(p.badge) : null, when(pinned, () => st('on', 'chosen'))),
    h('div.row', when(() => p.tier !== '' && !pinned(), () => button({ title: 'Use this plan', run: () => { choose.run(b().name, Use.UNSPECIFIED, p.tier) } }, { small: true, action: choose })),
      when(() => pinned(), () => button({ title: 'Let icebath choose the plan', run: () => { choose.run(b().name, Use.UNSPECIFIED, 'auto') } }, { small: true, kind: 'ghost', action: choose })),
      p.signIn ? button({ title: 'Sign in', run: async () => { if (await signIn(/** @type {any} */ ({ kind: 'provider_kind', name: p.signIn }))) all.reload() } }, { small: true }) : null)),
  p.description ? h('p.help', inline(p.description)) : null,
  when(() => asks && !b().ready, () => when(() => !b().usable, () => note('warn', h('strong', needs), how()), () => h('div', how()))))
}
