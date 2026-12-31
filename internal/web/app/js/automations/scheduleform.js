// The form of a schedule, for a new one and for one that is there. It sends what the person changed, so what another client changed meanwhile stays.

import { h, when } from '../core/dom.js'
import { draft } from '../core/store.js'
import { signal, untrack } from '../core/signal.js'
import { CronService } from '../gen/plugins_cron.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { did, partly } from '../link/outcome.js'
import { area, errorOf, form, input, segments, select } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { choicesOf, destinations, modelField, place, schedule, several, skills, toolsets, zoneField } from './fields.js'
import { linesOf, secondsOf, switchLine, typedSeconds } from './parts.js'

/** @typedef {import('../gen/plugins_cron.js').Job} Job */

/** The fields as a person fills them in, from a schedule that is there or empty for a new one. @param {Job | null} job */
const filled = (job) => ({
  schedule: job?.schedule ?? '', prompt: job?.prompt ?? '', name: job?.name ?? '', deliver: job?.deliver ?? 'origin', failureDeliver: job?.failureDeliver ?? '', timezone: job?.timezone ?? '',
  skills: job?.skills ?? [], restricted: job?.restricted ?? false, toolsets: job?.toolsets ?? [], contextFrom: (job?.contextFrom ?? []).filter((id) => id !== 'self'), continuity: job?.continuity ?? false,
  workdir: job?.workdir ?? '', writable: (job?.writable ?? []).join('\n'), model: job?.model ?? '', provider: job?.provider ?? '', pinned: false, effort: job?.effort ?? '', speed: job?.speed ?? '',
  script: job?.script ?? '', interpreter: job?.interpreter ?? '', noAgent: job?.noAgent ?? false, monitor: job?.monitor ?? '', criteria: job?.triage?.criteria ?? '', threshold: String(job?.triage?.threshold || ''), format: job?.triage?.format ?? '',
  repeatTimes: String(job?.repeatTimes || ''), grace: typedSeconds(job?.grace ?? 0), catchUp: job?.catchUp ?? '', limit: typedSeconds(job?.limit ?? 0), attach: job?.attach ?? false, wrap: job?.wrap ?? '', mirror: job?.mirror ?? '', paused: false, pausedReason: '',
})
/** @typedef {ReturnType<typeof filled>} Filled */

const threeWays = [{ value: '', title: 'As the settings say' }, { value: 'on', title: 'Yes' }, { value: 'off', title: 'No' }]

/**
 * @param {{ job?: Job | null, jobs: () => Job[], done: (id: string) => void }} o jobs are all of the profile, for the ones whose output a run may read.
 */
