// The page Language servers: the programs that check the files the agent edits, and the folders they may work in.

import { choose, h, when } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { computed, signal } from '../../core/signal.js'
import { LspService } from '../../gen/plugins_lsp.js'
import { act, task } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did, failed, note as noted } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { errorOf, form, input, search, tabs, toggle } from '../../ui/fields.js'
import { number } from '../../ui/format.js'
import { browse, commandButtons, intoList } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, facts, label, note, outcome, show, st } from '../../ui/parts.js'
import { lesser } from '../more.js'
import { onto } from '../onto.js'
import { tied } from '../tied.js'
import { settingsTab, terminalWay } from '../parts.js'
import { frame } from '../side.js'

/** @typedef {import('../../gen/plugins_lsp.js').Server} Server */
/** @typedef {import('../../gen/plugins_lsp.js').StatusResponse} Status */
/** @typedef {import('../../gen/plugins_lsp.js').InstallEvent} InstallEvent */
/** @typedef {{ text: string, needs: import('../../gen/plugins_lsp.js').Need[], done: string }} Progress */

/** What matters comes first: what runs, what failed, what is there, and then what could be. @param {Server} s @param {Status} now */
const rank = (s, now) => (s.running.length ? 0 : s.failed.length || s.skipped.length ? 1 : now.disabled.includes(s.id) ? 3 : s.path || s.added ? 2 : 4)
const groups = ['Running', 'Need a look', 'There when a file needs them', 'Turned off', 'Not installed']
/** @param {Server} s @param {Status} now @returns {import('../../ui/parts.js').Mark} */
const markOf = (s, now) => (now.disabled.includes(s.id) ? 'off' : s.failed.length ? 'fail' : s.running.length ? 'ok' : s.skipped.length ? 'warn' : s.path ? 'on' : 'off')

