// Exports: every way telemetry leaves this server, each with what leaves, where it goes and how its delivery stands.

import { choose, each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { ConfigService } from '../gen/config.js'
import { MonitoringService } from '../gen/monitoring.js'
import { Mark as Told } from '../gen/status.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed, note as nothing, partly } from '../link/outcome.js'
import { settled } from '../core/settled.js'
import { settingLink } from '../shell/nav.js'
import { search, segments, toggle } from '../ui/fields.js'
import { moment, number, span } from '../ui/format.js'
import { browse, commandButtons, table } from '../ui/list.js'
import { button, copyButton, empty, facts, kv, note, outcome, show, st } from '../ui/parts.js'
import { part } from './health.js'
import { ofProfile, reveal, sheet, since } from './common.js'

/** @typedef {import('../gen/monitoring.js').Export} Export */
/** @typedef {import('../gen/monitoring.js').Signal} Kind */

/** @type {Record<string, import('./common.js').Mark>} */
const marks = { [Told.GOOD]: 'ok', [Told.OFF]: 'off', [Told.WARN]: 'warn', [Told.BAD]: 'fail', [Told.UNSPECIFIED]: 'off' }

export function telemetryPart() {
  const all = live(() => MonitoringService.Watch({}), { name: 'What is exported' })
  const view = signal('exports'), chosen = signal('')
  return [h('div.set-h', segments({ label: 'Part of the telemetry', value: view, options: [{ value: 'exports', title: 'Where it goes' }, { value: 'measures', title: 'Measurements' }, { value: 'events', title: 'Events' }, { value: 'names', title: 'What names this server' }] })),
    choose(() => view.value, (now) => (now === 'measures' ? measuresPart() : now === 'events' ? eventsPart() : now === 'names' ? namesPart(all) : exportsPart(all, chosen)))]
}

/** @param {import('../link/load.js').Source<import('../gen/monitoring.js').OverviewResponse>} all @param {{ value: string }} chosen */
function exportsPart(all, chosen) {
  const turn = act('Change the export', (/** @type {Export} */ e) => ConfigService.Set({ key: e.setting, value: String(!e.enabled) }), (a) => did(a.note), {
    // Turning one on sends something away, which the server asks about itself. What would leave is on the page beside it.
    confirm: (e) => (e.enabled ? { title: `Turn ${e.title} off?`, text: e.confirm, yes: 'Turn it off', danger: true } : null) })
  const test = act('Test the export', (/** @type {Export} */ e) => MonitoringService.Test({ export: e.name }), (a) => {
    const said = a.tried.map((t) => `${t.signal}: ${t.said || (t.went ? 'it arrived' : 'it did not arrive')}`), sent = a.tried.filter((t) => !t.skipped), bad = sent.filter((t) => !t.went)
    if (!sent.length) return nothing('Nothing was sent.', { detail: said })
    return bad.length ? (bad.length < sent.length ? partly : failed)(bad.length < sent.length ? 'Part of the test did not arrive.' : 'The test did not arrive.', { detail: said }) : did('The test arrived.', { detail: said })
  })
  const flush = act('Send what waits', (/** @type {Export} */ e) => MonitoringService.Flush({ export: e.name }), (a) => {
    const said = a.flushed.map((f) => f.said)
    return a.flushed.some((f) => !f.went && !f.skipped) ? failed(said.join('\n')) : a.flushed.every((f) => f.skipped) ? nothing(said.join('\n')) : did(said.join('\n'))
  })
  const secret = ofProfile(''), named = signal('')
  const token = act('Show the token', () => MonitoringService.Token({}), (a) => { secret.value = a.token; named.value = a.variable; return did() }, { confirm: () => ({ title: 'Show the token?', text: 'Whoever has it can read the measurements of every profile. When there is none yet, one is made and saved.', yes: 'Show it' }) })
  const commands = (/** @type {Export} */ e) => [
    { title: e.enabled ? 'Turn it off' : 'Turn it on', key: 't', when: () => !!e.setting, run: () => { turn.run(e) } },
    { title: 'Send a test', key: 'n', when: () => !e.scrape, run: () => { test.run(e) } },
    { title: 'Send what waits', key: 'w', when: () => !e.scrape && e.on, run: () => { flush.run(e) } },
    { title: 'Show the token', key: 'k', when: () => e.scrape?.access === 'token', run: () => { token.run() } },
  ]
  return h('div.sys-fill', show(all, (now) => browse({
    label: 'Exports', items: () => now().exports, key: (e) => `${e.name} ${e.profile}`, chosen, focus: true, commands, need: (e) => e.problems.length > 0,
    row: (e) => [h('b', () => e().title), st(() => marks[e().mark], () => (e().on ? 'on' : e().enabled ? 'held' : 'off')), h('span.muted.sys-two', () => e().headline)],
    detail: (e) => h('div.scroll',
      h('div.dh', h('div.row.apart', h('h2', () => e().title), toggle({ label: `Export to ${e().title}`, on: () => e().enabled, run: () => { turn.run(e()) }, disabled: () => !e().setting || turn.pending.value })), h('p.help', st(() => marks[e().mark], () => e().headline))),
      commandButtons(() => commands(e())), outcome(turn), outcome(test), outcome(flush), outcome(token),
      when(() => !!secret.value && !!e().scrape, () => part('The token', h('div.sys-secret', h('code', secret), copyButton(() => secret.value)), h('p.help', 'It is saved as ', h('code', named), '. A scraper sends it as ', h('code', 'Authorization: Bearer'), '.'))),
      each(() => e().problems, (_, i) => i, (p) => note('need', () => reveal(p.value))), each(() => e().warnings, (_, i) => i, (p) => note('warn', () => reveal(p.value))),
      part(() => (e().on ? 'What leaves' : 'What would leave'), h('p.prose.pre', () => e().leaves), when(() => !!e().off, () => h('p.help', () => e().off))),
      when(() => !!e().scrape, () => part('Where it is read', facts([['Address', h('code', () => e().scrape?.at || 'The server listens on no address')], ['Who may read it', () => ({ token: 'whoever sends the token', local: 'programs of this computer', open: 'everyone who reaches it' })[e().scrape?.access ?? ''] ?? e().scrape?.access ?? ''], ['Token', () => (e().scrape?.token ? 'made' : 'none yet')]]))),
      when(() => !e().scrape, () => part('How it goes', facts([['Being recorded', () => number(e().open)], ['Waiting', () => (e().queue ? `${number(e().queued)} of ${number(e().queue)}` : number(e().queued))], ['Sent again after a failure', () => number(e().retrying)], ['Kept on disk', () => number(e().spooled)], ['Dropped', () => number(e().dropped)], ['Sent every', () => (e().interval ? span(e().interval ?? 0) : '')]].filter((r) => r[1] !== '').map((r) => /** @type {[string, any]} */ (r))))),
      when(() => e().signals.length > 0, () => part('Each kind', table({ label: 'Each kind', items: () => e().signals, key: (s) => s.name, columns: [
        { title: 'Kind', class: 'name', cell: (s) => () => s().name }, { title: 'Last', cell: (s) => () => (s().failure ? st('fail', 'failed') : s().last ? st('done', since(() => s().last)) : st('off', s().sent ? 'nothing yet' : 'off')) },
        { title: 'Taken', right: true, cell: (s) => () => number(s().taken) }, { title: 'Refused', right: true, wide: true, cell: (s) => () => number(s().refused) }, { title: 'Lost', right: true, cell: (s) => () => number(s().lost) },
        { title: 'Where', class: 'desc', wide: true, cell: (s) => () => s().failure || [s().where, s().protocol].filter(Boolean).join(', ') }] }))),
      when(() => e().facts.length > 0, () => part('Its setup', kv(() => e().facts.map((f) => [f.name, f.value])))),
      when(() => !!e().setting && !!settingLink(e().setting), () => h('p.help.pad', h('a', { href: () => settingLink(e().setting) }, 'Its settings')))),
    empty: () => empty('Nothing can leave this server', 'No export is part of this build, and no extension brings one.'),
  }), { what: 'What is exported' }))
}

/** @param {import('../link/load.js').Source<import('../gen/monitoring.js').OverviewResponse>} all */
const namesPart = (all) => sheet(show(all, (now) => [
  h('p.prose.pad', 'Everything exported says where it comes from with these. None of them is a name of yours or of this computer unless you set it.'),
  h('div.sys-report', h('section', h('h2', 'Identifiers'), each(() => now().ids, (i) => `${i.what} ${i.id}`, (i) => h('div.sys-line', h('span.k', () => i.value.what), h('div.v', h('code', () => i.value.id))))),
    h('section', h('h2', 'Attributes'), each(() => now().resource, (a) => a.key, (a) => h('div.sys-line', h('span.k', () => a.value.key), h('div.v', () => reveal(a.value.value)))))),
  each(() => now().unsent, (_, i) => i, (u) => note('warn', () => reveal(u.value))),
], { what: 'What is exported' }))

function measuresPart() {
  const query = signal(''), word = settled(() => query.value.trim(), 200)
  const all = load(() => MonitoringService.Measures({ word: word.value ?? '' }), { every: 5000, name: 'The measurements' })
  const value = (/** @type {import('../gen/monitoring.js').Point} */ p, /** @type {string} */ unit) => (p.buckets.length ? `${number(p.buckets.reduce((a, b) => a + b, 0))} times, ${number(p.sum, { maximumFractionDigits: 3 })} in all` : number(p.value, { maximumFractionDigits: 3 })) + (unit && unit !== '1' ? ` ${unit}` : '')
  const flat = () => (all.value?.measures ?? []).flatMap((m) => m.points.map((p, i) => ({ key: `${m.name} ${i} ${p.labels.map((l) => l.value).join(' ')}`, m, p })))
  return [h('div.set-h', search({ value: query, label: 'Find a measurement' })), sheet(show(all, () => table({ label: 'Measurements', items: flat, key: (x) => x.key, group: (x) => `${x.m.name}  ${x.m.about}`, columns: [
    { title: 'For', class: 'name', cell: (x) => () => x().p.labels.map((l) => `${l.name}=${reveal(l.value)}`).join('  ') || 'everything' }, { title: 'Kind', wide: true, cell: (x) => () => x().m.kind }, { title: 'Value', right: true, cell: (x) => () => value(x().p, x().m.unit) }],
  empty: () => empty('No measurement has this name', null, button({ title: 'Show all of them', run: () => { query.value = '' } })) }), { what: 'The measurements' }))]
}

function eventsPart() {
  const all = load(() => MonitoringService.Events({}), { every: 5000, name: 'The events' })
  return sheet(show(all, (now) => table({ label: 'Events', items: () => now().events.map((e, i) => ({ e, i })).reverse(), key: (x) => `${x.i} ${x.e.at?.getTime() ?? 0} ${x.e.name}`, columns: [
    { title: 'When', cell: (x) => () => moment(x().e.at) }, { title: 'Event', class: 'name', cell: (x) => st(/** @type {any} */ ({ info: 'ok', warning: 'warn', error: 'fail' })[x().e.severity] ?? 'off', x().e.name) },
    { title: 'More about it', class: 'desc', wide: true, cell: (x) => () => reveal([x().e.cause, ...x().e.labels.map((l) => `${l.name}=${l.value}`), ...x().e.values.map((v) => `${v.name}=${number(v.value)}`)].filter(Boolean).join('  ')) }],
  empty: () => empty('No event yet', 'What the server notes about its own work shows here, the newest first.') }), { what: 'The events' }))
}
