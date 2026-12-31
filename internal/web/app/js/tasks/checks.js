// Build and test: the commands the server found for a folder, a run of them followed to its end however long it takes, and what each one came
// to. A run belongs to its folder and goes on while the person looks at something else.

import { each, h, when } from '../core/dom.js'
import { clock } from '../core/settled.js'
import { root, signal, untrack } from '../core/signal.js'
import { VerifyService } from '../gen/plugins_verify.js'
import { WorkspaceService } from '../gen/plugins_workspace.js'
import { act, did, failed, here, load, task } from '../link/link.js'
import { area, form, input } from '../ui/fields.js'
import { ago, moment, span } from '../ui/format.js'
import { dialog } from '../ui/overlay.js'
import { button, code, kv, label, outcome, show, st, tag } from '../ui/parts.js'
import { conversation, flag, fromTerminal, linesOf, numberOf } from './parts.js'

/** @typedef {import('../gen/plugins_verify.js').Report} Report */
/** @typedef {import('../gen/plugins_verify.js').Recipe} Recipe */
/** @typedef {{ at: number, text: string }} Step */
/** @typedef {ReturnType<typeof make>} Check */

/** What a phase is, and what its commands do. The recipe of the server has these four. */
const PHASES = /** @type {const} */ ([
  { key: 'bootstrap', title: 'Get ready', about: 'Fetches what the project needs' }, { key: 'build', title: 'Build', about: '' }, { key: 'test', title: 'Test', about: '' },
  { key: 'start', title: 'Start it', about: 'Starts the app, waits until it answers, and stops it again' },
])

/** @type {Map<string, Check>} */
const all = new Map()

/** The check of a folder in the profile of the window. It lasts as long as the window, so a run is found again. @param {string} folder */
export function checkOf(folder) {
  const key = `${here.profile.peek()} ${folder}`, held = all.get(key) ?? root(() => make(folder))
  all.set(key, held)
  return held
}

/** Whether a check of a folder runs now. @param {string} folder */
export const checking = (folder) => all.get(`${here.profile.value} ${folder}`)?.run.pending.value ?? false

/** @param {string} folder */
function make(folder) {
  const recipe = signal(/** @type {Recipe | null} */ (null)), at = signal(''), report = signal(/** @type {Report | null} */ (null)), began = signal(0), ended = signal(0)
  const chosen = signal(/** @type {Record<string, boolean>} */ ({ bootstrap: true, build: true, test: true, start: false }))
  const look = task('Look at the project', (/** @type {boolean} */ save) => VerifyService.Run({ folder, detectOnly: true, save }), {
    background: true, outcome: (m) => { if (!m.report) return null; recipe.value = m.report.recipe; at.value = m.report.root; return did(m.report.recipe?.saved ? `Saved in ${m.report.recipe.saved}` : '') },
  })
  const run = task('Build and test', (/** @type {Record<string, any>} */ o) => { report.value = null; began.value = Date.now(); return VerifyService.Run({ folder, ...o }) }, {
    background: true,
    progress: (/** @type {Step[] | undefined} */ steps, m) => (m.status ? [...(steps ?? []), { at: Date.now(), text: m.status }] : steps),
    outcome: (m) => {
      const r = m.report
      if (!r) return null
      ended.value = Date.now(); recipe.value = r.recipe; at.value = r.root; report.value = r
      const bad = r.phases.find((p) => !p.ok)
      if (r.ok) return did(r.phases.length || r.readiness ? 'Everything passed.' : 'There was nothing to run in what you chose.')
      if (bad) return failed(`${bad.command} ${bad.timedOut ? 'ran out of time' : `failed${bad.exitCode === null ? '' : ` with exit code ${bad.exitCode}`}`}.`)
      return failed(r.readiness?.error || 'The app did not answer in time.')
    },
  })
  return { folder, recipe, at, report, began, ended, chosen, look, run }
}

