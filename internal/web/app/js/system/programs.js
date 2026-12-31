// Programs: what the server downloads, installs and runs for its features, with what the server says can be done to each. Every change is a run
// that is followed to its end.

import { choose, each, h, when } from '../core/dom.js'
import { computed, signal } from '../core/signal.js'
import { Found, Kind, PackageService, Stage, State, Tone, Verdict } from '../gen/packages.js'
import { act, task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { settingLink } from '../shell/nav.js'
import { form, input, search, segments } from '../ui/fields.js'
import { bytes, moment, number, span } from '../ui/format.js'
import { browse, commandButtons, table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, code, copyButton, empty, facts, note, outcome, show, st } from '../ui/parts.js'
import { block, check, frame, inRow, nothingYet, ofProfile, reveal, runView, said, sheet, since, terminalWay, views } from './common.js'
import { part } from './health.js'

/** @typedef {import('../gen/packages.js').Program} Program */
/** @typedef {import('./common.js').Mark} Mark */
/** @typedef {import('./common.js').Going} Going */
/** @typedef {{ verb: string, names: string[], title: string, version?: string, again?: boolean, ask?: string, about?: string }} Order */

export const PROGRAMS = ['packages', 'packages_downloads', 'packages_path']

/** @type {Record<string, [Mark, string]>} */
const states = {
  [State.ABSENT]: ['off', 'not installed'], [State.CURRENT]: ['ok', 'installed'], [State.OUTDATED]: ['warn', 'outdated'], [State.BROKEN]: ['fail', 'broken'], [State.UNSUPPORTED]: ['off', 'not for this computer'], [State.SYSTEM]: ['on', 'the computer\'s own'], [State.UNSPECIFIED]: ['off', 'not known'],
}
/** @param {Program} p @returns {[Mark, string]} */
const standing = (p) => (p.state === State.SYSTEM && !p.system ? ['warn', 'missing'] : p.kept ? ['ok', 'kept'] : p.provided ? ['on', 'supplied'] : states[p.state] ?? ['off', 'not known'])
/** @type {Record<string, Mark>} */
const tones = { [Tone.STEP]: 'run', [Tone.GOOD]: 'ok', [Tone.WARN]: 'warn', [Tone.BAD]: 'fail', [Tone.DETAIL]: 'off', [Tone.UNSPECIFIED]: '' }
/** @type {Record<string, string>} */
const verbs = { install: 'Install', check: 'Check and repair', update: 'Update', pin: 'Pin a version', reset: 'Go back to the build\'s version', remove: 'Remove', env: 'Its variables' }
/** @type {Record<string, string>} */
const verbKeys = { install: 'i', check: 'c', update: 'u', pin: 'v', reset: 'b', remove: 'Delete', env: 'e' }
/** @type {Record<string, string>} */
const kinds = { [Kind.INSTALL]: 'Install', [Kind.REMOVE]: 'Remove', [Kind.CHECK]: 'Check', [Kind.UPDATE]: 'Update', [Kind.PIN]: 'Pin', [Kind.CLEAN]: 'Clean up', [Kind.UNSPECIFIED]: 'Run' }
/** @type {Record<string, [Mark, string]>} */
const verdicts = {
  [Verdict.OK]: ['ok', 'as it was installed'], [Verdict.ABSENT]: ['off', 'not installed'], [Verdict.OUTDATED]: ['warn', 'another version'], [Verdict.BROKEN]: ['fail', 'broken'], [Verdict.TAMPERED]: ['fail', 'changed since it was installed'], [Verdict.UNREADABLE]: ['fail', 'cannot be read'],
  [Verdict.UNSUPPORTED]: ['off', 'not for this computer'], [Verdict.PROVIDED]: ['on', 'supplied by the system'], [Verdict.STAGED]: ['on', 'staged'], [Verdict.SYSTEM]: ['on', 'the computer\'s own'], [Verdict.UNSPECIFIED]: ['off', 'not known'],
}

/** @param {import('../shell/registry.js').Visit} visit */
export function programsPage(visit) {
  const order = signal('')
  const list = load(() => PackageService.List({}), { name: 'The programs' }), history = load(() => PackageService.History({}), { name: 'What was done', every: 30_000 })
  /** @type {import('../link/act.js').Action<[Order], Going>} */
  const run = task('Change the programs', (o) => {
    switch (o.verb) {
      case 'install': return PackageService.Install({ names: o.names, again: !!o.again })
      case 'remove': return PackageService.Remove({ names: o.names })
      case 'check': return PackageService.Check({ names: o.names })
      case 'update': return PackageService.Update({ names: o.names })
      case 'clean': return PackageService.Clean({})
    }
    return PackageService.Pin({ name: o.names[0], version: o.verb === 'pin' ? o.version ?? '' : '' })
  }, {
    background: true,
    confirm: (o) => (o.ask ? { title: `${o.title}?`, text: o.ask, yes: verbs[o.verb] ?? o.title, danger: true } : null),
    progress: (going = nothingYet(), m) => {
      if (m.progress) return { ...going, status: m.progress.text, share: m.progress.stage === Stage.DOWNLOAD && m.progress.total ? m.progress.done / m.progress.total : null }
      if (m.line) return said(going, m.line.text, tones[m.line.tone])
      if (m.refusal) return said(going, m.refusal, 'fail')
      if (m.warning && !going.lines.some((l) => l.text.includes(m.warning ?? ''))) return said(going, m.warning, 'warn')
      return going
    },
    outcome: (m) => {
      if (!m.done) return null
      list.reload()
      history.reload()
      const lines = run.progress.peek()?.lines ?? [], bad = lines.filter((l) => l.tone === 'fail').map((l) => l.text)
      if (!m.done.ok) return failed(m.done.error || bad.at(-1) || m.done.failed.map((s) => `${s.name}: ${s.detail}`).join('\n'), { detail: m.done.failed.map((s) => s.logTail).filter(Boolean).map(reveal) })
      const last = lines.filter((l) => l.tone === 'ok').at(-1)?.text ?? 'It is done.'
      return lines.some((l) => l.tone === 'warn') ? partly(last) : did(last)
    },
  })
  return frame({
    title: 'Programs',
    actions: button({ title: 'Look for updates', key: 'n', run: () => { visit.go('', { tab: 'updates' }) } }, { small: true }),
    main: [when(() => run.pending.value || (!!run.outcome.value && !run.outcome.value.error?.stopped), () => h('div.sys-band', h('div.row.apart', h('b', order), when(() => !run.pending.value, () => button({ title: 'Close', run: () => run.clear() }, { small: true, kind: 'ghost' }))), runView(run, { label: 'Working' }), terminalWay([run]))),
      views('Programs', visit, () => [
        { value: 'programs', title: 'Programs', view: () => listPart(visit, list, start) }, { value: 'updates', title: 'Updates', view: () => updatesPart(start) }, { value: 'verify', title: 'Verify', view: () => verifyPart(start) },
        { value: 'history', title: 'What was done', view: () => historyPart(history) }, { value: 'find', title: 'Find a command', view: findPart }, { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }])],
  })
  /** @param {Order} o */
  function start(o) { if (!run.pending.peek()) order.value = o.title; return run.run(o) }
}

/** @param {import('../shell/registry.js').Visit} visit @param {import('../link/load.js').Source<import('../gen/packages.js').ListResponse>} list @param {(o: Order) => Promise<any>} start */
function listPart(visit, list, start) {
  const query = signal(''), which = visit.param('show')
  const kindOf = (/** @type {Program} */ p) => ({ here: [State.CURRENT, State.OUTDATED, State.BROKEN, State.SYSTEM].includes(/** @type {any} */ (p.state)), wrong: p.state === State.BROKEN || p.state === State.OUTDATED || (p.state === State.SYSTEM && !p.system) })
  const fits = (/** @type {Program} */ p, /** @type {string} */ w) => !w || (w === 'here' ? kindOf(p).here : w === 'wrong' ? kindOf(p).wrong : !kindOf(p).here && p.state !== State.UNSUPPORTED)
  const items = computed(() => { const q = query.value.trim().toLowerCase(); return (list.value?.programs ?? []).filter((p) => fits(p, which.value) && (!q || `${p.title} ${p.name} ${p.about} ${p.feature}`.toLowerCase().includes(q))) })
  const again = (/** @type {Program} */ p) => p.state === State.CURRENT && !p.kept && !p.provided
  const commands = (/** @type {Program} */ p) => [
    ...p.actions.map((a) => ({ title: verbs[a.verb] ?? a.verb, key: verbKeys[a.verb], danger: a.verb === 'remove', run: () => {
      if (a.verb === 'env') return envDialog(p)
      if (a.verb === 'pin') return pinDialog(p, a, start)
      start({ verb: a.verb, names: [p.name], title: `${verbs[a.verb] ?? a.verb}: ${p.title}`, ask: a.confirm })
    } })),
    ...(again(p) ? [{ title: 'Install it again', key: 'a', run: () => { start({ verb: 'install', names: [p.name], again: true, title: `Install ${p.title} again`, ask: 'Its files are downloaded and put in place again. The features that run it stop meanwhile and start again after.' }) } }] : []),
  ]
  return [h('div.set-h', segments({ label: 'Which programs', value: which, options: () => [{ value: '', title: 'All' }, ...[['here', 'Installed'], ['wrong', 'Need attention'], ['absent', 'Not installed']].map(([value, title]) => ({ value, title, count: () => (list.value?.programs ?? []).filter((p) => fits(p, value)).length || null, bad: value === 'wrong' }))] }), h('span.grow'), search({ value: query, label: 'Filter the programs' })),
    h('div.sys-fill', show(list, () => browse({
      label: 'Programs', items: () => items.value, key: (p) => p.name, chosen: visit.item, focus: true, commands, need: (p) => p.state === State.BROKEN,
      row: (p) => [h('b.clip', () => p().title), st(() => standing(p())[0], () => standing(p())[1]), h('span.muted.clip', () => p().feature), h('span.muted.num', () => (p().kept ? bytes(p().size) : p().version || ''))],
      detail: (p) => h('div.scroll', h('div.dh', h('h2', () => p().title), h('p.help', () => p().about)), commandButtons(() => commands(p())),
        when(() => !!p().note || !!p().unsupported, () => note(kindOf(p()).wrong ? 'warn' : '', () => reveal(p().unsupported || p().note))),
        facts([['State', st(() => standing(p())[0], () => standing(p())[1])], ['Installed', () => p().version || (p().system ? h('code', p().system) : 'no')], ['Version in force', () => p().pinned || (p().python ? 'a set of packages' : 'none')], ['Version of this build', () => p().build || 'none'], ['Used by', () => p().feature]]),
        part('Who needs it', h('p.prose', () => [p().used ? 'This profile uses it.' : 'This profile does not use it.', p().shared ? 'Another profile uses it too, so its files stay when this one lets go of it.' : '', p().neededBy.length ? `Needed by ${p().neededBy.join(', ')}, so it cannot be removed.` : '', p().removed ? 'You removed it, so it is left out when the defaults are installed.' : p().default ? 'It is installed with the programs every profile gets.' : p().optional ? 'It is installed only when something needs it, or when you ask.' : '', p().updated ? 'Its packages are newer than the ones of this build.' : ''].filter(Boolean).join(' '))),
        when(() => p().actions.length > 0, () => part('What can be done', h('ul.sys-plain', each(() => p().actions, (a) => a.verb, (a) => h('li', h('b', () => verbs[a.value.verb] ?? a.value.verb), h('span', () => `${a.value.about}.`)))))),
        when(() => !!p().section && !!settingLink(p().section), () => h('p.help.pad', h('a', { href: () => settingLink(p().section) }, 'The settings of the feature')))),
      empty: () => empty('No program fits', null, button({ title: 'Show all of them', run: () => { query.value = ''; which.value = '' } })),
    }), { what: 'The programs' }))]
}

/** @param {Program} p @param {import('../gen/packages.js').Action} a @param {(o: Order) => Promise<any>} start */
function pinDialog(p, a, start) {
  const version = signal('')
  dialog(`Pin ${p.title}`, (close) => h('form.confirm.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); const v = version.peek().trim(); if (!v || /\s/.test(v)) return; close(); start({ verb: 'pin', names: [p.name], version: v, title: `Pin ${p.title} to ${v}`, ask: a.confirm || 'Every profile then uses this version, and it is installed when the program is.' }) } },
    h('p.help', `${a.about}.`), facts([['In force now', p.pinned || 'none'], ['Of this build', p.build || 'none']]),
    input({ label: 'Version', value: version, focus: true, placeholder: p.pinned, error: () => (/\s/.test(version.value.trim()) ? 'A version has no spaces.' : '') }), h('div.row.acts', button({ title: 'Pin it', run: () => {} }, { kind: 'go', type: 'submit', disabled: () => !version.value.trim() }), button({ title: 'Cancel', run: close }, { kind: 'ghost' }))))
}

/** Names of variables that hold something secret. */
const SECRET = /(TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|AUTH|_KEY$|^KEY$)/i

/** @param {Program} p */
const envDialog = (p) => dialog(`The variables of ${p.title}`, () => {
  const env = load(() => PackageService.Env({ names: [p.name] }), { name: 'The variables' }), open = signal(false)
  const line = (/** @type {[string, string]} */ [k, v]) => `export ${k}='${v.replace(/'/g, `'\\''`)}'`
  return h('div.confirm', h('p.help', 'What the program needs to run outside icebath, in a shell on the server\'s computer.'), show(env, (e) => when(() => Object.keys(e().env).length > 0, () => [
    h('div.sys-lines', each(() => Object.entries(e().env).sort(), (x) => x[0], (x) => h('div.sys-line', h('span.k', () => x.value[0]), h('div.v.sys-break', () => (SECRET.test(x.value[0]) && !open.value ? '••••••••' : reveal(x.value[1])))))),
    h('div.row', copyButton(() => Object.entries(e().env).sort().map(line).join('\n')), when(() => Object.keys(e().env).some((k) => SECRET.test(k)), () => button({ title: 'Show', run: () => { open.value = !open.peek() } }, { small: true, label: () => (open.value ? 'Hide what is secret' : 'Show what is secret') })))],
  () => empty('It needs none', 'The program is not installed, or it runs without any.')), { what: 'The variables' }))
}, { wide: true })

/** @param {(o: Order) => Promise<any>} start */
function updatesPart(start) {
  const newer = load(() => PackageService.Updates({}), { name: 'The newer versions' })
  const found = () => (newer.value?.programs ?? []).filter((p) => !p.failure), lost = () => (newer.value?.programs ?? []).filter((p) => p.failure)
  const any = () => found().length + (newer.value?.sets.length ?? 0) + (newer.value?.environments.length ?? 0) > 0
  const everything = () => start({ verb: 'update', names: [], title: 'Update everything', ask: ['Every profile then uses the new versions. The programs that run stop meanwhile and start again after.', found().length ? `Programs: ${found().map((p) => `${p.name} ${p.newest}`).join(', ')}.` : '', newer.peek()?.sets.length ? `Python packages: ${newer.peek()?.sets.join(', ')}.` : ''].filter(Boolean).join('\n\n') })
  return sheet(block('Newer versions', [button({ title: 'Look again', run: () => newer.reload() }, { small: true }), button({ title: 'Update everything', key: 'U', run: () => { everything() } }, { small: true, disabled: () => !any() || newer.busy })],
    h('p.help.pad', 'The server asks where each program comes from. Looking changes nothing.'), when(() => newer.busy, () => h('p.pad', st('run', 'Asking for the newest versions'))),
    show(newer, (n) => [
      when(() => lost().length > 0, () => note('warn', h('b', () => `${number(lost().length)} could not be looked up, so whether they are up to date is not known.`), h('ul.sys-plain', each(lost, (p) => p.name, (p) => h('li', h('b', p.peek().name), h('span', () => reveal(p.value.failure))))))),
      when(() => n().held.length > 0, () => note('', 'Too new to install by your settings: ', () => n().held.join(', '), '.')),
      table({ label: 'Newer versions', items: found, key: (p) => p.name, commands: (p) => [{ title: 'Update it', key: 'u', run: () => { start({ verb: 'update', names: [p.name], title: `Update ${p.name} to ${p.newest}`, ask: 'Every profile then uses the new version.' }) } }], columns: [
        { title: 'Program', class: 'name', cell: (p) => () => p().name }, { title: 'In force', cell: (p) => () => p().pinned || 'none' }, { title: 'Newest', cell: (p) => () => (p().rebuilt ? `${p().newest}, published again` : p().newest) },
        { title: '', right: true, cell: (p) => inRow(button({ title: 'Update', key: 'u', run: () => { start({ verb: 'update', names: [p().name], title: `Update ${p().name} to ${p().newest}`, ask: 'Every profile then uses the new version.' }) } }, { small: true, register: false })) }],
      empty: () => (lost().length ? empty('Nothing newer among those that answered', null) : empty('Everything is at its newest', 'The programs are at the newest versions that work with this build.')) }),
      when(() => n().sets.length > 0, () => part('Python packages an update installs again', h('p.prose', () => n().sets.join(', ')))), when(() => n().environments.length > 0, () => part('Packages in the environments of this profile', h('p.prose', () => n().environments.join(', ')))),
    ], { what: 'The newer versions' })))
}

/** @param {(o: Order) => Promise<any>} start */
function verifyPart(start) {
  const got = ofProfile(/** @type {import('../gen/packages.js').VerifyResponse | null} */ (null))
  const verify = act('Verify the programs', (/** @type {boolean} */ repair) => PackageService.Verify({ repair }), (a) => {
    got.value = a
    if (a.cacheError) return failed(a.cacheError)
    if (a.ok) return did(a.repaired.length ? `Damaged downloads were deleted: ${a.repaired.join(', ')}.` : 'Every program is as it was installed.')
    const named = (/** @type {string[]} */ which) => a.programs.filter((p) => which.includes(p.verdict) && !(p.optional && p.verdict !== Verdict.BROKEN && p.verdict !== Verdict.TAMPERED && p.verdict !== Verdict.UNREADABLE)).map((p) => p.name).join(', ')
    const bad = named([Verdict.BROKEN, Verdict.TAMPERED, Verdict.UNREADABLE]), old = named([Verdict.OUTDATED]), absent = named([Verdict.ABSENT])
    return partly(bad ? `Not as they were installed: ${bad}.` : 'What is installed is as it was installed.', { detail: [old && `At another version than the one in force: ${old}.`, absent && `Not installed, and icebath needs them: ${absent}.`, a.corrupt.length ? `Damaged downloads: ${a.corrupt.join(', ')}.` : ''].filter(Boolean) })
  }, { confirm: (repair) => (repair ? { title: 'Delete the damaged downloads?', text: `${got.peek()?.corrupt.join(', ')}\n\nThey are downloaded again when something needs them.`, yes: 'Delete them', danger: true } : null) })
  const wrong = () => (got.value?.programs ?? []).filter((p) => ['fail', 'warn'].includes(verdicts[p.verdict]?.[0]))
  const all = signal(false)
  return sheet(block('Is everything as it was installed', [button({ title: 'Verify', key: 'y', run: () => { verify.run(false) } }, { small: true, kind: 'go', action: verify }), when(() => !!got.value?.corrupt.length, () => button({ title: 'Delete damaged downloads', run: () => { verify.run(true) } }, { small: true, action: verify })), when(() => wrong().length > 0, () => button({ title: 'Repair the programs', run: () => { start({ verb: 'check', names: wrong().map((p) => p.name), title: 'Repair the programs', ask: `These are installed again: ${wrong().map((p) => p.name).join(', ')}.` }) } }, { small: true }))],
    h('p.help.pad', 'Compares every program with the digest noted when it was installed, and changes nothing.'), outcome(verify),
    when(() => !!got.value, () => [facts([['Python downloads', h('code', () => got.value?.cache ?? '')]]), h('div.pad', check('Show every program, installed or not', '', all)), table({ label: 'What was verified', items: () => (got.value?.programs ?? []).filter((p) => all.value || ![Verdict.ABSENT, Verdict.UNSUPPORTED].includes(/** @type {any} */ (p.verdict)) || (p.verdict === Verdict.ABSENT && !p.optional)), key: (p) => p.name, columns: [
      { title: 'Program', class: 'name', cell: (p) => () => p().name }, { title: 'Verdict', cell: (p) => st(() => verdicts[p().verdict][0], () => verdicts[p().verdict][1]) }, { title: 'Version', cell: (p) => () => p().version }, { title: 'Why', class: 'desc', wide: true, cell: (p) => () => reveal(p().detail) }], empty: () => empty('No program is installed') })])),
  block('Clean up', button({ title: 'Delete what nothing uses', key: 'z', run: () => { start({ verb: 'clean', names: [], title: 'Delete what nothing uses', ask: 'Deletes downloads and Python environments that no version in force needs, unfinished downloads older than six hours, and what is unused in the cache of Python packages. Installed programs stay.' }) } }, { small: true, kind: 'no' }), h('p.help.pad', 'Old versions, unfinished downloads and Python environments nothing uses any more.')),
  block('The programs every profile gets', button({ title: 'Install what is missing', run: () => { start({ verb: 'install', names: [], title: 'Install what is missing', ask: 'Installs the programs icebath needs, and the defaults this profile did not remove. Each is downloaded from where its feature names it.' }) } }, { small: true }), h('p.help.pad', 'What icebath needs, and the defaults this profile did not remove.')))
}

/** @param {import('../link/load.js').Source<import('../gen/packages.js').HistoryResponse>} history */
function historyPart(history) {
  const chosen = signal('')
  /** @param {import('../gen/packages.js').Run} r @returns {[Mark, string]} */
  const went = (r) => (r.running ? ['run', 'runs'] : !r.finished ? ['warn', 'cut short'] : r.ok ? (r.warnings.length ? ['warn', 'with warnings'] : ['done', 'done']) : ['fail', 'failed'])
  return h('div.sys-fill', show(history, (x) => browse({
    label: 'What was done', items: () => x().runs, key: (r) => String(r.started?.getTime() ?? 0) + r.names.join(), chosen, focus: true, need: (r) => went(r)[0] === 'fail',
    row: (r) => [h('b.clip', () => `${kinds[r().kind]}${r().names.length ? `: ${r().names.join(', ')}` : ''}`), st(() => went(r())[0], () => went(r())[1]), h('span.muted', since(() => r().started))],
    detail: (r) => h('div.scroll', h('div.dh', h('h2', () => kinds[r().kind]), h('p.help', () => r().names.join(', ') || 'Every program')), facts([['Went', st(() => went(r())[0], () => went(r())[1])], ['Started', () => moment(r().started)], ['Took', () => (r().finished && r().started ? span(/** @type {Date} */ (r().finished).getTime() - /** @type {Date} */ (r().started).getTime()) : 'not known')]]),
      when(() => !!r().refusal, () => note('need', () => reveal(r().refusal))), each(() => r().warnings, (_, i) => i, (w) => note('warn', () => reveal(w.value))),
      part('Step by step', h('div.sys-lines', each(() => r().steps, (_, i) => i, (s) => h('div.sys-line', h('span.k', () => s.value.name), h('div.v', st(() => (s.value.ok ? 'done' : 'fail'), () => reveal(s.value.detail) || (s.value.ok ? 'done' : 'failed'))), when(() => !!s.value.log, () => button({ title: 'Its log', run: () => logDialog(s.peek().name, s.peek().log) }, { small: true }))), () => h('p.help', 'No step was noted.'))))),
    empty: () => empty('Nothing was installed yet', 'Every installation, update and removal leaves its record here.'),
  }), { what: 'What was done' }))
}
/** @param {string} name @param {string} path */
const logDialog = (name, path) => dialog(`The log of ${name}`, () => { const log = load(() => PackageService.Log({ path }), { name: 'The log' }); return h('div.confirm', h('p.help', h('code', path)), show(log, (l) => () => code(reveal(l().text), { label: 'The log', class: 'sys-tall' }), { what: 'The log' })) }, { wide: true })

function findPart() {
  const command = signal('')
  const got = ofProfile(/** @type {import('../gen/packages.js').ResolveResponse | null} */ (null))
  /** @type {Record<string, string>} */
  const where = { [Found.EXPLICIT]: 'at that path', [Found.PATH]: 'on the PATH of this profile', [Found.STORE]: 'among the programs icebath installed', [Found.KNOWN_DIR]: 'in a folder where tools install themselves' }
  const find = act('Find the command', () => PackageService.Resolve({ command: command.peek().trim() }), (a) => { got.value = a; return a.found === Found.MISSING ? partly('It was not found anywhere.') : did(`${a.path}, ${where[a.found] ?? ''}.`) })
  return sheet(block('Which program a command runs', null, h('div.pad.narrow', form({ action: find, submit: 'Find it', ready: () => !!command.value.trim(), run: () => find.run() }, input({ label: 'Command', value: command, focus: true, placeholder: 'node', help: 'The server looks where this profile\'s commands and features look, in the same order.' }))),
    choose(() => got.value, (r) => (r ? table({ label: 'Where it looked', items: () => r.candidates.map((c, i) => ({ c, i })), key: (x) => String(x.i), columns: [{ title: 'Place', class: 'name', cell: (x) => x().c.value }, { title: 'Found', cell: (x) => st(x().c.present ? (x().c.excluded ? 'warn' : 'ok') : 'off', x().c.present ? (x().c.excluded ? 'not used' : 'there') : 'nothing') }, { title: 'Where from', class: 'desc', cell: (x) => x().c.excluded || x().c.source }] }) : null))))
}
