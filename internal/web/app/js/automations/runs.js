// Runs: everything the agent did without a person at the keyboard, the newest first, with what started it, how it went, where its result went and
// what it said. The parts beside the runs are what waits to be delivered, the places results go to, and the whole record.

import { h, when } from '../core/dom.js'
import { effect, signal, untrack } from '../core/signal.js'
import { address } from '../core/router.js'
import { CronService } from '../gen/plugins_cron.js'
import { RunnerService } from '../gen/runner.js'
import { act } from '../link/act.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead } from '../shell/layout.js'
import { dialog } from '../ui/overlay.js'
import { area, choices, form, search, segments } from '../ui/fields.js'
import { money, number, span } from '../ui/format.js'
import { browse, commandButtons, intoList } from '../ui/list.js'
import { button, empty, facts, note, outcome, show, st } from '../ui/parts.js'
import { deliveries, destinationsPart } from './deliveries.js'
import { active, dropping, originLink, resending, runs } from './feed.js'
import { record } from './record.js'
import { answerOf, answerView } from './output.js'
import { away, liked, markOf, time, toConversation, views, wordOf } from './parts.js'

/** @typedef {import('../gen/runner.js').Run} Run */
/** @typedef {import('../gen/runner.js').Sending} Sending */

const all = () => [...(runs.value?.live ?? []), ...(runs.value?.recent ?? [])].sort((a, b) => (b.started?.getTime() ?? 0) - (a.started?.getTime() ?? 0))

/** Whether a delivery needs the person. @param {Sending} s */
const undelivered = (s) => !s.delivered && !s.next && (!!s.error || s.unknown)

/** How the delivery of one run stands, in a word for its row. @param {Run} r */
function delivered(r) {
  if (!r.sent.length) return null
  const bad = r.sent.filter(undelivered).length
  if (bad) return st('fail', 'not delivered')
  if (r.sent.some((s) => !s.delivered && s.error)) return st('warn', 'trying again')
  if (r.sent.some((s) => !s.delivered)) return st('off', 'to be delivered')
  return h('span.muted', 'delivered')
}

/** @param {import('../shell/registry.js').Visit} visit */
export function runsPage(visit) {
  finding(visit)
  return layout({
    head: pageHead({ title: 'Runs', about: 'What the agent did on its own' }),
    main: views('Runs', visit, () => [
      { value: 'runs', title: 'Runs', count: () => runs.value?.live.length || null, view: () => list(visit) },
      { value: 'deliveries', title: 'Deliveries', view: () => deliveries(visit) },
      { value: 'places', title: 'Destinations', view: destinationsPart },
      { value: 'record', title: 'Record', view: () => record(visit) },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ]),
  })
}

/** Opens the run that made a conversation, for ?session=<id>, which other pages link to. @param {import('../shell/registry.js').Visit} visit */
function finding(visit) {
  const session = visit.param('session')
  const find = act('Find the run', (/** @type {string} */ id) => RunnerService.RunOf({ session: id }), (a, id) => {
    if (!a.found || !a.attempt) return did(`No run made the conversation ${id}.`)
    if (stayed()) visit.go(a.attempt.run)
    return did()
  })
  effect(() => { const id = session.value; if (id) untrack(() => { session.value = ''; find.run(id) }) })
}

const shownStates = [{ value: '', title: 'All' }, { value: 'active', title: 'Going on' }, { value: 'failed', title: 'Failed' }, { value: 'undelivered', title: 'Not delivered' }]

