// The Codex app: the program some providers can run through, its own account, what it has set up, and the conversations it runs now.

import { h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { PackageService } from '../gen/packages.js'
import { CodexAppService } from '../gen/plugins_codexappserver.js'
import { act, task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { openChat } from '../shell/nav.js'
import { toggle } from '../ui/fields.js'
import { ago, bytes, short, when as moment } from '../ui/format.js'
import { button, empty, kv, label, meter, note, outcome, show, st } from '../ui/parts.js'
import { signInAccount } from './signin.js'

/** The program and the subject of its account, as CodexAppService names them. */
const CODEX = 'codex'

export function codex() {
  /** Asking for the account starts the program, so it is asked for once the person wants to see it. */
  const account = signal(false)
  const now = load(() => CodexAppService.Status({ look: true, account: account.value }), { name: 'The Codex app' })
  const extras = load(() => (account.value ? CodexAppService.Extras({}) : null), { name: 'What Codex has set up' })
  const use = act('Run through Codex', (/** @type {string} */ provider, /** @type {boolean} */ on) => CodexAppService.Use({ provider, on }), (a) => { now.reload(); return did(a.note, { detail: a.lines }) })
  const install = task('Install Codex', () => PackageService.Install({ names: [CODEX] }), {
    progress: (/** @type {string | undefined} */ _, m) => m.progress?.text || m.line?.text || (m.progress?.total ? `${bytes(m.progress.done)} of ${bytes(m.progress.total)}` : _) || '', background: true,
    outcome: (m) => { if (!m.done) return null; if (m.done.ok) { now.reload(); return did('Codex is installed.') } return failed(m.done.error || m.done.failed.map((s) => `${s.name}: ${s.detail}`).filter(Boolean).join('\n')) } })
  return h('div.scroll.pad.stack.codex', h('p.prose', 'A provider can run its conversations through the Codex program in place of icebath\'s own agent. The program keeps its own settings and may have an account of its own.'),
    show(now, (s) => [
      () => (s().problem ? note('warn', s().problem) : null),
      h('div.row', st(() => (s().program ? (s().problem ? 'warn' : 'ok') : 'off'), () => (s().version ? `Codex ${s().version}` : s().program ? 'It is there and does not run' : 'Not installed'))),
      kv(() => [['Program', s().program], ['Installed by', s().program ? (s().managed ? 'icebath' : 'you, outside icebath') : ''], ['Oldest version that works', s().least], ['Its folder', s().folder], ['It signs in with', s().signIn === 'codex' ? 'its own account' : s().signIn === 'icebath' ? 'the account of the provider in icebath' : s().signIn]]),
      when(() => !s().program || (s().managed && s().problem), () => h('div.row.acts', button({ title: 'Install Codex', run: () => { install.run() } }, { action: install }))),
      when(() => install.pending.value, () => h('p.help', { role: 'status' }, () => install.progress.value ?? 'Starting')), outcome(install),

      label('Which providers run through it'),
      () => (s().providers.length ? h('div.switches', s().providers.map((p) => h('div.row.apart.switchline', h('b', p.title || p.name), h('span.row', h('span.help', p.on ? 'through Codex' : 'icebath\'s own agent'), toggle({ label: `Run ${p.title || p.name} through Codex`, on: () => p.on, run: (on) => { use.run(p.name, on) }, disabled: () => use.pending.value, bare: true }))))) : h('p.help', 'No provider yet. One that is connected can be switched to Codex here.')),
      outcome(use),
      () => (s().handover ? handover(/** @type {import('../gen/plugins_codexappserver.js').Handover} */ (s().handover)) : null),

      label('Its own account'),
      signInAccount({ subject: { kind: 'program', name: CODEX }, title: 'The Codex account', done: () => now.reload() }),
      when(() => account.value, () => [
        () => (s().accountProblem ? note('warn', s().accountProblem) : s().account?.said ? h('p.help', s().account?.said) : null),
        () => s().account?.limits.map((l) => h('div.acct.alone', h('div.lim', h('span', l.minutes ? (l.minutes >= 1440 ? `${Math.round(l.minutes / 1440)} days` : `${Math.round(l.minutes / 60)} hours`) : 'Limit'), meter(() => [l.used / 100], `${l.used}% used`, { small: true, warn: () => l.used >= 80 }), h('span.num', `${l.used}%${l.resets ? `, until ${moment(l.resets)}` : ''}`)))),
        show(extras, (e) => [() => (e().problem ? note('warn', e().problem) : null),
          () => (e().plugins.length + e().servers.length ? h('table.tb', h('thead', h('tr', h('th', 'In Codex'), h('th', 'What'), h('th', 'State'))), h('tbody',
            e().plugins.map((p) => h('tr', h('td.name', p.name), h('td', `plugin${p.marketplace ? ` of ${p.marketplace}` : ''}`), h('td', st(!p.enabled ? 'off' : p.usable ? 'ok' : 'warn', !p.enabled ? 'off' : p.usable ? 'on' : p.availability)))),
            e().servers.map((x) => h('tr', h('td.name', x.name), h('td', `MCP server, ${x.tools} tools`), h('td', st(x.failure ? 'fail' : 'ok', x.failure || x.state || x.auth || 'on')))))) : h('p.help', 'It has no plugins and no MCP servers of its own.'))], { what: 'What Codex has set up' }),
      ], () => h('div.row', button({ title: 'Ask Codex for its limits and plugins', run: () => { account.value = true } }, { disabled: () => !s().program }), h('span.help', 'This starts the program.'))),

      label('Conversations it runs now'),
      () => (s().live.length ? h('table.tb', h('thead', h('tr', h('th', 'Conversation'), h('th', 'Model'), h('th', 'Context'), h('th', 'Last used'))), h('tbody', s().live.map((l) => h('tr', h('td', h('button.link', { type: 'button', onclick: () => { openChat({ session: l.session }) } }, l.session)), h('td', l.model), h('td.num', l.window ? `${short(l.tokens)} of ${short(l.window)}` : short(l.tokens)), h('td', l.working ? st('run', 'working') : ago(l.served)))))) : empty('None', 'A conversation of a provider that runs through Codex shows here while its process is there.')),
    ], { what: 'The Codex app' }))
}

/** What of icebath's own servers a conversation in Codex gets. @param {import('../gen/plugins_codexappserver.js').Handover} o */
const handover = (o) => (o.handed.length + o.kept.length + o.owned.length + o.off.length || o.problem ? h('details', h('summary', 'What a conversation in Codex takes along'),
  o.problem ? note('warn', o.problem) : null, kv([
    ['Run by Codex', o.handed.map((s) => `${s.name}${s.dropped.length ? ` (without ${s.dropped.join(', ')})` : ''}`).join(', ')], ['Run by icebath', o.kept.map((s) => `${s.name}: ${s.reason}`).join('. ')],
    ['Codex has its own', o.owned.join(', ')], ['Plugins on', o.ready.join(', ')], ['Plugins off', o.off.map((p) => p.name).join(', ')]])) : null)
