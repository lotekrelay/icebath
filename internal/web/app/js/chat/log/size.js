// Tells the server how much room command output has in the transcript, so a command wraps its lines to it. Only the window that holds the
// conversation does: the server keeps the size of no other one.

import { effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { settled } from '../../core/settled.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { act } from '../../link/act.js'
import { did, worked } from '../../link/outcome.js'
import { writing } from '../../link/sessions.js'
import { spotOf } from './spot.js'

/** @param {import('../chat.js').Chat} chat @param {HTMLElement} box @param {HTMLElement} ruler Ten characters of command output. */
export function reportSize(chat, box, ruler) {
  const room = signal({ columns: 0, rows: 0 }, (a, b) => a.columns === b.columns && a.rows === b.rows)
  const measure = () => {
    const letter = ruler.getBoundingClientRect()
    if (!letter.width || !box.clientHeight) return
    // Output stands in from the text of the reply and has a border and a margin of its own.
    const width = /** @type {HTMLElement} */ (ruler.parentElement).clientWidth
    room.value = { columns: Math.floor((width - 26) / (letter.width / 10)), rows: Math.floor(box.clientHeight / letter.height) }
  }
  const seen = new ResizeObserver(measure)
  seen.observe(box)
  seen.observe(ruler)
  onCleanup(() => seen.disconnect())
  const size = settled(() => room.value, 400)
  const tells = act('Tell the server the size of the window', (/** @type {import('./spot.js').Spot} */ at, /** @type {number} */ columns, /** @type {number} */ rows) => AgentService.Resize({ sessionId: at.id, profile: at.profile, columns, rows }), () => did())
  /** The conversation the server took no size for. It is not asked again and again. */
  let refused = ''
  /** What was told last, until the state of the conversation says it. */
  let last = ''
  effect(() => {
    const { columns, rows } = size.value, state = chat.now.state.value
    // Another window that held it meanwhile told a size of its own.
    if (chat.id && writing(chat.id, chat.profile).holder !== 'here') last = ''
    // A stored conversation that only shows is not opened for this. One size is told at a time, and what holds then is looked at once more.
    if (!chat.id || tells.pending.value || !chat.now.live.value || !state?.mine || writing(chat.id, chat.profile).holder !== 'here' || columns < 1 || rows < 1 || (state.columns === columns && state.rows === rows)) return
    untrack(() => {
      const at = spotOf(chat), told = `${at.id} ${columns} ${rows}`
      if (refused === at.id || last === told) return
      last = told
      tells.run(at, columns, rows).then((o) => { if (!worked(o)) refused = at.id })
    })
  })
}
