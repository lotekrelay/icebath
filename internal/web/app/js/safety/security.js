// The security check: what it found and what to do about each finding, and the warnings about dangerous code the agent writes.

import { choose, each, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { signal, untrack } from '../core/signal.js'
import { SecurityService } from '../gen/security.js'
import { act } from '../link/act.js'
import { stayed } from '../link/here.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { openChat, openLine, settingLink } from '../shell/nav.js'
import { choices, toggle } from '../ui/fields.js'
import { ago, moment, span } from '../ui/format.js'
import { browse } from '../ui/list.js'
import { button, empty, facts, inline, note, outcome, show, st, tag } from '../ui/parts.js'
import { settingsForm } from '../settingsform/form.js'
import { frame, tabbed } from './frame.js'
import { warnings } from './guidance.js'

/** @typedef {import('../gen/security.js').Finding} Finding */
/** @typedef {import('../gen/security.js').Report} Report */
/** @typedef {import('../link/load.js').Source<import('../gen/security.js').ReportResponse>} Saved */
/** @typedef {import('../link/act.js').Action<any, any>} Action */

/** The settings sections of the page. */
export const SECURITY = ['security', 'security_host', 'security_guidance', 'osv']

/** The severities of the service, the worst first, each with its mark. @type {Record<string, import('../ui/parts.js').Mark>} */
const severities = { critical: 'fail', high: 'fail', medium: 'warn', low: 'off', unknown: 'off' }
/** The ones a check can fail from. The service takes no other. */
const LEAST = ['critical', 'high', 'medium', 'low']

/** @param {import('../shell/registry.js').Visit} visit */
export function securityPage(visit) {
  const tab = visit.param('tab', 'check')
  const saved = load(() => SecurityService.Report({}), { name: 'The last security check' })
  const open = () => (saved.value?.report?.findings ?? []).filter((f) => !f.dismissed)
  return frame({
    title: 'Security check', about: 'What a stranger, or the agent itself, could misuse here',
    main: tabbed({ label: 'Security check', value: tab, options: () => [
      { value: 'check', title: 'Findings', count: () => open().length || null, view: () => check(visit, saved) },
      { value: 'warnings', title: 'Code warnings', view: () => warnings() },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ] }),
  })
}

/** @param {import('../shell/registry.js').Visit} visit @param {Saved} saved */
function check(visit, saved) {
  const offline = signal(false), least = signal(LEAST[0])
  const take = (/** @type {Report | null} */ report) => { if (report && stayed()) saved.got({ report }) }
  const audit = act('Run the security check', () => SecurityService.Audit({ offline: offline.peek(), failOn: least.peek() }), (a) => {
    const r = a.report
    if (!r) return failed('')
    take(r)
    const broken = r.checks.filter((c) => c.failure), n = r.findings.filter((f) => !f.dismissed).length
    const said = `${r.checks.filter((c) => !c.failure && !c.skipped).length} checks ran. ${n ? `${n} ${n === 1 ? 'thing needs' : 'things need'} attention.` : 'They found nothing.'}`
    if (broken.length) return partly(said, { detail: broken.map((c) => `${c.title} could not run: ${c.failure}`) })
    return r.failed ? partly(`${said} At least one is ${least.peek()} or worse.`) : did(said)
  })
  const repair = act('Fix it', (/** @type {Finding[]} */ all) => SecurityService.Repair({ ids: all.map((f) => f.id), failOn: least.peek() }), (a) => {
    take(a.report)
    const bad = a.repaired.filter((r) => r.failure), lines = a.repaired.map((r) => `${r.title}: ${r.failure || r.said}`)
    if (!a.repaired.length) return failed('The server fixed nothing.')
    if (a.repaired.length === 1) return bad.length ? failed(bad[0].failure) : did(a.repaired[0].said)
    return bad.length === a.repaired.length ? failed('None of it could be fixed.', { detail: lines }) : bad.length ? partly(`${bad.length} of ${a.repaired.length} could not be fixed.`, { detail: lines }) : did('All of it is fixed.', { detail: lines })
  }, { confirm: (all) => ({ title: all.length === 1 ? `Fix “${all[0].title}”?` : `Fix ${all.length} findings?`, text: 'This is what icebath does:', yes: 'Fix it', danger: true, body: () => h('ul.todo', all.map((f) => h('li', all.length > 1 ? h('b', f.title) : null, h('p.help', inline(f.repairs))))) }) })
  const dismiss = act('Change what counts', (/** @type {Finding} */ f, /** @type {boolean} */ restore) => SecurityService.Dismiss({ ids: [f.id], restore, failOn: least.peek() }), (a, _, restore) => { take(a.report); return did(restore ? 'It counts again.' : 'It is dismissed. It stays in the list and no longer counts.') }, {
    confirm: (f, restore) => (restore ? null : { title: `Dismiss “${f.title}”?`, text: `It no longer counts, and no alert tells you about it. The risk stays as it is.${f.global ? ' It is about the server\'s computer, so it is dismissed for every profile.' : ''}`, yes: 'Dismiss it', danger: true }),
  })
  const fixable = () => (saved.value?.report?.findings ?? []).filter((f) => !f.dismissed && f.repairs)
  const never = () => empty('This profile was never checked', 'The check looks at its settings, the server\'s computer and the programs icebath runs. It changes nothing.', button({ title: 'Run the check', run: () => { audit.run() } }, { action: audit }))
  return h('div.tabbed',
    h('div.set-h', button({ title: 'Run the check', key: 'r', run: () => { audit.run() } }, { kind: 'go', action: audit }), when(() => fixable().length > 1, () => button({ title: 'Fix all that can be fixed', run: () => { repair.run(untrack(fixable)) } }, { action: repair })),
      h('span.grow'), h('label.row', { title: 'Leaves out the checks that ask the network' }, toggle({ label: 'Stay offline', bare: true, on: () => offline.value, run: (on) => { offline.value = on } }), h('span', 'Stay offline')),
      h('div.row', h('span.muted', 'Fails from'), h('div.short', choices({ label: 'The severity that fails the check', value: least, options: () => LEAST.map((v) => ({ value: v, title: v })) })))),
    when(() => audit.pending.value, () => running(saved)), outcome(audit), outcome(repair), outcome(dismiss),
    show(saved, (now) => choose(() => !!now().report, (has) => (has ? found(visit, () => /** @type {Report} */ (now().report), { repair, dismiss }) : never())), { what: 'The last security check' }))
}

/** What the check does while it runs. The server answers once all of it is done. @param {Saved} saved */
function running(saved) {
  const began = Date.now(), now = clock()
  const n = untrack(() => saved.value?.report?.checks.length ?? 0)
  return h('div.pad', { role: 'status' }, h('div.row', st('run', n ? `${n} checks run` : 'The checks run'), h('span.muted.num', () => span(now.value - began))), h('p.help', 'The answer comes when the last one is done. You can go on elsewhere meanwhile.'))
}

/** @param {import('../shell/registry.js').Visit} visit @param {() => Report} report @param {{ repair: Action, dismiss: Action }} by */
function found(visit, report, { repair, dismiss }) {
  const troubled = () => report().checks.filter((c) => c.failure || c.skipped)
  const summary = () => {
    const bad = troubled().filter((c) => c.failure).length, left = troubled().length - bad
    return ['Checked ', h('b', { title: moment(report().at) }, ago(report().at)), `. ${report().checks.length - troubled().length} checks ran`, bad ? `, ${bad} failed` : '', left ? `, ${left} were left out` : '', '.']
  }
  return h('div.tabbed',
    h('div.row.reportline', h('span.help', summary), h('span.grow'), () => (report().failed ? st('fail', 'Failed') : st('ok', 'Passed'))),
    browse({
      label: 'Findings', items: () => report().findings, key: (f) => f.id, chosen: visit.item, need: (f) => !f.dismissed && severities[f.severity] === 'fail',
      row: (f) => [h('b.clip', () => f().title), () => (f().dismissed ? st('off', 'dismissed') : st(severities[f().severity] ?? 'warn', f().severity)), h('span.muted.clip', () => f().checkTitle)],
      detail: (f) => finding(f, repair, dismiss),
      empty: () => empty('The check found nothing', 'It looks again whenever you run it.'),
    }),
    h('details.checks', h('summary', () => `All ${report().checks.length} checks${troubled().length ? `, ${troubled().length} of them did not run` : ''}`), h('div.checklist', each(() => [...troubled(), ...report().checks.filter((c) => !c.failure && !c.skipped)], (c) => c.name, (c) => h('div.line', h('div.row', st(() => (c.value.failure ? 'fail' : c.value.skipped ? 'off' : c.value.findings ? 'warn' : 'done'), () => c.value.title), () => (c.value.global ? tag('every profile') : null)), h('p.help', () => c.value.failure || c.value.skipped || c.value.looked || (c.value.findings ? `${c.value.findings} found` : 'Nothing found')))))))
}

/** @param {() => Finding} f @param {Action} repair @param {Action} dismiss */
function finding(f, repair, dismiss) {
  const line = () => f().slash.replace(/^\//, '')
  return h('div.scroll',
    h('div.dh', h('h2', () => f().title), h('p.help', () => f().checkTitle)),
    facts([['Severity', () => st(severities[f().severity] ?? 'warn', f().severity)], ['Counts', () => (f().dismissed ? 'No, it was dismissed' : 'Yes')], ['About', () => (f().global ? 'The server\'s computer, in every profile' : 'This profile')]]),
    h('div.pad.stack', h('div', h('div.label', 'What it means'), h('p.prose', () => inline(f().about))), () => (f().fix ? h('div', h('div.label', 'What to do'), h('p.prose', inline(f().fix))) : null),
      () => (f().repairs ? h('div', h('div.label', 'What icebath can do'), h('p.prose', inline(f().repairs))) : note('', 'icebath cannot fix this by itself.')),
      h('div.row.acts', when(() => !!f().repairs && !f().dismissed, () => button({ title: 'Fix it', run: () => { repair.run([untrack(f)]) } }, { kind: 'go', action: repair })),
        () => { const href = f().setting ? settingLink(f().setting) : null; return href ? h('a.btn', { href }, 'Open the setting') : null },
        () => (line() ? button({ title: `/${line()}`, run: () => { const l = untrack(line); if (!openLine(l)) openChat({ text: `/${l}` }) } }, { kind: 'ghost' }) : null),
        when(() => f().dismissed, () => button({ title: 'Count it again', run: () => { dismiss.run(untrack(f), true) } }, { action: dismiss }), () => button({ title: 'Dismiss it', run: () => { dismiss.run(untrack(f), false) } }, { kind: 'no', action: dismiss })))))
}
