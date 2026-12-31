// One schedule: what it does and when, what the person does with it, and the history of its runs.

import { each, h, when } from '../core/dom.js'
import { address } from '../core/router.js'
import { signal, untrack } from '../core/signal.js'
import { CronService } from '../gen/plugins_cron.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did, failed, note as said } from '../link/outcome.js'
import { area, errorOf, form, input, segments, tabs } from '../ui/fields.js'
import { money, number, span } from '../ui/format.js'
import { commandButtons, table } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, code, empty, facts, iconButton, kv, note, outcome, show, st, tag } from '../ui/parts.js'
import { onto } from './fields.js'
import { runs } from './feed.js'
import { savedOutputs } from './output.js'
import { away, markOf, ownZone, runTime, time, toConversation, typedSeconds, wordOf } from './parts.js'
import { opened } from './record.js'
import { standing } from './schedules.js'

/** @typedef {import('../gen/plugins_cron.js').Job} Job */
/** @typedef {import('../core/keys.js').Command} Command */

/**
 * What the person does with a schedule. The server says which of it a schedule takes now (Job.actions).
 * @param {{ jobs: () => Job[], edit: (job: Job) => void }} o
 */
export function jobWork({ edit }) {
  const told = (/** @type {import('../gen/plugins_cron.js').JobResponse} */ a) => (a.failure ? failed(a.failure) : did(a.message))
  const run = act('Run the schedule now', (/** @type {Job} */ job, /** @type {string} */ context) => CronService.Run({ id: job.id, context }), told)
  const cancel = act('Stop the run', (/** @type {Job} */ job) => CronService.Cancel({ id: job.id }), told)
  const pause = act('Pause the schedule', (/** @type {Job} */ job, /** @type {string} */ until, /** @type {string} */ reason) => CronService.Pause({ id: job.id, until, reason }), told)
  const resume = act('Resume the schedule', (/** @type {Job} */ job, /** @type {string} */ until) => CronService.Resume({ id: job.id, until }), told)
  const remove = act('Remove the schedule', (/** @type {Job} */ job) => CronService.Remove({ id: job.id }), told, { confirm: (job) => ({ title: `Remove ${job.title}?`, text: `Its saved outputs, its notes and its incidents go with it.${job.running ? ' The run that goes on now is stopped.' : ''} The conversations of its runs stay.`, yes: 'Remove', danger: true }) })
  const ack = act('Say you know about it', (/** @type {Job} */ job) => CronService.Ack({ id: job.incident?.id ?? '' }), (a) => did(a.said))
  const lift = act('Try the provider now', (/** @type {Job} */ job) => CronService.Lift({ provider: job.heldBy }), (a) => did(a.said))
  const all = [run, cancel, pause, resume, remove, ack, lift]
  const forms = 'A length of time such as 3h, a time such as 9am, or a whole one such as 2027-02-03T09:00.'

  /** @param {string} title @param {Job} job @param {import('../link/act.js').Action<any, any>} action @param {string} submit @param {boolean} [why] */
  const until = (title, job, action, submit, why) => {
    const at = signal(''), reason = signal('')
    dialog(title, (close) => h('div.confirm', form({ action, submit, cancel: close, ready: () => !!at.value.trim(), run: async () => { const o = await action.run(job, at.peek().trim(), reason.peek().trim()); if (o.tone === 'bad') onto(action, 'until'); else close() } },
      input({ label: 'Until', value: at, focus: true, help: forms, error: errorOf(action, 'until') }), why ? input({ label: 'Why', value: reason, help: 'It shows with the schedule while it is paused.' }) : null)))
  }
  const withContext = (/** @type {Job} */ job) => {
    const text = signal('')
    dialog(`Run ${job.title} with a note`, (close) => h('div.confirm', form({ action: run, submit: 'Run it now', cancel: close, ready: () => !!text.value.trim(), run: async () => { if ((await run.run(job, text.peek())).tone !== 'bad') close() } },
      area({ label: 'What this run should know', value: text, focus: true, rows: 4, help: 'It is for this one run and is not kept.' }))))
  }
  /** @param {Job} job @returns {Command[]} */
  const commands = (job) => {
    const can = (/** @type {string} */ a) => job.actions.includes(a)
    return [
      { title: 'Change', key: 'e', when: () => can('edit'), run: () => edit(job) },
      { title: 'Run now', key: 'r', when: () => can('run'), run: () => { run.run(job, '') } },
      { title: 'Stop the run', key: 'x', danger: true, when: () => can('cancel'), run: () => { cancel.run(job) } },
      { title: 'Pause', key: 'p', when: () => can('pause'), run: () => { pause.run(job, '', '') } },
      { title: 'Resume', key: 'p', when: () => can('resume'), run: () => { resume.run(job, '') } },
      { title: 'Schedule it once more', key: 'p', when: () => can('rearm'), run: () => until(`Run ${job.title} once more`, job, resume, 'Schedule it') },
    ]
  }
  /** What is needed now and then. @param {Job} job @returns {Command[]} */
  const more = (job) => {
    const can = (/** @type {string} */ a) => job.actions.includes(a)
    return [
      { title: 'Run it with a note', when: () => can('run'), run: () => withContext(job) },
      { title: 'Pause until a time', when: () => can('pause_until'), run: () => until(`Pause ${job.title} until`, job, pause, 'Pause it', true) },
      { title: 'Resume at a time', when: () => can('resume_at'), run: () => until(`Resume ${job.title} at`, job, resume, 'Resume it then') },
      { title: 'Open its conversation', when: () => can('session'), run: () => toConversation(job.session) },
      { title: 'Remove', key: 'Delete', danger: true, when: () => can('remove'), run: () => { remove.run(job) } },
    ]
  }
  return { all, ack, lift, commands: (/** @type {Job} */ job) => [...commands(job), ...more(job)], main: commands, more }
}