/** @param {{ folder: string, focus?: boolean }} o */
export function checksView({ folder }) {
  const check = checkOf(folder)
  const { recipe, report, chosen, look, run } = check
  if (!recipe.peek() && !look.pending.peek()) look.run(false)
  const evidence = load(() => { report.value; return VerifyService.Status({ cwd: folder }) }, { name: 'The last check' })
  const limit = signal(''), wait = signal(''), port = signal(''), session = signal(''), save = signal(false)
  const now = clock()
  const commands = (/** @type {string} */ key) => { const r = recipe.value; return !r ? [] : key === 'start' ? (r.start ? [r.start] : []) : r[/** @type {'bootstrap' | 'build' | 'test'} */ (key)] }
  const usable = () => PHASES.filter((p) => chosen.value[p.key] && commands(p.key).length)
  const minutes = (/** @type {string} */ text) => (text.trim() && !(Number(text) > 0) ? 'Write a number of minutes.' : '')
  const go = () => { run.run({ phases: untrack(usable).map((p) => p.key), skipStart: !chosen.peek().start, sessionId: session.peek(), port: numberOf(port.peek()) ?? 0, timeout: Number(limit.peek() || 0) * 60, readyTimeout: Number(wait.peek() || 0) * 60, save: save.peek() }) }
  const states = /** @type {Record<string, [import('../ui/parts.js').Mark, string]>} */ ({ passed: ['done', 'passed'], failed: ['fail', 'failed'], stale: ['warn', 'files changed since'], unverified: ['off', 'never checked'], not_applicable: ['off', 'nothing to check here'] })
  return h('div.stack.checks',
    show(evidence, (e) => () => { const [mark, word] = states[e().status] ?? ['', e().status], last = e().evidence; if (e().status === 'disabled') return h('p.help', 'Checks are not recorded. The settings of this page turn that on.'); return h('div', h('div.row.wrap', h('span.help', 'The last check'), st(mark, word), last ? h('span.muted', `${last.command}, ${ago(new Date(last.createdAt))}`) : null), e().changedPaths.length ? h('details', h('summary', `${e().changedPaths.length} files changed since`), h('ul.names', e().changedPaths.map((p) => h('li', p)))) : null) }, { what: 'The last check' }),
    () => (look.pending.value ? h('p.help', st('run', 'Looking at the project')) : null), when(() => !recipe.value, () => outcome(look)), fromTerminal(() => look.outcome.value?.error ?? run.outcome.value?.error),
    () => (look.outcome.value?.error && look.outcome.value.error.code !== 'permission_denied' ? h('div.row', button({ title: 'Look again', run: () => { look.run(false) } }), button({ title: 'Write the commands yourself', run: () => editing(check) })) : null),
    when(() => !!recipe.value, () => [
      h('div.row.apart', h('div.row.wrap', h('b', () => recipe.value?.name ?? ''), () => tag(recipe.value?.manifest ? 'from its own file' : 'found by looking')), h('div.row', button({ title: 'Edit the commands', run: () => editing(check) }, { small: true, kind: 'ghost' }), when(() => !recipe.value?.manifest, () => button({ title: 'Keep them in the project', run: () => { look.run(true).then((o) => { if (o.tone !== 'bad') look.run(false) }) } }, { small: true, kind: 'ghost', action: look })))),
      h('div.phases', PHASES.map((p) => when(() => commands(p.key).length > 0, () => h('div.phase', h('button.phasepick', { type: 'button', role: 'checkbox', 'aria-checked': () => String(!!chosen.value[p.key]), 'aria-disabled': () => (run.pending.value ? 'true' : null), onclick: () => { if (!run.pending.peek()) chosen.update((c) => ({ ...c, [p.key]: !c[p.key] })) } }, h('span.check', { 'aria-hidden': 'true', class: () => (chosen.value[p.key] ? 'yes' : '') }), h('b', p.title), h('span.help.clip', p.about)),
        each(() => commands(p.key), (c, i) => `${i} ${c}`, (c) => phaseLine(check, p.key, c.peek(), now)))))),
      h('details', h('summary', 'Limits and more'), h('div.form.inner', h('div.trio', input({ label: 'A command may take, in minutes', value: limit, inputmode: 'decimal', placeholder: 'The usual', error: () => minutes(limit.value) }), input({ label: 'The app may take to answer', value: wait, inputmode: 'decimal', placeholder: 'The usual', error: () => minutes(wait.value) }), input({ label: 'Port of the app', value: port, inputmode: 'numeric', placeholder: 'The one of the project' })),
        conversation({ label: 'Ask in the conversation', value: session, none: 'None: a risky command is refused', help: 'A command that needs your approval asks there.' }), flag('Keep the commands in the project', 'Writes them to its own file, which you can edit.', save))),
      h('div.row', when(() => run.pending.value, () => [button({ title: 'Stop it', run: () => run.stop() }, { kind: 'no' }), st('run', () => `${run.progress.value?.at(-1)?.text || 'Starting'}`), h('span.muted.num', () => span(now.value - check.began.value))], () => button({ title: 'Build and test', key: 'b', run: go }, { kind: 'go', label: () => (report.value || run.outcome.value ? 'Run it again' : 'Run it'), disabled: () => !usable().length || !!minutes(limit.value) || !!minutes(wait.value) }))),
      () => (run.outcome.value?.error?.stopped ? h('p.outcome.warn', st('off', 'Stopped', { bare: true }), h('span', 'You stopped it. What ran was ended, and nothing says whether it would have passed.')) : outcome(run)),
      when(() => !!report.value, () => result(/** @type {Report} */ (untrack(() => report.value)), check)),
      when(() => !!run.progress.value?.length, () => h('details', h('summary', 'What it did, step by step'), h('div.log', each(() => run.progress.value ?? [], (s, i) => String(i), (s) => h('div', h('time', () => span(s.value.at - check.began.value)), h('p', () => s.value.text)))))),
      () => (recipe.value?.evidence.length ? h('details', h('summary', 'How it was found'), h('ul.names', recipe.value.evidence.map((e) => h('li', e)))) : null),
    ]))
}