/** @param {import('../shell/registry.js').Visit} visit */
function list(visit) {
  const query = signal(''), which = visit.param('show'), source = liked('source', '')
  const sources = () => [...new Map(all().map((r) => [r.source, r.sourceTitle || r.source]))].map(([value, title]) => ({ value, title }))
  const shown = () => {
    const q = query.value.trim().toLowerCase(), w = which.value, from = sources().some((s) => s.value === source.value) ? source.value : ''
    return all().filter((r) => (!from || r.source === from) && (!q || `${r.title} ${r.sourceTitle} ${r.reply} ${r.failure}`.toLowerCase().includes(q))
      && (!w || (w === 'active' ? active(r) : w === 'failed' ? ['failed', 'interrupted'].includes(r.state) : r.sent.some(undelivered))))
  }
  /** @type {HTMLElement} */
  let el
  const cancel = stopping()
  return show(runs, () => h('div.viewfill', { ref: (/** @type {any} */ x) => { el = x } },
    when(() => all().length > 0, () => h('div.set-h.flat', search({ value: query, label: 'Find a run', ondown: () => intoList(el) }), segments({ label: 'Which runs', value: which, options: shownStates }),
      when(() => sources().length > 1, () => h('div.pickone', choices({ label: 'What started them', value: source, options: () => [{ value: '', title: 'Started by anything' }, ...sources()] }))))),
    browse({
      label: 'Runs', items: shown, key: (r) => r.id, chosen: visit.item, focus: true, need: (r) => r.state === 'failed' || r.sent.some(undelivered),
      row: (r) => [h('b.clip', () => r().title || r().sourceTitle), st(() => markOf(r().state), () => wordOf(r().state)), h('span.muted.clip', () => r().sourceTitle, () => (r().started ? [', ', away(() => r().started)] : null)), () => delivered(r())],
      commands: (r) => [
        { title: 'Read what it said', run: () => { const text = /** @type {HTMLElement | null} */ (el.querySelector('.d .spoken')); text?.focus(); text?.scrollIntoView({ block: 'nearest' }) } },
        { title: 'Open the conversation', key: 'o', when: () => !!r.session, run: () => toConversation(r.session) },
        { title: 'Stop', key: 'x', danger: true, when: () => active(r), run: () => stopDialog(r, cancel) },
      ],
      detail: (r) => detail(r, visit, cancel),
      empty: () => (all().length ? empty('No run is like that', null, button({ title: 'Show every run', run: () => { query.value = ''; which.value = ''; source.value = '' } }))
        : empty('Nothing has run on its own yet', 'A schedule, a webhook, a loop or a batch has the agent work without you. Each time one does, the run is here with what it said and where that went.',
          h('a.btn.go', { href: address('schedules', '', { new: '1' }) }, 'Schedule something'), h('a.btn', { href: address('webhooks') }, 'Webhooks'), h('a.btn', { href: address('loops') }, 'Loops'))),
    })), { what: 'The runs' })
}

const stopping = () => act('Stop the run', (/** @type {string} */ id, /** @type {string} */ reason) => RunnerService.Cancel({ id, reason }), (a) => did(a.message))

/** @param {Run} run @param {ReturnType<typeof stopping>} cancel */
function stopDialog(run, cancel) {
  const reason = signal('')
  dialog(`Stop ${run.title || run.sourceTitle}?`, (close) => h('div.confirm', form({ action: cancel, submit: 'Stop the run', danger: true, cancel: close, run: async () => { if ((await cancel.run(run.id, reason.peek().trim())).tone !== 'bad') close() } },
    area({ label: 'Why', value: reason, rows: 2, focus: true, help: 'It is kept in the history of the run and in the notice about it. You can leave it empty.' }))))
}