/** @param {() => Job} j @param {ReturnType<typeof jobWork>} work @param {import('../shell/registry.js').Visit} visit */
export function jobDetail(j, work, visit) {
  const id = untrack(j).id
  const part = visit.param('part', 'about')
  return [
    h('div.dh', h('div.row.apart', h('h2', () => j().title, ' ', st(() => standing(j())[0], () => standing(j())[1])), h('div.row', commandButtons(() => work.main(j())),
      iconButton('more', 'More for this schedule', (e) => menu(/** @type {Element} */ (e.currentTarget), () => work.more(untrack(j)))))),
    h('p.help', () => j().meaning)),
    work.all.map(outcome),
    () => warnings(j(), work),
    facts([
      ['Next run', () => (j().state === 'scheduled' && j().nextRun ? h('span', runTime(/** @type {Date} */ (j().nextRun)), h('span.muted', ' ', away(() => j().nextRun))) : j().resumeAt ? h('span', 'It resumes ', time(() => j().resumeAt)) : j().state === 'paused' ? 'None while it is paused' : 'None')],
      ['Last run', () => (j().lastRun ? h('span', time(() => j().lastRun)) : 'It has not run yet')], ['It went', () => j().lastSaid || wordOf(j().lastStatus) || 'Nothing to tell yet'], ['Goes to', () => j().deliverShown],
    ]),
    h('div.innertabs', tabs({ label: 'About the schedule', value: part, options: () => [
      { value: 'about', title: 'What it does', view: () => about(j) },
      { value: 'runs', title: 'History', view: () => history(id, j) },
      { value: 'outputs', title: 'Outputs', view: () => savedOutputs(id) },
      { value: 'incidents', title: 'Failures', count: () => (j().incident ? 1 : null), view: () => incidents(id, j) },
      { value: 'notes', title: 'Notes', view: () => notes(id) },
    ] })),
  ]
}

/** What the person should know about a schedule before anything else. @param {Job} job @param {ReturnType<typeof jobWork>} work */
function warnings(job, work) {
  const line = (/** @type {'warn' | 'need'} */ tone, /** @type {import('../core/dom.js').Child} */ text, /** @type {import('../core/dom.js').Child} */ way = null) => h('div.why', note(tone, h('div.row.apart', h('div', text), way)))
  // An incident is about the runs or about where their results go.
  const lost = !!job.incident && ['delivery', 'undelivered'].includes(job.incident.kind), n = job.incident?.failures ?? 0
  return [
    job.incident ? line('need', [h('strong', lost ? (n > 1 ? `The last ${n} results did not arrive.` : 'The last result did not arrive.') : n > 1 ? `It failed ${n} times in a row.` : 'The last run failed.'), h('div', job.incident.error)], h('div.row', lost ? h('a.btn.sm', { href: address('runs', '', { show: 'undelivered' }) }, 'Show the runs') : null, button({ title: 'I know', run: () => { work.ack.run(job) } }, { small: true, action: work.ack }))) : job.lastError ? line('warn', [h('strong', 'The last run failed.'), h('div', job.lastError)]) : null,
    job.lastDeliveryError && !lost ? line('warn', [h('strong', 'The last result did not arrive.'), h('div', job.lastDeliveryError)], h('a.btn.sm', { href: address('runs', '', { show: 'undelivered' }) }, 'Show the runs')) : null,
    job.lastFireError ? line('warn', [h('strong', 'A run that was due did not start, ', time(() => job.lastFireErrorAt), '.'), h('div', job.lastFireError)]) : null,
    job.heldUntil ? line('warn', [h('strong', `${job.heldBy} is at its limit until `, time(() => job.heldUntil), '.')], button({ title: 'Try now', run: () => { work.lift.run(job) } }, { small: true, action: work.lift })) : null,
    job.retryAt ? line('warn', ['It tries again ', time(() => job.retryAt), `, try ${job.retryAttempt} of ${job.retries}`, job.retryCause ? `: ${wordOf(job.retryCause)}.` : '.']) : null,
    job.queued ? line('warn', 'Another run was asked for. It starts once this one is over.') : null,
    job.pausedReason ? h('p.help.pad', job.pausedReason) : null,
  ]
}