/** One command, with how it went in the last run. @param {Check} check @param {string} phase @param {string} command @param {{ value: number }} now */
function phaseLine({ report, run }, phase, command, now) {
  const went = () => report.value?.phases.find((p) => p.phase === phase && p.command === command)
  const busy = () => run.pending.value && !!run.progress.value?.at(-1)?.text.includes(command)
  return h('div.phaseline', h('code', command), () => { const w = went(); return w ? st(w.ok ? 'done' : 'fail', `${w.ok ? 'passed' : w.timedOut ? 'ran out of time' : `failed${w.exitCode === null ? '' : ` with exit code ${w.exitCode}`}`} in ${span(w.seconds * 1000)}`) : busy() ? st('run', () => span(now.value - (run.progress.value?.at(-1)?.at ?? now.value))) : null })
}

/** @param {Report} r @param {Check} check */
const result = (r, check) => [label('What came of it'), kv([['Took', span(check.ended.peek() - check.began.peek())], ['In', h('code', r.root)], ['Finished', moment(new Date(check.ended.peek()))]]),
  r.phases.map((p) => h('details', { open: !p.ok }, h('summary', st(p.ok ? 'done' : 'fail', p.command)), p.tail ? code(p.tail, { label: `What ${p.command} wrote` }) : h('p.help', 'It wrote nothing.'))),
  r.readiness ? h('details', { open: !r.readiness.ready }, h('summary', st(r.readiness.ready ? 'done' : 'fail', r.readiness.ready ? `It answered at ${r.readiness.url}` : `It did not answer at ${r.readiness.url}`)), r.readiness.error ? h('p.e', r.readiness.error) : null, r.readiness.tail ? code(r.readiness.tail, { label: 'What the app wrote' }) : null) : null,
  r.notes.map((n) => h('p.help', n))]

/** Changes the commands. They are kept in a file of the project, which the server reads before it looks for itself. @param {Check} check */
function editing(check) {
  const r = check.recipe.peek()
  const boot = signal((r?.bootstrap ?? []).join('\n')), build = signal((r?.build ?? []).join('\n')), test = signal((r?.test ?? []).join('\n')), start = signal(r?.start ?? ''), port = signal(r?.port ? String(r.port) : ''), path = signal(r?.readinessPath || '/')
  const base = check.at.peek() || check.folder
  const wrong = () => (port.value.trim() && !(Number(port.value) > 0 && Number(port.value) < 65536) ? 'Write a port from 1 to 65535.' : '')
  const write = act('Save the commands', () => WorkspaceService.Write({ scope: { folder: base }, path: `${base}/.icebath/environment.json`, text: `${JSON.stringify({ version: 1, recipe: {
    name: r?.name || base.split(/[\\/]/).at(-1), kind: r?.kind || 'custom', bootstrap: linesOf(boot.peek()), build: linesOf(build.peek()), test: linesOf(test.peek()), start: start.peek().trim() || null, port: numberOf(port.peek()), readinessPath: path.peek().trim() || '/', evidence: r?.evidence ?? [],
  }, updatedAt: new Date().toISOString() }, null, 2)}\n` }), (a) => did(`Saved in ${a.path}`))
  dialog('The commands of the project', (close) => h('div.confirm', form({ action: write, submit: 'Save them', cancel: close, ready: () => !wrong() && !!(boot.value + build.value + test.value + start.value).trim(), run: async () => {
    // The first save makes the folder the file is in.
    if (r && !r.manifest && (await check.look.run(true)).tone === 'bad') return
    if ((await write.run()).tone === 'bad') return
    await check.look.run(false)
    close()
  } }, h('p.help', 'One command on each line, run in the folder of the project on the server\'s computer. They are kept in ', h('code', '.icebath/environment.json'), '.'),
  area({ label: 'Get ready', value: boot, rows: 2 }), area({ label: 'Build', value: build, rows: 2, focus: true }), area({ label: 'Test', value: test, rows: 2 }), input({ label: 'Start it', value: start }),
  h('div.trio', input({ label: 'Port', value: port, inputmode: 'numeric', error: wrong }), input({ label: 'Path it answers at', value: path })), outcome(check.look))))
}
