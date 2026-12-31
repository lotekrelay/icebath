// What conversations ask the person to connect, and how the requests of this visit ended.

import { choose, each, h, when } from '../../core/dom.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { waiting } from '../../link/queue.js'
import { openChat, openOutside, openTarget } from '../../shell/nav.js'
import { button, empty, label, outcome, st } from '../../ui/parts.js'
import { meaningOf, requestCard } from '../../ui/request.js'

/** @typedef {import('../../link/queue.js').Request & { kind: 'connection' }} Asked */

export function connections() {
  const open = () => /** @type {Asked[]} */ (waiting.value.filter((r) => r.kind === 'connection'))
  /** The requests that were open here and no longer are. @type {import('../../core/signal.js').Signal<Asked[]>} */
  const over = signal(/** @type {Asked[]} */ ([]))
  /** @type {Asked[]} */
  let last = []
  effect(() => { const now = open(); untrack(() => { const gone = last.filter((r) => !now.some((n) => n.key === r.key)); if (gone.length) over.value = [...gone, ...over.peek()]; last = now }) })
  const wake = act('Check it again', (/** @type {Asked} */ r) => McpService.Wake({ id: r.item.id, session: r.session }), () => did('The server looks at it again now.'))
  return h('div.pad.stack',
    each(open, (r) => r.key, (r) => h('section.stack', choose(() => meaningOf(r.value), () => requestCard(r.peek(), { open: openOutside, page: (target, argument) => openTarget(target, argument) })),
      h('div.row', button({ title: 'Check it again now', run: () => { wake.run(r.peek()) } }, { small: true, action: wake }), button({ title: 'Go to the conversation', run: () => openChat({ session: r.peek().session, profile: r.peek().profile }) }, { small: true, kind: 'ghost' })), outcome(wake)),
    () => empty('Nothing asks to be connected', 'When the agent wants a server, an extension or a skill it does not have, the request waits here and in its conversation.')),
    when(() => over.value.length > 0, () => [label('Ended while you were here'), each(() => over.value, (r) => r.key, (r) => ended(r.peek()))]))
}

const ends = /** @type {Record<string, [any, string]>} */ ({ all_resolved: ['done', 'Everything was answered'], continue: ['done', 'The agent went on'], deadline: ['warn', 'It ran out of time'], interrupt: ['off', 'It was stopped'] })

/** How a request ended. The server may have forgotten it, and then what is known here stands. @param {Asked} r */
function ended(r) {
  const how = load(() => McpService.Snapshot({ id: r.item.id, session: r.session }), { name: 'A request' })
  const now = () => how.value ?? r.item
  return h('div.line', h('div.row', h('b', () => now().targets.map((t) => t.name).join(', ') || r.item.action), () => { const [mark, word] = ends[now().settled] ?? (now().targets.length && now().targets.every((t) => t.resolved) ? ends.all_resolved : ['off', how.error ? 'It ended' : 'Ending']); return st(mark, word) }),
    () => now().targets.map((t) => h('p.help', `${t.name}: ${t.state.replace(/_/g, ' ')}${t.detail ? `. ${t.detail}` : ''}`)))
}
