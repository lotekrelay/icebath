// Schedules: what the agent does at set times, when each runs next, and what became of its runs.

import { h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { CronService } from '../gen/plugins_cron.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, note as said } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead } from '../shell/layout.js'
import { search } from '../ui/fields.js'
import { bytes } from '../ui/format.js'
import { browse, intoList } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, empty, kv, note, outcome, show, st } from '../ui/parts.js'
import { ideas, templates } from './ideas.js'
import { inboxPart } from './inbox.js'
import { away, openMade, time, views, wordOf } from './parts.js'
import { jobDetail, jobWork } from './schedule.js'
import { scheduleDialog } from './scheduleform.js'

/** @typedef {import('../gen/plugins_cron.js').Job} Job */

/** The schedules of the profile. Other pages of the place read them too. */
export const jobs = () => live(() => CronService.Watch({}), { name: 'The schedules' })

/** How a schedule stands, as a mark and a word. @param {Job} j @returns {[import('../ui/parts.js').Mark, string]} */
export function standing(j) {
  if (j.running) return ['run', 'running']
  if (j.incident) return ['fail', 'failing']
  if (j.state === 'scheduled' && j.heldUntil) return ['warn', 'held back']
  if (j.state === 'scheduled') return ['ok', 'scheduled']
  return [j.state === 'paused' ? 'warn' : 'done', wordOf(j.state)]
}

