// Background work of the server, such as a download: how far it is, and pausing, going on and clearing it.

import { h, when } from '../core/dom.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { did } from '../link/outcome.js'
import { bytes, number, span } from '../ui/format.js'
import { button, meter, outcome, st } from '../ui/parts.js'

/** @typedef {import('../gen/runner.js').Job} Job */

const marks = /** @type {Record<string, any>} */ ({ running: 'run', paused: 'warn', stopped: 'off', done: 'done', failed: 'fail', cut: 'fail' })
const words = /** @type {Record<string, string>} */ ({ running: 'working', paused: 'paused', stopped: 'stopped', done: 'done', failed: 'failed', cut: 'cut off' })

/** How far a job is, in words. @param {Job} j */
export function amount(j) {
  if (j.unit === 'bytes') return [j.total ? `${bytes(j.done)} of ${bytes(j.total)}` : j.done ? bytes(j.done) : '', j.state === 'running' && j.rate ? `${bytes(j.rate)} a second` : '', j.state === 'running' && j.left ? `${span(j.left)} left` : ''].filter(Boolean).join(', ')
  if (j.unit === 'percent') return `${number(Math.round(j.done))}%`
  return j.unit && (j.total || j.done) ? `${number(j.done)}${j.total ? ` of ${number(j.total)}` : ''} ${j.unit}` : ''
}

/** What a job can be told to do. The buttons it gives are the ones the server says it takes. */
export function jobActions() {
  const named = (/** @type {Job} */ j) => ({ owner: j.owner, id: j.id })
  return {
    stop: act('Stop the work', (/** @type {Job} */ j) => RunnerService.StopJob(named(j)), () => did()),
    resume: act('Go on with it', (/** @type {Job} */ j) => RunnerService.ResumeJob(named(j)), () => did()),
    remove: act('Remove the work', (/** @type {Job} */ j) => RunnerService.RemoveJob(named(j)), () => did(), {
      confirm: (j) => (j.deletes ? { title: j.state === 'running' || j.state === 'paused' ? `Cancel ${j.title}?` : `Clear ${j.title}?`, text: `The server also deletes ${j.deletes}.`, yes: j.state === 'running' || j.state === 'paused' ? 'Cancel it' : 'Clear it', danger: true } : null) }),
  }
}

/** @param {() => Job} job @param {ReturnType<typeof jobActions>} [do_] */
export function jobCard(job, do_ = jobActions()) {
  const open = () => job().state === 'running' || job().state === 'paused'
  const share = () => (job().unit === 'percent' ? job().done / 100 : job().total ? job().done / job().total : 0)
  return h('div.job', { data: { job: () => job().state } },
    h('div.row.apart', h('span.row.clip', st(() => marks[job().state] ?? 'off', () => words[job().state] ?? job().state), h('b.clip', () => job().title)), h('span.muted.num', () => amount(job()))),
    when(() => open() && (job().total > 0 || job().unit === 'percent'), () => meter(() => [share()], () => `${job().title}: ${Math.round(share() * 100)}%`, { small: true, warn: () => job().state === 'paused' })),
    () => (job().error ? h('p.e', job().error) : [job().phase, job().detail].filter(Boolean).length ? h('p.help', [job().phase, job().detail].filter(Boolean).join('. ')) : null),
    h('div.row.acts',
      when(() => job().state === 'running' && job().stoppable, () => button({ title: 'Stop', run: () => { do_.stop.run(job()) } }, { small: true, action: do_.stop, label: () => (job().pauses ? 'Pause' : 'Stop') })),
      when(() => job().resumable, () => button({ title: 'Go on', run: () => { do_.resume.run(job()) } }, { small: true, action: do_.resume, label: () => (job().state === 'failed' || job().state === 'cut' ? 'Try again' : 'Go on') })),
      when(() => job().removable, () => button({ title: 'Clear', run: () => { do_.remove.run(job()) } }, { small: true, kind: 'ghost', action: do_.remove, label: () => (open() ? 'Cancel' : 'Clear') }))),
    outcome(do_.stop), outcome(do_.resume), outcome(do_.remove))
}