/** @param {import('../../shell/registry.js').Visit} visit */
export function lspPage(visit) {
  const list = load(() => LspService.Status({}), { every: 4000, name: 'The language servers' }), query = signal('')
  const now = () => /** @type {Status} */ (list.value)
  /** @type {HTMLElement} */
  let el
  const rows = computed(() => { const words = query.value.trim().toLowerCase(), s = list.value; return s ? s.servers.filter((x) => !words || `${x.id} ${x.description} ${x.extensions.join(' ')}`.toLowerCase().includes(words)).sort((a, b) => rank(a, s) - rank(b, s)) : [] })
  const done = () => { list.reload(); return did() }
  const turn = act('Turn the language server on or off', (/** @type {string} */ server, /** @type {boolean} */ on) => LspService.Turn({ server, on }), done)
  const stop = act('Restart the language servers', () => LspService.Stop({}), (a) => { list.reload(); return a.stopped ? did(`${number(a.stopped)} ${a.stopped === 1 ? 'was' : 'were'} stopped. Each starts again with the next edit that needs it.`) : noted('None was running. Each starts with the next edit that needs it.') })
  const remove = act('Remove the language server', (/** @type {Server} */ s) => LspService.Remove({ server: s.id }), done, {
    confirm: (/** @type {Server} */ s) => (s.added ? { title: `Remove ${s.id}?`, text: `icebath no longer runs ${s.command}. The program itself stays.`, yes: 'Remove', danger: true } : { title: `Put ${s.id} back?`, text: 'Everything you set for it goes, and it works as it came.', yes: 'Put it back', danger: true }) })
  // Trusting takes no list: the server trusts every folder it skipped. So all of them stand on the question, and they follow what the server says.
  const trust = act('Trust the folders', () => LspService.Trust({}), (a) => { list.reload(); return did(`Trusted ${a.folders.join(', ')}. The servers check code there from the next edit on.`) }, {
    confirm: () => ({ title: 'Trust these folders?', text: 'A language server may run programs that a project brings with it. In a folder you trust, it runs them on the server\'s computer with its permissions.', yes: 'Trust them', danger: true, body: () => h('ul.w-awaits', () => (list.value?.skipped ?? []).map((f) => h('li.line', h('code', f)))) }) })
  /** @type {import('../../link/act.js').Action<[string], Progress>} */
  const install = task('Install the language server', (/** @type {string} */ server) => LspService.Install(server ? { server } : { all: true }), {
    progress: (/** @type {Progress | undefined} */ p, m) => ({ text: ((p?.text ?? '') + (m.out ?? '') + (m.err ? `${m.err}\n` : '')).slice(-20_000), needs: m.outcome?.needs ?? p?.needs ?? [], done: m.outcome?.done ?? p?.done ?? '' }),
    // The exit code comes last, and only 0 means that everything asked for is there.
    outcome: (m) => { if (m.exitCode === null) return null; list.reload(); const p = install.progress.peek(); return m.exitCode === 0 ? did(p?.done || 'It is installed.') : failed(m.exitCode === 2 ? p?.text.trim().split('\n').at(-1) || 'The server does not know it.' : p?.needs.map((n) => n.text).join('\n') || 'Something still blocks it.', { detail: p?.done }) }, background: true })
  const which = act('Find the program', (/** @type {string} */ server) => LspService.Which({ server }), (a) => (a.path ? did(a.path) : noted('The program is nowhere on the server\'s computer.')))
  const went = tied([[turn, (id) => id], [remove, (s) => s.id], [which, (id) => id], [install, (id) => id]])
  const commands = (/** @type {Server} */ s) => [
    { title: 'Find its program', key: 'f', run: () => { which.run(s.id) } },
    { title: 'Install', key: 'i', when: () => s.installable, run: () => { install.run(s.id) } },
    { title: s.added ? 'Remove' : 'Put it back as it came', key: 'Delete', danger: s.added, run: () => { remove.run(s) } },
  ]
  const add = () => addServer((name) => { list.reload(); query.value = ''; visit.go(name); onto(() => !!list.peek()?.servers.some((s) => s.id === name)) })
  const all = [turn, stop, remove, trust, install]
  const about = () => [
    when(() => !!stop.outcome.value || !!trust.outcome.value || (went.is(install, '') && !!install.outcome.value) || all.some((a) => a.outcome.value?.error?.code === 'permission_denied'), () => h('div.w-pagesaid', [stop, trust].map((a) => outcome(a)), when(() => went.is(install, ''), () => outcome(install)), terminalWay(() => all.map((a) => a.outcome.value?.error)))),
    when(() => !now().checking, () => h('div.w-pagesaid', note('warn', 'Checking is turned off, so no language server runs. ', h('a', { href: address('lsp', '', { tab: 'settings' }) }, 'Go to the settings')))),
    when(() => now().excludeRootsInvalid, () => h('div.w-pagesaid', note('warn', 'The folders to leave out are not a list, so every folder is left out. ', h('a', { href: address('lsp', '', { tab: 'settings' }) }, 'Go to the settings')))),
    when(() => now().skipped.length > 0, () => h('div.w-pagesaid.row.apart', h('span', () => `${number(now().skipped.length)} ${now().skipped.length === 1 ? 'folder is' : 'folders are'} not trusted, so no server that runs a project's own programs works there.`), button({ title: 'Look at them and trust', run: () => { trust.run() } }, { small: true, action: trust }))),
    () => now().warnings.map((w) => h('div.w-pagesaid', note('warn', w))),
  ]
  return frame(visit, {
    actions: [when(() => !!list.value, () => lesser([{ title: 'Install every one', run: () => { install.run('') }, action: install }, { title: 'Restart', key: 'r', run: () => { stop.run() }, action: stop }])), button({ title: 'Add your own', key: 'n', run: add }, { kind: 'go' })],
    main: h('div.w-parts', tabs({ label: 'Parts of this page', value: visit.param('tab', 'servers'), options: () => [
      { value: 'servers', title: 'Language servers', view: () => show(list, () => h('div.w-fill', { ref: (/** @type {any} */ x) => { el = x } }, about(),
        h('div.set-h', search({ value: query, label: 'Filter by name or file ending', ondown: () => intoList(el.querySelector('.split')) }), h('span.grow'), h('span.muted.count', () => `${number(now().clients.length)} running, ${number(now().servers.filter((s) => s.path).length)} installed`)),
        browse({
          label: 'Language servers', items: () => rows.value, key: (s) => s.id, chosen: visit.item, focus: true, commands,
          row: (s) => [h('b.clip', () => s().id), st(() => markOf(s(), now()), () => s().state), h('span.muted.clip', () => s().extensions.join(' ') || groups[rank(s(), now())])],
          detail: (s) => server(s, now, { turn, install, went, commands }),
          empty: () => (query.value ? empty('No language server has that in it', null, button({ title: 'Clear the filter', run: () => { query.value = '' } })) : empty('No language server is known', 'Add one of your own.', button({ title: 'Add your own', run: add }))),
        })), { what: 'The language servers' }) },
      { value: 'folders', title: 'Folders', count: () => list.value?.skipped.length || null, view: () => show(list, () => h('div.pad.stack', about(), folders(now)), { what: 'The folders' }) },
      settingsTab(visit),
    ] })),
  })
}

/**
 * @param {() => Server} s @param {() => Status} now
 * @param {{ turn: import('../../link/act.js').Action<any, any>, install: import('../../link/act.js').Action<any, Progress>, went: ReturnType<typeof tied>, commands: (s: Server) => import('../../core/keys.js').Command[] }} deeds
 */