/** @param {() => Job} j */
const about = (j) => h('div.pad.stackish',
  when(() => !!j().prompt, () => () => code(j().prompt, { label: 'What it tells the agent', class: 'answer' })),
  () => (j().nextRuns.length ? h('section', h('div.label', 'The next runs'), h('ol.nexts', j().nextRuns.map((at) => h('li', runTime(at), h('span.muted', ' ', away(() => at))))), h('p.help', `In your time zone, ${ownZone()}.${j().timezone && j().timezone !== ownZone() ? ` The schedule is read in ${j().timezone}.` : ''}`)) : null),
  kv(() => {
    const x = j(), way = (/** @type {string} */ v) => (v === 'on' ? 'Yes' : v === 'off' ? 'No' : '')
    return [
      ['Schedule', x.schedule], ['Repeats', x.repeat], ['Failures go to', x.failureDeliver ? x.failureDeliverShown : ''], ['Skills', x.skills.join(', ')], ['Toolsets', x.restricted ? x.toolsets.join(', ') || 'None' : ''],
      ['Model', x.model ? `${x.model}, ${x.provider}` : 'The model for schedules'], ['Effort', x.effort], ['Speed', x.speed], ['Script', x.script ? `${x.interpreter} ${x.script}`.trim() : ''], ['Agent', x.noAgent ? 'None: the script\'s output is the result' : ''],
      ['Watches', x.monitor], ['Keeps only', x.triage ? `${x.triage.criteria} (from ${x.triage.threshold || 7} of 10)` : ''], ['Reads', [...x.contextFrom.filter((c) => c !== 'self'), ...(x.continuity ? ['its own last output'] : [])].join(', ')],
      ['Folder', x.workdir], ['May change', x.writable.join(', ')], ['Latest start', x.grace ? `${typedSeconds(x.grace)} after the time` : ''], ['Missed while off', x.catchUp === 'run' ? 'Runs once icebath is back' : x.catchUp === 'skip' ? 'Is left out' : 'As the settings say'],
      ['Longest run', x.limit ? typedSeconds(x.limit) : ''], ['Name over results', way(x.wrap)], ['Answers go on from it', way(x.mirror)], ['One conversation', x.attach ? 'Yes' : ''], ['Made', x.created ? runTime(x.created) : ''], ['ID', x.id],
    ]
  }))

/** Every run a schedule had or missed. @param {string} id @param {() => Job} j */
function history(id, j) {
  const which = signal(''), most = signal(100)
  const list = load(() => { runs.value; j().running; return RunnerService.Attempts({ source: 'cron', origin: id, kind: 'run', status: which.value, limit: most.value }) }, { name: 'The history of the schedule', every: 5000 })
  const talks = load(() => { list.value; return RunnerService.Runs({ source: 'cron', origin: id, limit: most.value }) }, { name: 'The conversations of the schedule' })
  /** The conversation a run left, by the run. @param {string} run */
  const left = (run) => talks.value?.runs.find((r) => r.attempt?.run === run)?.session
  return h('div', h('div.set-h.flat', segments({ label: 'Which runs', value: which, options: [{ value: '', title: 'All' }, { value: 'completed', title: 'Completed' }, { value: 'failed', title: 'Failed' }, { value: 'missed', title: 'Missed' }] }), h('span.grow'), h('span.muted.num.count', () => (list.value ? `${number(list.value.total)} on record` : ''))),
    show(list, (now) => [table({
      label: 'The history of the schedule', items: () => now().attempts, key: (a) => a.id, open: opened,
      columns: [
        { title: 'When', width: '180px', cell: (a) => () => { const at = a().started ?? a().scheduled ?? a().claimed; return at ? runTime(at) : '' } },
        { title: 'How it went', width: '140px', cell: (a) => st(() => markOf(a().status), () => wordOf(a().status)) },
        { title: 'About it', class: 'desc', cell: (a) => () => a().error || left(a().run)?.title || (a().outcome ? wordOf(a().outcome) : '') },
        { title: 'Took', right: true, wide: true, cell: (a) => () => (a().started && a().finished ? span(/** @type {Date} */ (a().finished).getTime() - /** @type {Date} */ (a().started).getTime()) : '') },
        { title: 'Messages', right: true, wide: true, cell: (a) => () => { const n = left(a().run)?.messages; return n ? number(n) : '' } },
        { title: 'Cost', right: true, wide: true, cell: (a) => () => (a().cost ? money(a().cost) : '') },
      ],
      empty: () => (which.peek() === 'missed' ? empty('It has missed no run', 'A run is missed when icebath was off at its time, or when the run before it was still going on. What the server did about it stands here.') : empty('No run is on record', 'Run it now, or wait for its time.')),
    }), when(() => now().total > now().attempts.length, () => h('div.pad', button({ title: 'Show more', run: () => { most.update((n) => Math.min(500, n + 200)) } }, { disabled: () => most.value >= 500 })))], { what: 'The history of the schedule' }))
}

