// Computer use: the driver that lets the agent use the apps on the server's computer, what it needs, and whether it is well.

import { choose, each, h, when } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { effect, signal } from '../../core/signal.js'
import { CheckStatus, ComputerUseService, FactState, PermissionState, Serving, Verdict } from '../../gen/plugins_computeruse.js'
import { act } from '../../link/act.js'
import { here, stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, partly } from '../../link/outcome.js'
import { table } from '../../ui/list.js'
import { button, empty, facts, kv, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { saveSetting } from '../browser/shared.js'

/** @typedef {import('../../ui/parts.js').Mark} Mark */
/** @typedef {import('../../gen/plugins_computeruse.js').DriverStatus} DriverStatus */
/** @typedef {import('../../gen/plugins_computeruse.js').DoctorResponse} DoctorResponse */

/** The program of the driver that comes with icebath, as the page Programs lists it. */
const PROGRAM = 'cua-driver'
/** The setting that selects a driver by its name. */
const CHOICE = 'tools.computer_use.backend'

/** @param {DriverStatus} s @returns {{ mark: Mark, word: string }} */
function standing(s) {
  if (s.problem) return { mark: 'fail', word: 'not found' }
  if (!s.supported) return { mark: 'off', word: 'not for this system' }
  if (!s.installed) return { mark: 'warn', word: 'not installed' }
  return s.ready ? { mark: 'ok', word: 'ready' } : { mark: 'warn', word: 'not ready' }
}
const serving = /** @type {Record<string, string>} */ ({ [Serving.UP]: 'Answers', [Serving.DOWN]: 'Does not answer', [Serving.UNKNOWN]: 'It could not tell', [Serving.UNSPECIFIED]: 'Not checked' })
const factMarks = /** @type {Record<string, Mark>} */ ({ [FactState.GOOD]: 'ok', [FactState.BAD]: 'fail', [FactState.UNKNOWN]: 'warn', [FactState.UNSPECIFIED]: '' })
const checks = /** @type {Record<string, [Mark, string]>} */ ({ [CheckStatus.PASS]: ['done', 'passed'], [CheckStatus.WARN]: ['warn', 'a problem'], [CheckStatus.FAIL]: ['fail', 'failed'], [CheckStatus.SKIP]: ['off', 'skipped'] })
const verdicts = /** @type {Record<string, [Mark, string]>} */ ({ [Verdict.OK]: ['ok', 'The driver works.'], [Verdict.DEGRADED]: ['warn', 'The driver works in part: some checks failed.'], [Verdict.FAILED]: ['fail', 'The driver does not work.'], [Verdict.UNAVAILABLE]: ['fail', 'The checks could not run.'] })
const permissionStates = /** @type {Record<string, [Mark, string]>} */ ({ [PermissionState.GRANTED]: ['ok', 'granted'], [PermissionState.DENIED]: ['need', 'missing'], [PermissionState.UNKNOWN]: ['warn', 'not known'] })
const steps = (/** @type {string[]} */ fixes) => (fixes.length ? h('ol.o-fixes', fixes.map((f) => h('li', f))) : null)

export function computer() {
  const status = load(() => ComputerUseService.Status({}), { name: 'Computer use' })
  const permissions = load(() => ComputerUseService.Permissions({}), { name: 'The permissions of the driver' })
  const drivers = load(() => ComputerUseService.Drivers({}), { name: 'The drivers' })
  const again = () => { status.reload(); permissions.reload(); drivers.reload() }
  const use = saveSetting('Choose the driver', () => 'New sessions use this driver.', again)
  const report = signal(/** @type {DoctorResponse | null} */ (null))
  // What was found in one profile says nothing about another.
  effect(() => { here.profile.value; report.value = null })
  const check = act('Check the driver', (/** @type {string[]} */ include) => ComputerUseService.Doctor({ include }), (a, include) => {
    if (!stayed()) return did()
    const before = report.peek()
    // One check that ran again takes its place in the whole report.
    report.value = include.length && before ? { ...a, checks: before.checks.map((c) => a.checks.find((x) => x.name === c.name) ?? c) } : a
    return a.problem && a.verdict !== Verdict.UNAVAILABLE ? partly(a.problem) : did()
  })
  const grant = act('Ask for the permission', (/** @type {string} */ permission) => ComputerUseService.Grant({ permission }), (a, asked) => {
    again()
    if (a.problem) return partly(a.problem, { detail: a.fixes })
    const missing = a.permissions.filter((p) => p.state !== PermissionState.GRANTED && (!asked || p.name === asked))
    return missing.length ? partly(`Still missing: ${missing.map((p) => p.title || p.name).join(', ')}.`, { detail: missing.map((p) => p.how) }) : did('The driver has what it asked for.')
  })
  return h('div.pad.o-parts',
    h('section.o-part', label('The driver in use'), show(status, (now) => h('div.stack',
      h('div.row.apart', h('div.row', h('b', () => now().title || now().name), () => { const { mark, word } = standing(now()); return st(mark, word) }), button({ title: 'Check it', key: 'c', run: () => { check.run([]) } }, { action: check, disabled: () => !now().doctor })),
      when(() => !!now().problem, () => note('need', () => now().problem)),
      when(() => !now().problem && now().supported && !now().installed, () => note('warn', 'Its program is not on the server\'s computer. ', h('a', { href: address('programs', PROGRAM) }, 'Programs'), ' installs what icebath manages, and the setting Custom driver names a program of your own.')),
      when(() => now().sandboxed, () => note('', 'The sessions of this profile use the driver inside their sandbox, which brings its own copy. What is said here is about the server\'s computer.')),
      facts([['Version', () => now().version || 'Not known'], ['Its server', () => serving[now().running]], ['Comes from', () => (now().builtin ? 'icebath' : now().extensionTitle || now().extension || 'Not known')], ['System', () => now().platform]]),
      kv(() => [['Program', now().program ? h('span', h('code', now().program), now().custom ? ' (your own, which icebath does not update)' : '') : ''], .../** @type {[string, any][]} */ (now().facts.map((f) => [f.title || f.name, h('span', st(factMarks[f.state] ?? '', f.value), f.fix ? h('p.help', f.fix) : null)]))]),
    ), { what: 'Computer use' }), outcome(check)),
    choose(() => (report.value ? `${report.value.verdict} ${report.value.problem}` : ''), () => { const r = report.peek(); return r ? h('section.o-part', label('What the checks found'), st(verdicts[r.verdict]?.[0] ?? '', verdicts[r.verdict]?.[1] ?? r.reported), r.problem ? note('warn', r.problem) : null, steps(r.fixes),
      r.versionMismatch ? note('warn', `The program says it is ${r.programVersion}, and its report says ${r.reportVersion}. The program is right.`) : null, r.synthesized ? note('', 'The driver gave no report of its own, so icebath put this together from its other answers. ', r.synthesizedReason) : null,
      r.checks.length ? table({ label: 'The checks', items: () => report.value?.checks ?? [], key: (c) => c.name, columns: [
        { title: 'Check', class: 'name', cell: (c) => () => c().name }, { title: 'Result', cell: (c) => () => { const [mark, word] = checks[c().status] ?? ['', c().reported]; return st(mark, word) } },
        { title: 'What it found', class: 'desc', cell: (c) => () => [h('span', c().detail), c().fix ? h('p.help', c().fix) : null, Object.keys(c().data).length ? h('p.muted', Object.entries(c().data).map(([k, v]) => `${k} ${v}`).join(', ')) : null] },
        { title: '', right: true, cell: (c) => button({ title: 'Again', run: () => { check.run([c().name]) } }, { small: true, kind: 'ghost', action: check }) }] }) : null,
      kv([['Program', r.program], ['Version', r.programVersion], ['System', r.platform], ['Wayland display', r.environment?.waylandDisplay], ['X display', r.environment?.x11Display]])) : null }),
    h('section.o-part', label('What the system has to allow'), show(permissions, (now) => [
      when(() => !!now().problem, () => note('warn', () => now().problem, () => steps(now().fixes))),
      h('div.switches', each(() => now().permissions, (p) => p.name, (p) => { const { name } = p.peek(); return h('div.row.apart.switchline', h('div', h('b', () => p.value.title || name), ' ', () => { const [mark, word] = permissionStates[p.value.state] ?? ['', 'not said']; return st(mark, word) }, h('div.help', () => p.value.about), () => (p.value.how ? h('div.help', p.value.how) : null)),
        when(() => p.value.grantable && p.value.state !== PermissionState.GRANTED, () => button({ title: 'Ask for it', run: () => { grant.run(name) } }, { small: true, action: grant }))) })),
      when(() => !now().permissions.length && !now().problem, () => h('p.help', 'This driver needs no permission of the system here.')),
      when(() => now().permissions.filter((p) => p.grantable && p.state !== PermissionState.GRANTED).length > 1, () => h('div.row', button({ title: 'Ask for all of them', run: () => { grant.run('') } }, { action: grant }))),
      () => (now().facts.length ? kv(now().facts.map((f) => /** @type {[string, any]} */ ([f.title || f.name, f.value]))) : null), outcome(grant),
    ], { what: 'The permissions of the driver' })),
    h('section.o-part', label('Every driver'), show(drivers, (now) => [
      when(() => !!now().problem, () => note('need', () => now().problem)),
      table({ label: 'The drivers', items: () => now().drivers, key: (d) => d.name, empty: () => empty('No driver is known'), columns: [
        { title: 'Driver', class: 'name', cell: (d) => () => [d().title || d().name, d().extension ? [' ', tag(d().extension)] : null] }, { title: 'What it is', class: 'desc', wide: true, cell: (d) => () => d().about },
        { title: 'State', cell: (d) => () => st(d().available ? 'ok' : 'off', d().available ? 'can run' : 'cannot run') },
        { title: '', right: true, cell: (d) => when(() => now().selected === d().name, () => st('on', 'in use'), () => button({ title: 'Use it', run: () => { use.run(CHOICE, d().name) } }, { small: true, action: use })) }] }), outcome(use),
    ], { what: 'The drivers' })))
}
