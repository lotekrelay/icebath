// Background jobs of the server, as the batches and the compressions of trajectories are: a list the server keeps up to date, what each job
// takes at the moment, and following one to its end.

import { h, when } from '../core/dom.js'
import { root } from '../core/signal.js'
import { RunnerService } from '../gen/runner.js'
import { act, task } from '../link/act.js'
import { live } from '../link/live.js'
import { did, failed, note, partly } from '../link/outcome.js'
import { bytes, number, span } from '../ui/format.js'
import { meter, st } from '../ui/parts.js'
import { markOf } from './parts.js'

/** @typedef {import('../gen/runner.js').Job} Job */

/** The jobs of one of the server's services, the newest first. @param {string} owner @param {string} name */
export const jobsOf = (owner, name) => live(() => RunnerService.WatchJobs({ owner }), { name })

/** @param {Job} job */
export const running = (job) => job.state === 'running'

/** Jobs that are followed to their end now, by owner and ID. @type {Set<string>} */
const followed = new Set()

/**
 * Follows a job to its end wherever the person goes meanwhile, and tells how it ended. Following a job twice does nothing.
 * @param {string} owner @param {string} id
 */
export function followJob(owner, id) {
  const key = `${owner} ${id}`
  if (followed.has(key)) return
  followed.add(key)
  root((dispose) => {
    const end = task(id, () => RunnerService.FollowJob({ owner, id }), { background: true, outcome: (job) => (running(job) ? null : ending(job)) })
    end.run().finally(() => { followed.delete(key); dispose() })
  })
}

/** How a job ended, in the server's words. @param {Job} job */
function ending(job) {
  const said = [`${job.title || job.id}: ${job.phase || job.state}.`, job.detail].filter(Boolean).join(' ')
  switch (job.state) {
    case 'done': return did(said)
    case 'failed': return failed(job.error || said)
    case 'cut': return partly(said, { next: job.resumable ? 'It can go on from where it stopped.' : '' })
  }
  return note(said)
}

/** What the person does with a job. @param {string} owner */
export function jobActions(owner) {
  const stop = act('Stop the job', (/** @type {Job} */ job) => RunnerService.StopJob({ owner, id: job.id }), (a) => did(a.done))
  const resume = act('Go on with the job', (/** @type {Job} */ job) => RunnerService.ResumeJob({ owner, id: job.id }), (a, job) => { followJob(owner, job.id); return did(a.done) })
  const remove = act('Remove the job', (/** @type {Job} */ job) => RunnerService.RemoveJob({ owner, id: job.id }), (a) => did(a.done), {
    confirm: (job) => ({ title: `Remove ${job.title || job.id}?`, text: [running(job) ? 'It runs now, and is stopped first.' : '', job.deletes ? `This also deletes ${job.deletes}.` : 'What it made stays.'].filter(Boolean).join(' '), yes: 'Remove', danger: true }),
  })
  return {
    stop, resume, remove,
    /** @param {Job} job @returns {import('../core/keys.js').Command[]} */
    commands: (job) => [
      { title: job.pauses ? 'Pause' : 'Stop', key: 'x', when: () => job.stoppable, run: () => { stop.run(job) } },
      { title: 'Go on', key: 'u', when: () => job.resumable, run: () => { resume.run(job) } },
      { title: 'Remove', key: 'Delete', danger: true, when: () => job.removable, run: () => { remove.run(job) } },
    ],
  }
}

/** An amount in the unit a job counts in. @param {number} n @param {string} unit */
const amount = (n, unit) => (unit === 'bytes' ? bytes(n) : unit === 'percent' ? `${number(n)}%` : number(n))

/** How far a job is, in words. @param {Job} job */
export function progressWords(job) {
  if (!job.unit) return ''
  const done = job.total && job.unit !== 'percent' ? `${amount(job.done, job.unit)} of ${amount(job.total, job.unit)}` : amount(job.done, job.unit)
  return [done + (['bytes', 'percent'].includes(job.unit) ? '' : ` ${job.unit}`), running(job) && job.left ? `about ${span(job.left)} left` : ''].filter(Boolean).join(', ')
}

/** @param {Job} job */
const share = (job) => (job.unit === 'percent' ? job.done / 100 : job.total ? job.done / job.total : 0)

/** The state of a job with how far it is. @param {() => Job} job */
export const jobProgress = (job) => h('div.jobbar', h('div.row.apart', st(() => markOf(job().state), () => job().phase || job().state), h('span.muted.num', () => progressWords(job()))),
  when(() => !!job().unit && (job().total > 0 || job().unit === 'percent'), () => meter(() => [share(job())], () => progressWords(job()), { small: true, warn: () => job().state === 'failed' })),
  when(() => !!job().error, () => h('p.e', () => job().error)), when(() => !job().error && !!job().detail, () => h('p.help', () => job().detail)))

/** The facts a job has, with the server's titles. @param {Job} job @param {string[]} [without] */
export const factRows = (job, without = []) => /** @type {[string, import('../core/dom.js').Child][]} */ (job.facts.filter((f) => !without.includes(f.key)).map((f) => [f.title, f.value === 'true' ? 'Yes' : f.number === null ? f.value : f.unit === 'bytes' ? bytes(f.number) : f.unit === 'seconds' ? span(f.number * 1000) : f.unit === 'USD' ? number(f.number, { style: 'currency', currency: 'USD', maximumFractionDigits: 4 }) : `${number(f.number)}${f.unit === 'percent' ? '%' : ''}`]))
