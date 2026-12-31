// The server's signals that a list changed (AgentService.Changes), one stream for the whole window.

import { onCleanup, root } from '../core/signal.js'
import { AgentService } from '../gen/plugins_agent.js'

/** @type {Set<{ topics: string[], hear: (change: import('../gen/plugins_agent.js').Change | null) => void }>} */
const hearers = new Set()
let following = false

/**
 * Calls hear when the server says something of these topics changed, and with null when anything may have changed. It stops with the
 * component that asked.
 * @param {string[]} topics
 * @param {(change: import('../gen/plugins_agent.js').Change | null) => void} hear
 */
export function onChange(topics, hear) {
  const entry = { topics, hear }
  hearers.add(entry)
  onCleanup(() => hearers.delete(entry))
  if (following) return
  following = true
  // live needs load for what a source is, and load needs this for its topics, so the module is read when it is first used.
  import('./live.js').then(({ live, signals }) => root(() => live(() => AgentService.Changes({}), {
    ...signals({
      opened: (m) => m.sequence === 0,
      on: (m) => { for (const h of [...hearers]) if (!m || h.topics.includes(m.topic)) h.hear(m) },
      name: 'Changes on the server',
    }),
    resting: true,
  })))
}
