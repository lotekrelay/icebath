// The changes to the notes that wait for the person.

import { each, h } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { MemoryService } from '../../gen/memory.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { diff } from '../../ui/diff.js'
import { ago } from '../../ui/format.js'
import { button, empty, outcome, show } from '../../ui/parts.js'

/** @param {import('./notes.js').Source} state */
export function pending(state) {
  // Opening this part tells the server that the person has seen what waits.
  load(() => MemoryService.State({ looked: true }), { name: 'The waiting changes' })
  return show(state, (now) => h('div.pad.stack.w-wide-stack',
    h('p.help', () => (now().approval ? 'The agent asks before it changes its notes. ' : 'The agent changes its notes without asking. '), h('a', { href: address('memory', '', { tab: 'settings' }) }, 'Change that')),
    each(() => now().pending, (p) => p.id, (p) => {
      const approve = act('Take the change', () => MemoryService.Approve({ id: p.peek().id }), (a) => { state.reload(); return did(a.message) })
      const reject = act('Turn the change down', () => MemoryService.Reject({ id: p.peek().id }), (a) => { state.reload(); return did(a.message) })
      return h('section.ask', h('header', h('i.cut'), h('h2', () => now().targets.find((t) => t.name === p.value.target)?.title ?? p.value.target), h('span.muted', () => `${p.value.origin === 'review' ? 'from a look back over a conversation' : 'from the agent'}, ${ago(p.value.created)}`)),
        h('div.question', p.peek().changes.map((c) => diff(c.before, c.after, { plain: true, label: c.before ? (c.after ? 'Corrects an entry' : 'Forgets an entry') : 'Adds an entry' })),
          h('div.row.acts', button({ title: 'Take it', run: () => { approve.run() } }, { kind: 'go', action: approve, disabled: () => reject.pending.value }), button({ title: 'Turn it down', run: () => { reject.run() } }, { kind: 'no', action: reject, disabled: () => approve.pending.value })), outcome(approve), outcome(reject)))
    }, () => empty('No change waits', 'When the agent asks before it writes something down, the change waits here.'))), { what: 'The waiting changes' })
}