/** @param {() => Run} r @param {import('../shell/registry.js').Visit} visit @param {ReturnType<typeof stopping>} cancel */
function detail(r, visit, cancel) {
  const id = untrack(r).id
  // The record says what the run belongs to and what it used. It is read again once the run ended.
  const attempts = load(() => { r().state; return RunnerService.Attempts({ run: id, kind: 'run', limit: 50 }) }, { name: 'The record of the run', every: 10_000 })
  const last = () => attempts.value?.attempts[0]
  const origin = () => last()?.origin ?? ''
  const again = act('Run it again', () => CronService.Run({ id: untrack(origin) }), (a) => did(a.message))
  const answer = answerOf(() => { const now = r(); return { id: now.id, session: now.session, reply: now.reply, source: now.source, started: now.started, active: active(now) } }, origin)
  const resend = resending(), drop = dropping()
  const used = () => { const a = last(); return a && (a.inputTokens || a.outputTokens) ? `${number(a.inputTokens)} in, ${number(a.outputTokens)} out${a.cost ? `, ${money(a.cost)}` : ''}` : '' }
  const from = () => { const to = originLink(r().source, origin()); return to ? h('a', { href: to }, r().sourceTitle) : r().sourceTitle || r().source }
  return [
    h('div.dh', h('div.row.apart', h('h2', () => r().title || r().sourceTitle, ' ', st(() => markOf(r().state), () => wordOf(r().state))), h('div.row',
      when(() => r().source === 'cron' && !!origin() && !active(r()), () => button({ title: 'Run it again', key: 'r', run: () => { again.run() } }, { action: again })),
      commandButtons(() => [{ title: 'Open the conversation', key: 'o', when: () => !!r().session, run: () => toConversation(untrack(r).session) }, { title: 'Stop', key: 'x', danger: true, when: () => active(r()), run: () => stopDialog(untrack(r), cancel) }])))),
    outcome(cancel), outcome(again), outcome(resend), outcome(drop),
    h('div.scroll',
      when(() => !!r().failure, () => h('div.why', note(r().state === 'stopped' ? 'warn' : 'need', h('div', h('strong', () => r().failure)), () => nextStep(r(), origin())))),
      facts([['Started by', from], ['Started', time(() => r().started)], ['Took', () => (r().started && r().ended ? span(/** @type {Date} */ (r().ended).getTime() - /** @type {Date} */ (r().started).getTime()) : active(r()) ? 'Still going on' : '')],
        ['Goes to', () => r().deliverShown], ['Try', () => (r().attempt > 1 ? number(r().attempt) : '1')], ['Used', () => used() || 'Nothing counted']]),
      when(() => r().elsewhere, () => h('p.help.pad', 'Another icebath process runs it. Stopping it takes a few seconds.')),
      when(() => r().sent.length > 0, () => h('section.part', h('div.label', 'Where the result went'), () => r().sent.map((s) => sending(s, resend, drop)))),
      h('section.part', h('div.label', 'What it said'), answerView(answer, () => active(r()))),
      when(() => (attempts.value?.attempts.length ?? 0) > 1, () => h('section.part', h('div.label', 'Its tries'), () => attempts.value?.attempts.map((a) => h('div.row.apart.line', h('div.row', st(markOf(a.status), wordOf(a.status)), h('span', `Try ${a.number}`), h('span.help', a.error)), h('span.muted', time(() => a.started ?? a.claimed))))))),
  ]
}

/** What the person does about a run that failed. The server's sentence stands above it. @param {Run} r @param {string} origin */
function nextStep(r, origin) {
  const to = originLink(r.source, origin)
  return h('p.help', r.state === 'stopped' ? 'It was stopped before it was done.' : r.session ? 'The conversation shows how far it came.' : 'It ended before a conversation began.', ' ',
    r.source === 'cron' ? ['Run it again, or ', to ? h('a', { href: to }, 'change the schedule') : 'change the schedule', ' first.'] : r.source === 'batch' ? [to ? h('a', { href: to }, 'Go on with the batch') : 'Go on with the batch', ' to run its failed rows again.']
      : r.source === 'webhook' ? [to ? h('a', { href: to }, 'Send the webhook a test') : 'Send the webhook a test', ' once it is fixed.'] : to ? [h('a', { href: to }, 'Look at what started it'), '.'] : '')
}

/** One place a result went to. @param {Sending} s @param {ReturnType<typeof resending>} resend @param {ReturnType<typeof dropping>} drop */
function sending(s, resend, drop) {
  const [mark, word] = /** @type {[import('../ui/parts.js').Mark, string]} */ (s.delivered ? ['done', 'delivered'] : s.unknown ? ['warn', 'unknown'] : s.held ? ['warn', 'held'] : s.next ? ['warn', 'trying again'] : s.error ? ['fail', 'failed'] : ['run', 'on its way'])
  return h('div.delivery', h('div.row.apart', h('div.row', st(mark, word), h('b', s.shown || s.address), s.failure ? h('span.muted', 'about the failure') : null),
    h('div.row', s.resendable ? button({ title: 'Send again', run: () => { resend.run(s.id) } }, { small: true, action: resend }) : null, s.droppable ? button({ title: 'Do not send', run: () => { drop.run(s.id) } }, { small: true, kind: 'no', action: drop }) : null)),
  s.error ? h('p.e', s.error) : null, s.held ? h('p.help', s.held) : null, s.unknown ? h('p.help', 'icebath stopped while it was sent, so it may have arrived.') : null,
  h('p.help', [s.shown && s.shown !== s.address ? s.address : '', s.tries > 1 || (!s.delivered && s.tries) ? `${s.tries} ${s.tries === 1 ? 'try' : 'tries'}` : ''].filter(Boolean).join(', '), s.next ? [' next try ', time(() => s.next)] : null))
}