/** @param {import('../shell/registry.js').Visit} visit */
export function schedulesPage(visit) {
  const source = jobs()
  const all = () => source.value?.jobs ?? []
  const inbox = load(() => { source.value; return CronService.Inbox({ limit: 200 }) }, { name: 'The inbox', every: 30_000 })
  const add = () => scheduleDialog({ jobs: all, done: (id) => openMade(visit, id) })
  const asked = visit.param('new')
  effect(() => { if (asked.value && source.value) untrack(() => { asked.value = ''; queueMicrotask(add) }) })
  const tick = act('Check the schedules', () => CronService.Tick({}), (a) => (a.started ? did(a.said) : said(a.said)))
  const catalog = act('Look for ideas', () => CronService.Catalog({}), (a) => (a.added.length ? did(`${a.added.length} new ${a.added.length === 1 ? 'idea is' : 'ideas are'} there.`) : said('There is no idea you have not seen.')))
  const clear = act('Clear the ideas that were taken', () => CronService.ClearSuggestions({}), (a) => said(a.cleared ? `${a.cleared} taken ${a.cleared === 1 ? 'idea is' : 'ideas are'} cleared.` : 'No taken idea was kept.'))
  return layout({
    head: pageHead({
      title: 'Schedules', about: 'Work at set times',
      actions: [h('button.btn', { type: 'button', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => menu(e.currentTarget, () => [
        { title: 'Start from a template', run: () => templates((id) => openMade(visit, id)) }, { title: 'How the scheduler is doing', run: () => scheduler(tick) }, { title: 'Run what is due now', run: () => { tick.run() } },
        { title: 'Look for ideas', run: async () => { if ((await catalog.run()).tone === 'good') visit.go('', { tab: 'ideas' }) } }, { title: 'Clear the ideas that were taken', run: () => { clear.run() } }]) }, 'More'),
      button({ title: 'New schedule', key: 'n', run: add }, { kind: 'go' })],
    }),
    main: [show(source, (now) => () => troubles(now()), { loading: () => null, what: 'The schedules' }), views('Schedules', visit, () => [
      { value: 'schedules', title: 'Schedules', count: () => all().length || null, view: () => list(source, visit, add) },
      { value: 'inbox', title: 'Inbox', count: () => inbox.value?.unread || null, view: () => inboxPart(inbox, visit) },
      { value: 'ideas', title: 'Ideas', count: () => source.value?.suggestions.length || null, view: () => ideas(source, catalog, (id) => openMade(visit, id)) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ])],
  })
}

/** What keeps every schedule from running, in the server's words, with what the person does about it. @param {import('../gen/plugins_cron.js').ListResponse} now */
function troubles(now) {
  const lift = act('Lift the hold', (/** @type {string} */ provider) => CronService.Lift({ provider }), (a) => did(a.said))
  return [
    now.notice ? note('warn', now.notice) : null, now.schedulerProblem ? note('warn', now.schedulerProblem) : null,
    now.store && !now.store.writable ? note('need', h('strong', 'The schedules cannot be saved, so runs that are due wait.'), h('div', now.store.error), h('div', now.store.fix), now.store.skipped ? h('div', `${now.store.skipped} held back so far.`) : null) : now.store?.low ? note('warn', `Only ${bytes(now.store.free)} are free where the schedules are kept.`) : null,
    now.holds.map((x) => note('warn', h('div.row.apart', h('div', h('strong', `${x.provider}: ${x.held} ${x.held === 1 ? 'schedule waits' : 'schedules wait'} until its limit is over, `, time(() => x.until), '.'), h('div', x.error)), button({ title: 'Try now', run: () => { lift.run(x.provider) } }, { small: true, action: lift })))), outcome(lift),
  ]
}

/** @param {import('../link/load.js').Source<import('../gen/plugins_cron.js').ListResponse>} source @param {import('../shell/registry.js').Visit} visit @param {() => void} add */
function list(source, visit, add) {
  const query = signal('')
  const all = () => source.value?.jobs ?? []
  const shown = () => { const q = query.value.trim().toLowerCase(); return q ? all().filter((j) => `${j.title} ${j.prompt} ${j.meaning} ${j.schedule}`.toLowerCase().includes(q)) : all() }
  // A command line names a schedule by its name as well as by its ID.
  const chosen = { get value() { const v = visit.item.value; return all().find((j) => j.id === v)?.id ?? all().find((j) => j.name.toLowerCase() === v.toLowerCase() && v)?.id ?? v }, set value(v) { visit.item.value = v } }
  const work = jobWork({ jobs: all, edit: (job) => scheduleDialog({ job, jobs: all, done: () => {} }) })
  /** @type {HTMLElement} */
  let el
  return show(source, () => h('div.viewfill', { ref: (/** @type {any} */ x) => { el = x } },
    when(() => all().length > 7, () => h('div.set-h.flat', search({ value: query, label: 'Find a schedule', ondown: () => intoList(el) }))),
    browse({
      label: 'Schedules', items: shown, key: (j) => j.id, chosen, focus: true, need: (j) => !!j.incident, commands: work.commands,
      row: (j) => [h('b.clip', () => j().title), st(() => standing(j())[0], () => standing(j())[1]), h('span.muted.clip', () => j().meaning), h('span.muted', () => (j().nextRun && j().state === 'scheduled' ? away(() => j().nextRun) : ''))],
      detail: (j) => jobDetail(j, work, visit),
      empty: () => (all().length ? empty(`No schedule has “${query.peek()}” in it`, null, button({ title: 'Show all', run: () => { query.value = '' } }))
        : empty('No schedule yet', 'A schedule sends a message to the agent at set times and puts the answer where you say.', button({ title: 'New schedule', run: add }, { kind: 'go' }), button({ title: 'Start from a template', run: () => templates((id) => openMade(visit, id)) }))),
    })), { what: 'The schedules' })
}

/** Whether the schedules are being checked, in the server's own lines. @param {import('../link/act.js').Action<any, any>} tick */
function scheduler(tick) {
  dialog('How the scheduler is doing', (close) => {
    const status = load(() => CronService.Status({}), { name: 'The state of the scheduler' })
    return h('div.confirm', show(status, (now) => () => {
      const s = now()
      return h('div.stackish', st(s.served ? 'ok' : 'fail', s.served ? 'It checks the schedules' : 'Nothing checks the schedules'), s.lines.map((l) => h('p.help', l)), kv([
        ['Scheduler', s.scheduler], ['Schedules that are on', String(s.active)], ['Running now', String(s.running)], ['Late', String(s.overdue)], ['Next', s.next ? [s.next.title, ', ', time(() => s.next?.nextRun)] : 'None'],
        ['Last check', s.ticker?.beat ? time(() => s.ticker?.beat) : ''], ['Last good check', s.ticker?.good ? time(() => s.ticker?.good) : ''], ['On', s.ticker ? `${s.ticker.host}, process ${s.ticker.pid}` : ''], ['Went wrong', s.ticker?.error ?? ''], ['What helps', s.ticker?.fix ?? ''],
      ]))
    }, { what: 'The state of the scheduler' }), outcome(tick), h('div.row.acts', button({ title: 'Run what is due now', run: async () => { await tick.run(); status.reload() } }, { action: tick }), button({ title: 'Close', run: close }, { kind: 'ghost' })))
  })
}
