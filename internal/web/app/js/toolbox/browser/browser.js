// The page Browser: where the agent's browser runs, the person's own browser, what is filled into web pages, and the settings of all of it.

import { each, h } from '../../core/dom.js'
import { waiting } from '../../link/queue.js'
import { openOutside, openPage } from '../../shell/nav.js'
import { tabs } from '../../ui/fields.js'
import { meaningOf, requestCard } from '../../ui/request.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { autofill } from './autofill.js'
import { own } from './own.js'
import { places } from './places.js'

/** The one-time codes a site sent, which the agent's browser waits for. */
export const codes = () => waiting.value.filter((r) => r.kind === 'code')

/** @param {import('../../shell/registry.js').Visit} visit */
export function browserPage(visit) {
  const ways = { open: openOutside, say: () => {}, page: (/** @type {string} */ id, /** @type {string} */ item) => { openPage(id, item) }, shown: () => visit.shown.value }
  return frame(visit, {
    about: 'Where the agent opens web pages, and what it fills in there',
    main: [
      h('div.o-codes', each(codes, (r) => `${r.key} ${meaningOf(r)}`, (r) => requestCard(r.peek(), ways))),
      tabs({
        label: 'About the browser', value: visit.param('tab', 'places'), options: () => [
          { value: 'places', title: 'Where it runs', view: () => places(visit) },
          { value: 'own', title: 'Your browser', view: own },
          { value: 'autofill', title: 'Autofill', view: () => autofill(visit) },
          settingsTab(visit),
        ],
      }),
    ],
  })
}
