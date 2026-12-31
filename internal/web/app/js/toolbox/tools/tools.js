// The page Tools: every tool of the agent, the toolsets they come in, and which place gets what.

import { h } from '../../core/dom.js'
import { effect, root, untrack } from '../../core/signal.js'
import { ToolService } from '../../gen/tools.js'
import { load } from '../../link/load.js'
import { tabs } from '../../ui/fields.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { groupsPart } from './groups.js'
import { placesPart } from './places.js'
import { searchPart } from './search.js'
import { setsPart } from './sets.js'

/** @typedef {import('./shared.js').Source} Source */

/** The tools, read once for the page and for the number in the column. @type {Source | undefined} */
let all
const known = () => (all ??= root(() => load(() => ToolService.List({}), { name: 'The tools' })))

/** @param {import('../../shell/registry.js').Visit} visit */
export function toolsPage(visit) {
  const list = known()
  // Servers and extensions bring tools meanwhile, so they are read again each time the person comes to the page.
  effect(() => { if (visit.shown.value) untrack(() => { if (list.peek()) list.reload() }) })
  return frame(visit, { main: h('div.w-parts', tabs({ label: 'Parts of this page', value: visit.param('tab', 'tools'), options: () => [
    { value: 'tools', title: 'Tools', view: () => groupsPart(visit, list) },
    { value: 'sets', title: 'Toolsets', view: () => setsPart(visit, list) },
    { value: 'places', title: 'Places', view: () => placesPart(visit, list) },
    { value: 'search', title: 'Tool search', view: () => searchPart(list) },
    settingsTab(visit),
  ] })) })
}

/** How many tools are on. */
export function countTools() {
  const now = known().value
  return now ? { n: now.tools.filter((t) => !t.disabled).length } : null
}
