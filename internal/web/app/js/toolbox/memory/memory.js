// The page Memory: the notes the agent keeps, the changes that wait, the services that remember more, and what it learned over time.

import { h } from '../../core/dom.js'
import { MemoryService } from '../../gen/memory.js'
import { load } from '../../link/load.js'
import { tabs } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { journey } from './journey.js'
import { notes } from './notes.js'
import { pending } from './pending.js'
import { services } from './services.js'

/** @param {import('../../shell/registry.js').Visit} visit */
export function memoryPage(visit) {
  const state = load(() => MemoryService.State({}), { every: 5000, name: 'The memory' })
  return frame(visit, { main: h('div.w-parts', tabs({ label: 'Parts of this page', value: visit.param('tab', 'notes'), options: () => [
    { value: 'notes', title: 'Notes', view: () => notes(visit, state) },
    { value: 'pending', title: 'Waiting changes', count: () => (state.value?.pending.length ? number(state.value.pending.length) : null), view: () => pending(state) },
    { value: 'journey', title: 'Over time', view: () => journey(visit, () => state.reload()) },
    { value: 'services', title: 'Memory services', view: () => services(visit, state) },
    settingsTab(visit),
  ] })) })
}

/** What the words after /memory and /journey open. @param {string} argument @param {string} target @returns {{ item?: string, more?: Record<string, string> }} */
export function openMemory(argument, target) {
  const [verb = '', ...rest] = argument.trim().split(/\s+/).filter((w) => !w.startsWith('@'))
  if (target === 'journey') {
    /** @type {Record<string, string>} */
    const more = { tab: 'journey' }
    if (verb === 'skills') more.kind = 'skill'
    else if (verb === 'notes') more.kind = 'memory'
    else if (verb === 'find') more.q = rest.join(' ')
    else if (['show', 'edit', 'delete'].includes(verb)) more.node = rest[0] ?? ''
    return { more }
  }
  switch (verb) {
    case 'pending': case 'approve': case 'reject': return { more: { tab: 'pending' } }
    case 'services': case 'setup': case 'use': return { more: { tab: 'services', service: rest[0] ?? '' } }
    case 'approval': case 'mode': return { more: { tab: 'settings' } }
  }
  return {}
}