function server(s, now, { turn, install, went, commands }) {
  const off = () => now().disabled.includes(s().id), mine = () => went.is(install, s().id) || went.is(install, '')
  const roots = (/** @type {string} */ title, /** @type {string[]} */ all) => (all.length ? [h('div.flabel', title), all.map((r) => h('code', r))] : [])
  return h('div.scroll',
    h('div.dh', h('div.row.apart', h('div.row', h('h2', () => s().id), st(() => markOf(s(), now()), () => s().state)), h('div.row', commandButtons(() => commands(s())), toggle({ label: `${s().id} is on`, bare: true, on: () => !off(), run: (to) => { turn.run(s().id, to) }, disabled: () => turn.pending.value }))), h('p.help', () => s().description)),
    went.shown(s().id),
    choose(() => (mine() ? install.progress.value?.needs ?? [] : []).filter((n) => n.setting).map((n) => n.setting).join(' '), (all) => all.split(' ').filter(Boolean).map((key) => { const n = install.progress.peek()?.needs.find((x) => x.setting === key); return h('p.pad.help', `Setting it to ${n?.value} avoids that: `, h('a', { href: settingLink(key) ?? '' }, key)) })),
    when(() => mine() && !!install.progress.value?.text, () => h('div.pad', h('pre.code', { tabindex: 0, 'aria-label': 'What the installation wrote' }, () => install.progress.value?.text), when(() => install.pending.value, () => button({ title: 'Stop', run: () => install.stop() }, { kind: 'no' })))),
    when(() => !!s().install && !s().path, () => h('div.pad', note('', () => s().install))),
    () => facts([['Checks', s().extensions.join(' ') || 'no file by its ending'], ...(s().path ? [/** @type {[string, any]} */ (['Runs', s().path])] : []), ...(s().added ? [/** @type {[string, any]} */ (['Your command', s().command])] : []), ...(s().standsInFor ? [/** @type {[string, any]} */ (['Stands in for', s().standsInFor])] : []),
      ['In a folder you do not trust', s().untrustedSafe ? 'it works' : 'it stays out'], ...(s().program ? [/** @type {[string, any]} */ (['Its program', h('a', { href: address('programs', s().program) }, s().program)])] : [])]),
    h('div.pad.stack', when(() => !!s().retry, () => note('warn', () => `It failed and tries again in ${s().retry}.`)), when(() => s().failed.length > 0 && !s().retry, () => note('warn', 'It failed and is not tried again until the servers are restarted.')),
      () => now().clients.filter((c) => c.server === s().id).map((c) => h('div.line', h('div.row', st(c.running ? 'ok' : c.state === 'error' ? 'fail' : 'run', c.state), h('code', c.root)), c.folders.some((f) => f !== c.root) ? h('p.help', `Also ${c.folders.filter((f) => f !== c.root).join(', ')}`) : null)),
      () => [...roots('It failed in', s().failed), ...roots('It stayed out of, because they are not trusted', s().skipped), ...roots('Left to the project\'s own checker', s().declined)]))
}

/** Where the servers may work. @param {() => Status} now */
function folders(now) {
  const list = (/** @type {string} */ title, /** @type {string[]} */ all, /** @type {string} */ none) => [label(title), all.length ? all.map((f) => h('div.line', h('code', f))) : h('p.help', none)]
  return [() => list('Trusted', now().trustedWorkspaces, 'No folder is trusted yet.'), () => list('Skipped, because they are not trusted', now().skipped, 'No folder was skipped.'),
    () => (now().untrustedSkipped.length ? h('p.help', now().untrustedSkipped.map((p) => `${p.server} in ${p.root}`).join(', ')) : null), () => list('Left out', now().excludeRoots, 'No folder is left out.'),
    label('How long an edit waits'), () => facts([['For what', now().waitMode], ['For an answer', `${number(now().waitTimeout)} seconds`], ['For a server that starts', `${number(now().warmupTimeout)} seconds`], ['After a failure', now().brokenRetrySeconds ? `${number(now().brokenRetrySeconds)} seconds, then again` : 'not again until a restart'], ['A missing server', now().installWhenNeeded ? 'is installed when a file needs it' : 'stays missing']]),
    h('p.help', h('a', { href: address('lsp', '', { tab: 'settings' }) }, 'Change these in the settings'))]
}

/** @param {(name: string) => void} done */
function addServer(done) {
  const name = signal(''), command = signal(''), types = signal('')
  const save = act('Add the language server', () => LspService.Add({ name: name.peek().trim(), command: command.peek().trim(), types: types.peek().trim() }), () => did(`${name.peek().trim()} is there. It starts with the first edit of a file it checks.`))
  dialog('Add a language server', (close) => h('div.confirm', form({ action: save, submit: 'Add it', cancel: close, ready: () => !!name.value.trim() && !!command.value.trim() && !!types.value.trim(), run: async () => { if ((await save.run()).tone !== 'bad') { close(); done(name.peek().trim()) } } },
    input({ label: 'Name', value: name, focus: true, error: errorOf(save, 'name') }), input({ label: 'Command', value: command, placeholder: 'gopls serve', help: 'It runs on the server\'s computer and speaks the language server protocol over its standard input and output.' }), input({ label: 'File endings', value: types, placeholder: '.go, .mod' })), terminalWay(() => [save.outcome.value?.error])))
}

/** What the words after /lsp open. @param {string} argument @returns {{ item?: string, more?: Record<string, string> }} */
export function openLsp(argument) {
  const [verb = '', name = ''] = argument.trim().split(/\s+/).filter((w) => !w.startsWith('@'))
  if (['', 'status', 'install-all', 'stop'].includes(verb)) return {}
  if (verb === 'trust') return { more: { tab: 'folders' } }
  return { item: ['install', 'which', 'add', 'remove', 'on', 'off'].includes(verb) ? name : verb }
}
