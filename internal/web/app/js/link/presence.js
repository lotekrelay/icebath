// Telling the server whether the person is here and which conversations they see (ServerService.Activity). It decides where a notice goes.

import { SHOWN } from '../core/keys.js'
import { effect, inject, onCleanup, root, signal, untrack } from '../core/signal.js'
import { ServerService } from '../gen/server.js'
import { send } from './call.js'
import { here } from './here.js'

/** How often input alone is reported. The server counts the idle time on from each report. */
const EVERY = 15_000

/** @type {import('../core/signal.js').Signal<string[]>} */
const shown = signal(/** @type {string[]} */ ([]))
let input = Date.now()
let reported = 0
let sending = false
/** @type {any} */
let next = null
let last = ''

/** Says that the component shows a conversation, for as long as its page shows. @param {string} id */
export function showing(id) {
  const page = inject(SHOWN)
  effect(() => {
    if (page && !page.value) return
    untrack(() => shown.update((all) => [id, ...all]))
    onCleanup(() => shown.update((all) => { const i = all.indexOf(id); return all.filter((_, at) => at !== i) }))
  })
}

/** When the person last gave input. */
export const lastInput = () => input

/** @param {boolean} [away] */
function report(away = false) {
  reported = Date.now()
  // A page in the background shows nothing, however many conversations are open in it.
  const sessions = document.hidden ? [] : [...new Set(shown.peek())].slice(0, 16)
  next = away ? { sessions: [], idleSeconds: 0, basis: 'window', away: true }
    : { sessions, idleSeconds: Math.round((Date.now() - input) / 1000), basis: 'window', canAlert: 'Notification' in window && Notification.permission === 'granted' }
  pump()
}

async function pump() {
  if (sending || !next || here.phase.peek() !== 'on') return
  const report = next
  next = null
  const key = `${here.epoch.peek()} ${here.profile.peek()} ` + JSON.stringify(report)
  if (key === last) return
  sending = true
  try { await send(ServerService.Activity(report)); last = key } catch { /* The next report says the same again. */ } finally { sending = false; pump() }
}

/** Starts the reports. */
export function startReports() {
  const touch = () => { input = Date.now(); if (input - reported >= EVERY) report() }
  for (const type of ['keydown', 'pointerdown', 'wheel', 'touchstart']) addEventListener(type, touch, { capture: true, passive: true })
  document.addEventListener('visibilitychange', () => report())
  root(() => effect(() => { shown.value; here.epoch.value; here.profile.value; if (here.phase.value === 'on') report() }))
}
