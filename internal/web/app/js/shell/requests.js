// The requests that wait for the person: their number at the top of every page, and the dialog that shows them one after the other. The dialog
// opens because the person asked for it, never because a request came.

import { choose, h, when } from '../core/dom.js'
import { layer } from '../core/keys.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { kbd } from '../ui/parts.js'
import { overlay, overlays } from '../ui/overlay.js'
import { aboutOf, meaningOf, requestCard, titleOf } from '../ui/request.js'
import { iconButton, button } from '../ui/parts.js'
import { waiting } from '../link/queue.js'
import { openChat, openOutside, openTarget } from './nav.js'

/** The line at the top. Nothing shows when nothing waits. */
export const waitingButton = () => when(() => waiting.value.length > 0, () => h('button.waiting', { type: 'button', title: 'Go to the next request (Alt+R)', onclick: () => nextRequest() },
  h('i.cut'), h('span', () => waiting.value.length, h('span.w-word', ' waiting')), kbd('Alt+R')))

/** Says to a screen reader that something new waits. The focus stays where it is. */
export const waitingSaid = () => h('div.sr', { role: 'status' }, () => { const r = waiting.value[0]; return r ? `${waiting.value.length} waiting. ${titleOf(r)} Press Alt R to answer.` : '' })

/** The request the dialog shows. @type {import('../core/signal.js').Signal<string>} */
const at = signal('')
let opened = false

/** What a card does outside itself. @param {() => void} close @returns {import('../ui/request.js').Ways} */
const ways = (close) => ({
  open: openOutside,
  say: (line) => { close(); openChat({ text: line }) },
  page: (target, argument) => { close(); openTarget(target, argument) },
})

/** Opens the request that ends soonest, or the next one when one is open already. */
export function nextRequest() {
  const all = waiting.peek()
  if (!all.length) return
  if (opened) { at.value = all[(all.findIndex((r) => r.key === at.peek()) + 1) % all.length].key; return }
  if (overlays.peek().length) return
  at.value = all[0].key
  opened = true
  overlay((close) => {
    const own = layer.peek()
    const present = computed(() => waiting.value.find((r) => r.key === at.value) ?? waiting.value[0] ?? null)
    // The focus is on the dialog as a whole after every change, so a key pressed for the last request never answers the next one.
    effect(() => { const r = present.value; if (!r) queueMicrotask(close); else if (r.key !== at.peek()) at.value = r.key })
    /** @type {HTMLElement} */
    let el
    return h('div.requests', { ref: (/** @type {any} */ x) => { el = x }, role: 'dialog', 'aria-modal': 'true', 'aria-label': 'Requests that wait for you' },
      h('div.requests-top', h('span.muted', () => { const n = waiting.value.length; return n > 1 ? `${waiting.value.findIndex((r) => r.key === at.value) + 1} of ${n}` : 'One request' }), h('span.grow'),
        when(() => waiting.value.length > 1, () => button({ title: 'Next', key: 'Alt+R', run: nextRequest }, { small: true, kind: 'ghost', register: false })),
        when(() => !!present.value?.session, () => button({ title: 'Go to the conversation', run: () => { const r = present.peek(); close(); if (r) openChat({ session: r.session, profile: r.profile }) } }, { small: true, kind: 'ghost' })),
        iconButton('close', 'Close', close)),
      choose(() => { const r = present.value; return r ? meaningOf(r) : '' }, (key) => {
        const r = present.peek()
        if (!key || !r) return null
        if (el?.isConnected) queueMicrotask(() => { if (!el.contains(document.activeElement) || document.activeElement === el) el.focus() })
        return untrack(() => requestCard(r, { ...ways(close), reads: 'Space', layer: own }))
      }))
  }, { focus: 'self', onclose: () => { opened = false } })
}
export { aboutOf }
