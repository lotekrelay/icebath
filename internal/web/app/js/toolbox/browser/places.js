// Where the agent's own browser runs: the server's computer, a cloud service, or a browser an extension brings.

import { h, when } from '../../core/dom.js'
import { BrowserService } from '../../gen/plugins_browser.js'
import { load } from '../../link/load.js'
import { openOutside } from '../../shell/nav.js'
import { browse } from '../../ui/list.js'
import { button, empty, facts, note, show, st } from '../../ui/parts.js'
import { tied } from '../tied.js'
import { saveSetting, settingsPart } from './shared.js'

/** @typedef {import('../../gen/plugins_browser.js').Service} Service */

/** The setting a place is chosen with, which BrowserService names beside each place's name. */
const CHOICE = 'browser.cloud_provider'
/** What that setting is when nobody chose: a cloud service that is set up, and otherwise the server's computer. */
const AUTO = 'auto'

/** @param {import('../../shell/registry.js').Visit} visit */
export function places(visit) {
  const all = load(() => BrowserService.Services({}), { name: 'The places for the browser' })
  const choose = saveSetting('Choose where the browser runs', (name) => (name === AUTO ? 'icebath chooses the place: a cloud service that is set up, and otherwise the server\'s computer.' : 'New pages open there.'), () => all.reload())
  // The outcome stands on the place the person was on, whatever was chosen there.
  let on = ''
  const went = tied([[choose, () => on]])
  const pick = (/** @type {string} */ from, /** @type {string} */ value) => { on = from; choose.run(CHOICE, value) }
  const mark = (/** @type {Service} */ s) => (s.ready ? (s.chosen ? 'on' : 'ok') : s.chosen ? 'fail' : 'off')
  return show(all, (now) => browse({
    label: 'Where the browser runs', items: () => now().services, key: (s) => s.name, chosen: visit.item, focus: true, need: (s) => s.chosen && !s.ready,
    commands: (s) => [
      { title: 'Use it', key: 'u', when: () => now().chosen !== s.name, run: () => pick(s.name, s.name) },
      { title: 'Let icebath choose', when: () => now().chosen === s.name, run: () => pick(s.name, AUTO) },
      { title: 'Watch it', key: 'w', when: () => !!s.watch, run: () => openOutside(s.watch) },
    ],
    row: (s) => [h('b', () => s().title || s().name), st(() => mark(s()), () => s().state), h('span.muted.clip.o-wide', () => [s().chosen ? 'In use' : '', s().group].filter(Boolean).join(', '))],
    detail: (s) => {
      const { section, keys } = s()
      return [
        h('div.dh', h('div.row.apart', h('div.row', h('h2', () => s().title || s().name), st(() => mark(s()), () => s().state)),
          h('div.row', when(() => !!s().watch, () => button({ title: 'Watch it', key: 'w', run: () => openOutside(s().watch) }, { register: false })),
            when(() => now().chosen === s().name, () => button({ title: 'Let icebath choose', run: () => pick(s().name, AUTO) }, { kind: 'ghost', action: choose })),
            when(() => now().chosen !== s().name, () => button({ title: 'Use it', key: 'u', run: () => pick(s().name, s().name) }, { register: false, kind: s().ready ? 'go' : '', action: choose })))),
        h('p.help', () => s().about)),
        went.shown(s().name),
        when(() => s().chosen && !s().ready, () => note('need', h('strong', () => s().state), h('p.help', section || keys.length ? 'The agent cannot open a page before this is settled. What it needs is in the settings below.' : 'The agent cannot open a page there now.'))),
        h('div.scroll', facts(/** @type {[string, any][]} */ ([['In use', () => (!s().chosen ? 'No' : now().chosen ? 'Yes, chosen by you' : 'Yes, chosen by icebath')], ['Where', s().group], ['Costs', s().cost], ['Address', s().address ? h('code', () => s().address) : ''], ['Browser user', s().identity]]).filter(([, v]) => v)),
          section || keys.length ? h('div.pad', settingsPart({ sections: section ? [section] : [], keys })) : null),
      ]
    },
    empty: () => empty('No place for the browser is known'),
  }), { what: 'The places for the browser' })
}
