// Microsoft Teams: the summaries of meetings, how each one went, and what the pipeline that makes them still needs.

import { h, when } from '../../core/dom.js'
import { signal, untrack } from '../../core/signal.js'
import { TeamsPipelineService } from '../../gen/plugins_teamspipeline.js'
import { WebhooksService } from '../../gen/plugins_webhooks.js'
import { act } from '../../link/act.js'
import { live } from '../../link/live.js'
import { load } from '../../link/load.js'
import { did, failed, partly } from '../../link/outcome.js'
import { openOutside, settingLink } from '../../shell/nav.js'
import { choices, toggle } from '../../ui/fields.js'
import { ago, moment } from '../../ui/format.js'
import { browse, table } from '../../ui/list.js'
import { button, empty, facts, kv, label, note, outcome, show, st } from '../../ui/parts.js'
import { saveSetting } from '../browser/shared.js'
import { written } from '../parts.js'

/** @typedef {import('../../gen/plugins_teamspipeline.js').Job} Job */
/** @typedef {import('../../gen/plugins_teamspipeline.js').Standing} Standing */
/** @typedef {import('../../ui/parts.js').Mark} Mark */

/** The row that stands for the pipeline itself. */
const PIPELINE = 'pipeline'
/** The setting that turns it on, which TeamsPipelineService names. */
const ENABLED = 'teams_pipeline.enabled'
/** The owner WebhooksService.Renew renews the subscriptions under. */
const OWNER = 'teams_pipeline'

/** How the pipeline stands. Nothing is well while something is missing, whether it runs or not. @param {Standing} s @returns {[Mark, string]} */
export function standingOf(s) {
  if (s.missing || s.problems.length) return [s.enabled ? 'need' : 'warn', s.enabled ? 'cannot work' : 'not set up']
  if (!s.enabled) return ['off', 'off']
  if (!s.running) return ['warn', 'not running']
  return s.warnings.length ? ['warn', 'needs a look'] : ['ok', 'running']
}
/** @param {Job} j @returns {[Mark, string]} */
const jobMark = (j) => [j.status === 'completed' ? 'done' : j.status === 'failed' ? 'fail' : j.status === 'retry_scheduled' ? 'warn' : 'run', j.status.replace(/_/g, ' ')]

/** @param {import('../../shell/registry.js').Visit} visit */
export function teams(visit) {
  const status = visit.param('status')
  const all = live(() => TeamsPipelineService.Watch({ statuses: status.value ? [status.value] : [] }), { name: 'The Teams meetings', final: ['invalid_argument'] })
  return show(all, (now) => {
    const s = () => /** @type {Standing} */ (now().standing)
    return [
      h('div.set-h', () => { const [mark, word] = standingOf(s()); return st(mark, word) }, h('span.grow'), when(() => Object.keys(s().jobs).length > 0, () => choices({ value: status, label: 'Which meetings', options: () => [{ value: '', title: 'Every meeting' }, ...Object.entries(s().jobs).map(([k, n]) => ({ value: k, title: `${k.replace(/_/g, ' ')} (${n})` }))] }))),
      browse({
        label: 'Teams meetings', items: () => [PIPELINE, ...now().jobs.map((j) => j.id)], key: (id) => id, chosen: visit.item, focus: true, need: (id) => (id === PIPELINE ? standingOf(s())[0] === 'need' : now().jobs.find((j) => j.id === id)?.status === 'failed'),
        row: (id) => () => {
          const j = now().jobs.find((x) => x.id === id())
          if (!j) { const [mark, word] = standingOf(s()); return [h('b', 'The pipeline'), st(mark, word), h('span.muted.clip.o-wide', s().missing || s().problems[0] || `Meetings: ${Object.values(s().jobs).reduce((a, b) => a + b, 0)}`)] }
          const [mark, word] = jobMark(j)
          return [h('b.clip', j.title || j.meetingId || j.id), st(mark, word), h('span.muted.clip.o-wide', ago(j.start ?? j.created))]
        },
        detail: (id) => (id() === PIPELINE ? pipeline(s, () => now().jobs.length === 0) : meeting(id(), () => now().jobs.find((j) => j.id === id()))),
      }),
    ]
  }, { what: 'The Teams meetings' })
}

