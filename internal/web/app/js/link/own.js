// The client's own doctor checks and its own part of the status report. The server asks for them while it makes either for this window.

import { root } from '../core/signal.js'
import { trouble } from '../core/store.js'
import { DoctorClientService, Status } from '../gen/doctor.js'
import { Mark, StatusClientService } from '../gen/status.js'
import { send } from './call.js'
import { here } from './here.js'
import { live } from './live.js'

const SECTION = 'browser'

/** @typedef {{ status: string, key: string, text: string, detail?: string, fix?: string }} Found */

/** @type {{ name: string, title: string, area: string, order: number, run: () => Promise<Found[]> | Found[] }[]} */
const checks = [
  { name: 'browser.storage', title: 'Web client storage', area: 'settings', order: 900, run: () => trouble.why
    ? [{ status: Status.WARN, key: 'kept', text: 'This browser does not keep the settings of the web client', detail: trouble.why, fix: 'The theme, drafts and the language chosen here are forgotten when the page closes. Allow this site to store data in the browser.' }]
    : [{ status: Status.GOOD, key: 'kept', text: 'This browser keeps the settings of the web client' }] },
  { name: 'browser.connection', title: 'Web client connection', area: 'network', order: 900, run: async () => {
    const began = performance.now()
    const answer = await fetch('/livez', { method: 'HEAD', cache: 'no-store' })
    const took = Math.round(performance.now() - began)
    /** @type {Found[]} */
    const found = [{ status: answer.ok ? Status.GOOD : Status.WARN, key: 'answers', text: 'The browser reaches the server', detail: `${location.origin}, ${took} ms` }]
    if (!isSecureContext) found.push({ status: Status.WARN, key: 'plain', text: 'The connection of this browser is not encrypted', detail: location.origin, fix: 'Anyone on the network between this browser and the server can read what is sent, the password included. Put a proxy with HTTPS in front of the server, or use an SSH tunnel.' })
    return found
  } },
  { name: 'browser.alerts', title: 'Web client notifications', area: 'system', order: 900, run: () => {
    const now = 'Notification' in window ? Notification.permission : 'missing'
    if (now === 'granted') return [{ status: Status.GOOD, key: 'allowed', text: 'This browser may show notifications' }]
    return [{ status: Status.NOTE, key: 'allowed', text: now === 'denied' ? 'This browser blocks notifications from the web client' : 'This browser shows no notifications for the web client', fix: 'A request that waits for you shows in this page alone while the page is in the background.' }]
  } },
]

/** @param {string} version */
function section(version) {
  return {
    name: SECTION, title: 'Web client', order: 900, rows: [
      { label: 'Version', value: version || 'development build' },
      { label: 'Browser', value: navigator.userAgent },
      { label: 'Address', value: location.origin, mark: isSecureContext ? Mark.GOOD : Mark.WARN, notes: isSecureContext ? [] : ['The connection is not encrypted.'] },
      { label: 'Window', value: `${innerWidth} by ${innerHeight}, ${devicePixelRatio} pixels per dot` },
      { label: 'Language', value: here.language.peek() || navigator.language },
    ],
  }
}

/** Answers the server's asks for as long as the window lives. @param {string} version */
export function answerOwn(version) {
  /** @type {Set<string>} */
  const ended = new Set()
  root(() => {
    live(() => DoctorClientService.Asks({}), {
      each: (ask) => { if (ask.ended) ended.add(ask.id); else doctor(ask).catch(() => {}) }, take: (_, m) => m, final: ['failed_precondition'], resting: true, name: 'The checks of the web client',
    })
    live(() => StatusClientService.Asks({}), {
      each: (ask) => {
        if (ask.ended || !ask.report) return
        const wanted = !ask.report.section || ask.report.section.toLowerCase() === SECTION || ask.report.section === 'Web client'
        send(StatusClientService.Answer({ id: ask.id, sections: wanted ? [section(version)] : [] })).catch(() => {})
      }, take: (_, m) => m, final: ['failed_precondition'], resting: true, name: 'The report of the web client',
    })
  })

  /** @param {import('../gen/doctor.js').Ask} ask */
  async function doctor(ask) {
    if (ask.planOnly) {
      const plan = { areas: [], checks: checks.map(({ name, title, area, order }) => ({ name, title, area, order, client: true })) }
      return void await send(DoctorClientService.Answer({ id: ask.id, plan }))
    }
    const results = []
    for (const check of checks.filter((c) => ask.run?.only.includes(c.name) || ask.run?.finding.startsWith(c.name + '/'))) {
      const began = performance.now()
      const found = await Promise.resolve(check.run()).catch((error) => [/** @type {Found} */ ({ status: Status.FAIL, key: 'failed', text: 'The check did not finish', detail: String(error) })])
      results.push({
        check: { name: check.name, title: check.title, area: check.area, order: check.order, client: true }, took: Math.round(performance.now() - began),
        findings: found.map((f) => ({ status: /** @type {any} */ (f.status), text: f.text, detail: f.detail ?? '', fix: f.fix ?? '', ref: `${check.name}/${f.key}` })),
      })
    }
    if (ended.delete(ask.id)) return
    await send(DoctorClientService.Answer({ id: ask.id, results }))
  }
}
