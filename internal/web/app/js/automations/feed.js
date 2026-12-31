// The runs of the profile as the server keeps them up to date, and what every page does with one.

import { address } from '../core/router.js'
import { root } from '../core/signal.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { did } from '../link/outcome.js'

/** @typedef {import('../gen/runner.js').Run} Run */

/** The runs of the profile. The number beside the place is made of them, so they are followed as long as the window lasts. */
export const runs = root(() => live(() => RunnerService.Watch({}), { resting: true, name: 'The runs' }))
export const active = (/** @type {Run} */ r) => ['waiting', 'running', 'left'].includes(r.state)
/** How many runs go on now. */
export const going = () => { const n = runs.value?.live.length ?? 0; return n ? { n } : null }

/** What started a run, as an address on the page that owns it. @param {string} source @param {string} origin */
export function originLink(source, origin) {
  if (!origin) return ''
  switch (source) {
    case 'cron': return address('schedules', origin)
    case 'webhook': return address('webhooks', origin)
    case 'batch': return address('batches', origin.split('/')[0])
    case 'loop': case 'heartbeat': return address('loops', `${source}:${origin}`)
  }
  return ''
}

export const resending = () => act('Send it again', (/** @type {string} */ id) => RunnerService.Resend({ id }), (a) => did(a.done), { confirm: () => ({ title: 'Send it again?', text: 'The place it goes to may have it already, and gets it twice then.', yes: 'Send again' }) })
export const dropping = () => act('Do not send it', (/** @type {string} */ id) => RunnerService.Drop({ id }), (a) => did(a.done), { confirm: () => ({ title: 'Do not send it?', text: 'The delivery is discarded. The run and what it said stay.', yes: 'Discard it', danger: true }) })