/** @param {() => Standing} s @param {() => boolean} none */
function pipeline(s, none) {
  const said = load(() => { s(); return TeamsPipelineService.Status({}) }, { name: 'The state of the pipeline' })
  const turn = saveSetting('Turn the summaries on or off', (on) => (on ? 'Teams meetings are summarized from here on.' : 'Teams meetings are no longer summarized.'))
  const renew = act('Renew the subscriptions', () => WebhooksService.Renew({ owner: OWNER }), (a) => (a.problems.length || a.lost.length ? partly(a.said, { detail: [...a.problems, ...a.lost.map((x) => `Gone at Microsoft: ${x}`)] }) : did(a.said)))
  const retry = act('Try the last failed meeting again', () => TeamsPipelineService.Run({}), (a) => (a.job?.error ? failed(a.job.error) : did(a.said)))
  return [
    h('div.dh', h('div.row.apart', h('div.row', h('h2', 'The pipeline'), () => { const [mark, word] = standingOf(s()); return st(mark, word) }), toggle({ label: 'Summarize Teams meetings', on: () => s().enabled, run: (on) => { turn.run(ENABLED, on) }, disabled: () => turn.pending.value })), h('p.help.o-lines', () => said.value?.said ?? '')),
    outcome(turn), outcome(renew), outcome(retry),
    h('div.scroll.pad.o-parts',
      when(() => !!s().missing, () => note(s().enabled ? 'need' : 'warn', h('strong', 'Something is missing'), h('p.help', () => s().missing), h('a', { href: settingLink('msgraph') }, 'Open the settings of Microsoft Graph'))),
      () => s().problems.map((p) => note(s().enabled ? 'need' : 'warn', p)), () => s().warnings.map((w) => note('warn', w)),
      when(none, () => empty('No meeting yet', s().missing ? 'Meetings appear here once the pipeline is set up and Microsoft tells icebath of one.' : 'Meetings appear here as Microsoft tells icebath of them.')),
      h('div.row', button({ title: 'Renew the subscriptions', run: () => { renew.run() } }, { action: renew }), when(() => !!s().jobs.failed || !!s().jobs.retry_scheduled, () => button({ title: 'Try the last failed one again', run: () => { retry.run() } }, { action: retry }))),
      s().subscriptions.length ? h('section.o-part', label('Subscriptions at Microsoft Graph'), table({ label: 'Subscriptions', items: () => s().subscriptions, key: (x) => x.id, columns: [
        { title: 'Watches', class: 'name', cell: (x) => () => x().resource }, { title: 'State', cell: (x) => () => st(x().status === 'active' ? 'ok' : 'fail', x().status) }, { title: 'Expires', cell: (x) => () => moment(x().expires) }, { title: 'Last told', wide: true, cell: (x) => () => ago(x().lastNotice) || 'Never' }, { title: 'Renewed', wide: true, cell: (x) => () => ago(x().renewed) || 'Never' }] })) : null,
      kv(() => [['App registration', s().from], ['Tenant', s().tenant], ['Client', s().client], ['Client secret', s().secret ? 'Set, never shown' : 'Not set'], ['Microsoft tells', s().notify ? h('code', s().notify) : 'No address yet'], ['Watches', s().resources.join(', ')], ['Summaries go to', s().deliver || 'Nowhere yet']])),
  ]
}

/** @param {string} id @param {() => Job | undefined} listed */
function meeting(id, listed) {
  // The list tells that something changed, and the meeting itself has the summary.
  const one = load(() => { listed()?.updated?.getTime(); return TeamsPipelineService.Job({ id }) }, { name: 'The meeting' })
  const force = signal(false)
  const run = act('Summarize it again', () => TeamsPipelineService.Run({ id, force: force.peek() }), (a) => { one.reload(); return a.job?.error ? failed(a.job.error, { detail: a.said === a.job.error ? '' : a.said }) : did(a.said) }, {
    confirm: () => (force.peek() ? { title: 'Send the summary again?', text: 'It also goes to the places that already have it.', yes: 'Run it' } : null),
  })
  return show(one, (now) => {
    let last = /** @type {Job} */ (untrack(now).job)
    const j = () => (last = now().job ?? last)
    return [
      h('div.dh', h('div.row.apart', h('div.row', h('h2', () => j().title || j().meetingId || j().id), () => { const [mark, word] = jobMark(j()); return st(mark, word) }), h('div.row', button({ title: 'Run it again', key: 'r', run: () => { run.run() } }, { action: run }), when(() => !!j().joinUrl, () => button({ title: 'Open it in Teams', run: () => openOutside(j().joinUrl) }, { kind: 'ghost' })))),
        h('p.help', () => j().participants.join(', '))),
      outcome(run),
      facts([['Began', () => moment(j().start) || 'Not known'], ['Ended', () => moment(j().end) || 'Not known'], ['Tries', () => String(j().tries)], ['Next try', () => moment(j().next) || 'None planned'], ['Made from', () => (j().strategy === 'transcript_first' ? 'The transcript' : j().strategy === 'recording_stt_fallback' ? 'The recording' : j().strategy || 'Not decided')]]),
      h('div.scroll.pad.o-parts',
        when(() => !!j().error && run.outcome.value?.tone !== 'bad', () => note('need', () => j().error)),
        h('label.row', toggle({ label: 'Send it again to places that have it', bare: true, on: () => force.value, run: (on) => { force.value = on } }), h('span.help', 'Running it again also sends it to the places that have it')),
        h('section.o-part', label('The summary'), () => (j().summary ? written(j().summary) : h('p.help', 'It is not written yet.'))),
        when(() => j().delivered.length > 0, () => h('section.o-part', label('Where it went'), () => j().delivered.map((d) => h('div.line', d)))),
        kv(() => [['Meeting', h('code', j().meetingId)], ['Changed', moment(j().updated)], ['Came in', moment(j().created)]])),
    ]
  }, { what: 'The meeting' })
}