export function scheduleDialog({ job = null, jobs, done }) {
  const base = filled(job)
  /** The fields. Those of a new schedule are a draft, so they are there again after the dialog was closed. @type {{ [K in keyof Filled]: import('../core/signal.js').Signal<Filled[K]> }} */
  const f = /** @type {any} */ (Object.fromEntries(Object.entries(base).map(([k, v]) => [k, job ? signal(v) : draft(`new schedule ${k}`, v)])))
  const forget = () => { for (const [k, v] of Object.entries(base)) /** @type {any} */ (f)[k].value = v }
  const now = () => /** @type {Filled} */ (Object.fromEntries(Object.entries(f).map(([k, s]) => [k, s.value])))

  /** @returns {import('../link/schema.js').Init<import('../gen/plugins_cron.js').Changes>} */
  const changes = () => {
    const v = now(), was = JSON.stringify
    const moved = (/** @type {(keyof Filled)[]} */ ...keys) => !job || keys.some((k) => was(v[k]) !== was(base[k]))
    const given = (/** @type {(keyof Filled)[]} */ ...keys) => (job ? moved(...keys) : keys.some((k) => was(v[k]) !== was(base[k])))
    /** @type {any} */
    const out = {}
    if (moved('schedule')) out.schedule = v.schedule.trim()
    if (moved('prompt')) out.prompt = v.prompt
    if (moved('deliver')) out.deliver = v.deliver
    for (const k of /** @type {const} */ (['name', 'failureDeliver', 'timezone', 'workdir', 'effort', 'speed', 'script', 'interpreter', 'noAgent', 'monitor', 'continuity', 'catchUp', 'attach', 'wrap', 'mirror'])) if (given(k)) { const x = v[k]; out[k] = typeof x === 'string' ? x.trim() : x }
    if (given('skills')) out.skills = { names: v.skills }
    if (given('contextFrom')) out.contextFrom = { names: v.contextFrom }
    if (given('writable')) out.writable = { names: linesOf(v.writable) }
    if (given('restricted', 'toolsets')) out.toolsets = { restricted: v.restricted, names: v.restricted ? v.toolsets : [] }
    if (given('model', 'provider')) { out.model = v.model; out.provider = v.provider }
    // A schedule without a model of its own follows the main model, or stays on the one that is the main model today.
    if (!v.model && (v.pinned || given('model'))) out.pinned = v.pinned
    if (given('criteria', 'threshold', 'format')) out.triage = { criteria: v.criteria.trim(), threshold: Number(v.threshold) || 0, format: v.format }
    if (given('repeatTimes')) out.repeatTimes = Number(v.repeatTimes) || 0
    if (given('grace')) out.grace = secondsOf(v.grace) ?? 0
    if (given('limit')) out.limit = secondsOf(v.limit) ?? 0
    if (!job && v.paused) { out.paused = true; out.pausedReason = v.pausedReason.trim() }
    return out
  }

  const save = act(job ? 'Save the schedule' : 'Create the schedule', () => CronService.Save({ id: job?.id ?? '', changes: changes() }), (a) => {
    const said = job ? 'The schedule is saved.' : `${a.job?.title || 'The schedule'} is there.`
    return { ...(a.notices.length ? partly(said, { detail: a.notices }) : did(said, { detail: a.job?.meaning })), subject: a.job?.id ?? '' }
  })
  const times = schedule({ value: f.schedule, zone: f.timezone, job: job?.id, focus: true, error: errorOf(save, 'schedule') })
  const results = destinations({ label: 'Where the result goes', value: f.deliver, help: job ? undefined : 'A schedule made here comes from no conversation, so Origin puts its results into a notice in icebath.', error: errorOf(save, 'deliver') })
  const failures = destinations({ label: 'Where a failure is told', value: f.failureDeliver, unset: 'Where the result goes', error: errorOf(save, 'failureDeliver') })
  const effort = choicesOf({ picks: 'effort' }, 'The efforts'), speed = choicesOf({ key: 'cron.speed' }, 'The speeds')
  const length = (/** @type {import('../core/signal.js').Signal<string>} */ s) => () => (secondsOf(s.value) === null ? 'Give a length of time, such as 90s, 30m or 2h.' : '')
  const count = (/** @type {import('../core/signal.js').Signal<string>} */ s, most = Infinity) => () => (/^\d*$/.test(s.value.trim()) && Number(s.value) <= most ? '' : most === Infinity ? 'Give a whole number.' : `Give a whole number up to ${most}.`)
  const wrong = () => [length(f.grace), length(f.limit), count(f.repeatTimes), count(f.threshold, 10)].some((e) => e())
  const orUnset = (/** @type {{ options: () => any[] }} */ of, /** @type {string} */ title) => () => [{ value: '', title }, ...of.options().filter((o) => o.value)]
  /** A part of the form that opens by itself when something in it is set. @param {string} title @param {(keyof Filled)[]} keys @param {...import('../core/dom.js').Child} fields */
  const more = (title, keys, ...fields) => h('details', { open: untrack(() => keys.some((k) => JSON.stringify(f[k].value) !== JSON.stringify(filled(null)[k]))) }, h('summary', title), h('div.inner', fields))
  const taken = async () => { const name = f.name.peek().trim().toLowerCase(); return name && jobs().some((j) => j.id !== job?.id && j.name.toLowerCase() === name) ? save.outcome.peek()?.said ?? '' : '' }

  dialog(job ? `Change ${job.title}` : 'New schedule', (close) => h('div.confirm', form({
    action: save, submit: job ? 'Save' : 'Create it', cancel: close, ready: () => !!f.schedule.value.trim() && (!!f.prompt.value.trim() || f.skills.value.length > 0 || f.noAgent.value) && !wrong(),
    run: async () => {
      const o = await save.run()
      if (o.tone === 'bad') {
        await place(save, { name: taken, schedule: times.check, deliver: results.check, failureDeliver: failures.check })
        // A time that has passed reads well and is refused all the same.
        const refused = save.outcome.peek()
        if (refused && !refused.field && untrack(times.none)) save.outcome.value = { ...refused, field: 'schedule' }
        return
      }
      close()
      tell({ tone: o.tone, said: o.said, detail: o.detail })
      if (!job) forget()
      done(o.subject)
    },
  },
  times.view,
  area({ label: 'What the agent does', value: f.prompt, rows: 5, help: 'Each run starts with this message. The agent does not see your other conversations, so say everything it needs.' }),
  input({ label: 'Name', value: f.name, placeholder: 'The start of the message when it is empty', error: errorOf(save, 'name') }),
  results.view,
  more('What it works with', ['skills', 'restricted', 'contextFrom', 'continuity', 'workdir', 'writable'],
    skills({ value: f.skills, help: 'Each run loads these first.' }),
    switchLine('Only some toolsets', 'With none chosen a run has no tools at all.', () => f.restricted.value, (on) => { f.restricted.value = on }),
    when(() => f.restricted.value, () => toolsets({ value: f.toolsets })),
    switchLine('Read its own last output', 'Each run sees what the one before it said.', () => f.continuity.value, (on) => { f.continuity.value = on }),
    when(() => jobs().some((j) => j.id !== job?.id), () => several({ label: 'Read the last output of', value: f.contextFrom, source: READY, options: () => jobs().filter((j) => j.id !== job?.id).map((j) => ({ value: j.id, title: j.title, about: j.meaning })) })),
    input({ label: 'Folder', value: f.workdir, placeholder: 'The profile\'s', help: 'A whole path on the server\'s computer. Runs start there.' }),
    area({ label: 'Folders it may change without asking', value: f.writable, rows: 2, help: 'One on each line, besides the folder it starts in. Nobody is there to ask while it runs.' })),
  more('The model', ['model', 'effort', 'speed', 'pinned'],
    modelField({ provider: f.provider, model: f.model, unset: 'The model for schedules' }),
    when(() => !f.model.value, () => switchLine('Stay on the main model of today', 'Off follows the main model when you change it.', () => f.pinned.value, (on) => { f.pinned.value = on })),
    select({ label: 'Reasoning effort', value: f.effort, options: orUnset(effort, 'As the model does by itself') }), select({ label: 'Speed', value: f.speed, options: orUnset(speed, 'As the settings say') })),
  more('A script, or something to watch', ['script', 'interpreter', 'noAgent', 'monitor', 'criteria'],
    input({ label: 'Script', value: f.script, placeholder: 'check.py', help: 'A file in the profile\'s scripts folder. It runs first, and the agent reads what it prints.' }),
    when(() => !!f.script.value.trim(), () => [input({ label: 'Interpreter', value: f.interpreter, help: 'Only when the ending of the script does not say it.' }),
      switchLine('Send what the script prints as it is', 'No agent runs, and nothing is paid for.', () => f.noAgent.value, (on) => { f.noAgent.value = on }),
      area({ label: 'Keep only what matters', value: f.criteria, rows: 2, help: 'A rule in plain words. A model gives each item the script prints a mark from 0 to 10, and only the best go on.' }),
      when(() => !!f.criteria.value.trim(), () => [input({ label: 'Lowest mark that is kept', value: f.threshold, placeholder: '7', inputmode: 'numeric', error: count(f.threshold, 10) }), h('div.f', h('div.flabel', 'What is kept is written as'), segments({ label: 'What is kept is written as', value: f.format, options: [{ value: '', title: 'Text' }, { value: 'json', title: 'JSON' }] }))])]),
    input({ label: 'Watch for a change', value: f.monitor, placeholder: 'https://example.com/status', help: 'An address, or a script. The agent runs only when what it gives is not what it gave before.' })),
  more('How often, and when it is late', ['timezone', 'repeatTimes', 'grace', 'catchUp', 'limit'],
    zoneField({ value: f.timezone, help: 'The schedule is read in it.' }),
    input({ label: 'Stop after this many runs', value: f.repeatTimes, placeholder: 'Never', inputmode: 'numeric', error: count(f.repeatTimes) }),
    h('div.f', h('div.flabel', 'A run that was due while icebath was off'), segments({ label: 'A run that was due while icebath was off', value: f.catchUp, options: [{ value: '', title: 'As the settings say' }, { value: 'run', title: 'Runs once it is back' }, { value: 'skip', title: 'Is left out' }] })),
    input({ label: 'Latest start after the time', value: f.grace, placeholder: 'As the settings say', help: 'Later than this a run is left out, such as 10m.', error: length(f.grace) }),
    input({ label: 'Longest a run may take', value: f.limit, placeholder: 'No limit', error: length(f.limit) })),
  more('How results are sent', ['failureDeliver', 'wrap', 'mirror', 'attach'],
    failures.view,
    h('div.f', h('div.flabel', 'The name of the schedule over each result'), segments({ label: 'The name of the schedule over each result', value: f.wrap, options: threeWays })),
    h('div.f', h('div.flabel', 'The chat it goes to can answer it'), segments({ label: 'The chat it goes to can answer it', value: f.mirror, options: threeWays }), h('p.help', 'The result is added to the conversation of that chat, so a reply goes on from it.')),
    switchLine('Every run in one conversation', 'Off gives each run a conversation of its own.', () => f.attach.value, (on) => { f.attach.value = on })),
  job ? null : switchLine('Start it paused', 'It waits until you resume it.', () => f.paused.value, (on) => { f.paused.value = on }),
  when(() => f.paused.value, () => input({ label: 'Why it is paused', value: f.pausedReason })))), { wide: true })
}

/** A source of something the page has already. */
const READY = /** @type {any} */ ({ state: 'ready', value: true, error: null, reload() {} })
