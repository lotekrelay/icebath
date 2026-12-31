// Background jobs: the work the services of the server do on their own, such as downloads, installations and compressions. One is followed from
// its start to its end, stopped, taken up again and removed.

import { h, when } from '../core/dom.js'
import { computed, signal } from '../core/signal.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { did } from '../link/outcome.js'
import { search } from '../ui/fields.js'
import { bytes, number, span } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { button, empty, facts, meter, outcome, show, st } from '../ui/parts.js'
import { part } from './health.js'
import { reveal, since } from './common.js'

/** @typedef {import('../gen/runner.js').Job} Job */

/** @type {Record<string, [import('./common.js').Mark, string]>} */
const states = { running: ['run', 'running'], paused: ['warn', 'paused'], stopped: ['off', 'stopped'], done: ['done', 'done'], failed: ['fail', 'failed'], cut: ['warn', 'cut off'] }
/** @param {Job} job */
const stateOf = (job) => states[job.state] ?? ['off', job.state]
/** @param {Job} job */
export const running = (job) => job.state === 'running'

/** @param {number} n @param {string} unit */
const amount = (n, unit) => (unit === 'bytes' ? bytes(n) : unit === 'percent' ? `${number(n)}%` : unit === 'seconds' ? span(n * 1000) : unit === 'USD' ? number(n, { style: 'currency', currency: 'USD' }) : `${number(n)}${unit ? ` ${unit}` : ''}`)
/** How far a job is, in words. @param {Job} job */
const far = (job) => (!job.unit ? '' : [job.total && job.unit !== 'percent' ? `${job.unit === 'bytes' ? bytes(job.done) : number(job.done)} of ${amount(job.total, job.unit)}` : amount(job.done, job.unit),
  running(job) && job.rate ? `${amount(Math.round(job.rate), job.unit)} a second` : '', running(job) && job.left ? `about ${span(job.left)} left` : ''].filter(Boolean).join(', '))

/** A job as it stands: its step, how far it is, and why it failed. @param {() => Job} job */
export const progress = (job) => h('div.sys-run', h('div.row.apart', st(() => stateOf(job())[0], () => job().phase || stateOf(job())[1]), h('span.muted.num', () => far(job()))),
  when(() => !!job().unit && (job().total > 0 || job().unit === 'percent'), () => meter(() => [job().unit === 'percent' ? job().done / 100 : job().done / job().total], () => far(job()), { small: true, warn: () => job().state === 'failed' })),
  when(() => !!job().error, () => h('p.e', () => reveal(job().error))), when(() => !!job().detail && job().detail !== job().error, () => h('p.help', () => reveal(job().detail))))

/** Follows one job to its end. @param {() => { owner: string, id: string } | null} which */
export const following = (which) => live(() => { const w = which(); return w ? RunnerService.FollowJob({ owner: w.owner, id: w.id }) : null }, { complete: (job) => !!job && !running(job), final: ['not_found'], name: 'The job' })

/** @param {import('../shell/registry.js').Visit} visit */
export function jobsPart(visit) {
  const all = live(() => RunnerService.WatchJobs({}), { name: 'The background jobs' })
  const query = signal('')
  const chosen = visit.param('job')
  const items = computed(() => { const q = query.value.trim().toLowerCase(); return (all.value?.jobs ?? []).filter((j) => !q || `${j.title} ${j.ownerTitle} ${j.kind} ${j.state} ${j.id}`.toLowerCase().includes(q)) })
  const stop = act('Stop the job', (/** @type {Job} */ j) => RunnerService.StopJob({ owner: j.owner, id: j.id }), (a) => did(a.done))
  const resume = act('Go on with the job', (/** @type {Job} */ j) => RunnerService.ResumeJob({ owner: j.owner, id: j.id }), (a) => did(a.done))
  const remove = act('Remove the job', (/** @type {Job} */ j) => RunnerService.RemoveJob({ owner: j.owner, id: j.id }), (a) => did(a.done), {
    confirm: (j) => ({ title: `Remove ${j.title || j.id}?`, text: [running(j) ? 'It runs now, and is stopped first.' : '', j.deletes ? `This also deletes ${j.deletes}.` : 'What it made stays.'].filter(Boolean).join(' '), yes: 'Remove', danger: true }) })
  const commands = (/** @type {Job} */ j) => [
    { title: j.pauses ? 'Pause' : 'Stop', key: 'x', when: () => j.stoppable, run: () => { stop.run(j) } },
    { title: 'Go on', key: 'u', when: () => j.resumable, run: () => { resume.run(j) } },
    { title: 'Remove', key: 'Delete', danger: true, when: () => j.removable, run: () => { remove.run(j) } },
  ]
  return [h('div.set-h', search({ value: query, label: 'Filter the jobs' })), h('div.sys-fill', show(all, () => browse({
    label: 'Jobs', items: () => items.value, key: (j) => `${j.owner}:${j.id}`, chosen, focus: true, commands, need: (j) => j.state === 'failed',
    row: (j) => [h('b.clip', () => j().title || j().id), st(() => stateOf(j())[0], () => stateOf(j())[1]), h('span.muted.clip', () => [j().ownerTitle, j().kind].filter(Boolean).join(', ')), h('span.muted.num', () => (j().unit === 'percent' || !j().total ? '' : `${Math.floor((j().done / j().total) * 100)}%`))],
    detail: (j) => h('div.scroll', h('div.dh', h('h2', () => j().title || j().id), h('p.help', () => [j().ownerTitle, j().kind].filter(Boolean).join(', '))), commandButtons(() => commands(j())), outcome(stop), outcome(resume), outcome(remove),
      progress(j), facts([['Started', since(() => j().started)], ['Ended', since(() => j().ended, 'not yet')]]),
      when(() => j().facts.length > 0, () => part('About it', facts(j().facts.map((f) => /** @type {[string, any]} */ ([f.title, h('span', f.value === 'true' ? 'Yes' : f.number === null ? reveal(f.value) : amount(f.number, f.unit))])))))),
    empty: () => (query.value ? empty('No job has these words', null, button({ title: 'Show all of them', run: () => { query.value = '' } })) : empty('No background job', 'Downloads, installations, compressions and batches show here while they run and for a while after they ended.')),
  }), { what: 'The background jobs' }))]
}