/** @param {string} id @param {() => Job} j */
function incidents(id, j) {
  const list = load(() => { j().incident; j().failureStreak; return CronService.Incidents({ job: id }) }, { name: 'The failures of the schedule' })
  const ack = act('Say you know about it', (/** @type {string} */ one) => CronService.Ack({ id: one }), (a) => { list.reload(); return did(a.said) })
  return h('div.pad.stackish', outcome(ack), show(list, (now) => [
    h('p.help', () => (now().failedRuns ? [`${now().failedRuns} ${now().failedRuns === 1 ? 'run' : 'runs'} failed so far, the last `, time(() => now().lastFailedRun), '.'] : 'No run has failed.')),
    each(() => now().incidents, (i) => i.id, (i) => h('div.line', h('div.row.apart', h('div.row', st(() => markOf(i.value.state), () => wordOf(i.value.state)), h('b', () => wordOf(i.value.kind)), () => (i.value.acked ? tag('you know') : null)),
      () => (!i.value.closed && !i.value.acked ? button({ title: 'I know', run: () => { ack.run(i.peek().id) } }, { small: true, action: ack }) : null)),
    h('p.help', () => i.value.error), h('p.help', () => [`${i.value.failures} ${i.value.failures === 1 ? 'failure' : 'failures'}, the first `, time(() => i.value.first), ', the last ', time(() => i.value.last)]))),
    () => (now().incidents.length ? h('p.help', 'Failures of the same kind are one line, and you are told of them once. Saying that you know keeps it quiet until something else goes wrong.') : null),
  ], { what: 'The failures of the schedule' }))
}

/** The notepad the runs of a schedule read and write. @param {string} id */
function notes(id) {
  const list = load(() => CronService.Notes({ id }), { name: 'The notes', every: 15_000 })
  const write = act('Change the note', (/** @type {string} */ key, /** @type {string} */ value, /** @type {string} */ from) => CronService.Note({ id, key, value, from }), (a) => { if (stayed()) list.got(a); return did() })
  const edit = (/** @type {string} */ from, /** @type {string} */ was) => {
    const key = signal(from), value = signal(was)
    dialog(from ? `Change ${from}` : 'New note', (close) => h('div.confirm', form({ action: write, submit: 'Save', cancel: close, ready: () => !!key.value.trim() && !!value.value.trim(), run: async () => {
      const to = key.peek().trim()
      if (!from && to in (list.peek()?.notes ?? {})) { write.outcome.value = failed(`${to} is there already.`, { field: 'key' }); return }
      if ((await write.run(to, value.peek(), from && from !== to ? from : '')).tone !== 'bad') close()
    } }, input({ label: 'Name', value: key, focus: !from, error: errorOf(write, 'key') }), area({ label: 'Text', value, rows: 5, focus: !!from }))))
  }
  const drop = act('Remove the note', (/** @type {string} */ key) => CronService.Note({ id, key, value: '' }), (a, key) => { if (stayed()) list.got(a); return said(`${key} is gone.`) }, { confirm: (key) => ({ title: `Remove the note ${key}?`, text: 'The next runs do not have it any more.', yes: 'Remove', danger: true }) })
  return h('div.pad.stackish', h('div.row.apart', h('p.help', 'What its runs remember from one to the next. You can write here too.'), button({ title: 'Add a note', run: () => edit('', '') }, { small: true })), outcome(drop),
    show(list, (now) => each(() => Object.entries(now().notes).sort(([a], [b]) => a.localeCompare(b)), ([key]) => key, (n) => h('div.line', h('div.row.apart', h('b', () => n.value[0]), h('div.row', button({ title: 'Change', run: () => edit(n.peek()[0], n.peek()[1]) }, { small: true, kind: 'ghost' }), button({ title: 'Remove', run: () => { drop.run(n.peek()[0]) } }, { small: true, kind: 'no', action: drop }))),
      h('p.pre.note-text', () => n.value[1]), h('p.help', time(() => now().updated[n.value[0]]))), () => h('p.help', 'There is no note yet.')), { what: 'The notes' }))
}
