// The background service: what keeps the server running when no window is open. Only a client on the server's computer changes it.

import { each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { DaemonService } from '../gen/install.js'
import { act } from '../link/act.js'
import { load } from '../link/load.js'
import { did, partly } from '../link/outcome.js'
import { form, segments } from '../ui/fields.js'
import { dialog } from '../ui/overlay.js'
import { button, facts, kv, note, outcome, show, st } from '../ui/parts.js'
import { block, check, sheet, since, terminalWay } from './common.js'

/** @typedef {import('../gen/install.js').ReportResponse} Report */
/** @typedef {{ verb: 'start' | 'stop' | 'restart' | 'remove', interrupt: boolean }} Change */

/** @type {Record<string, import('./common.js').Mark>} */
const marks = { running: 'ok', starting: 'run', stopping: 'run', stopped: 'off', failed: 'fail', ready: 'ok', draining: 'warn', hosted: 'on', absent: 'off' }
/** @type {Record<string, string>} */
const seen = { absent: 'No server for this settings folder', hosted: 'A program that hosts this settings folder', ready: 'A server that is ready', starting: 'A server that is starting', draining: 'A server that is stopping', incompatible: 'A server of another version', inaccessible: 'A server they cannot reach', conflict: 'Something else in its place' }

export function servicePart() {
  const report = load(() => DaemonService.Report({}), { every: 20_000, name: 'The background service' })
  const ends = () => (report.peek()?.runtime?.supervisor ? 'This page works on that server and loses it. It connects again once a server answers.' : '')
  const work = () => report.peek()?.working || 'The server works on nothing now.'
  const said = () => report.peek()?.unit?.said || 'the service'
  const change = act('Change the background service', (/** @type {Change} */ { verb, interrupt }) => /** @type {any} */ (verb === 'start' ? DaemonService.Start({}) : verb === 'stop' ? DaemonService.Stop({ interrupt }) : verb === 'restart' ? DaemonService.Restart({ interrupt }) : DaemonService.Remove({})), (/** @type {any} */ a, { verb }) => {
    report.reload()
    const lines = a.outcome?.lines.join('\n') ?? '', state = a.outcome?.unit?.state ?? ''
    // The service manager took the request, and no server came up while this waited for one.
    return (verb === 'start' && state !== 'running') || (verb === 'restart' && state === 'starting') ? partly(lines) : did(lines)
  }, { confirm: ({ verb }) => (verb === 'start' ? null : { title: `${{ stop: 'Stop', restart: 'Restart', remove: 'Remove' }[verb]} the background service?`, yes: { stop: 'Stop it', restart: 'Restart it', remove: 'Remove it' }[verb], danger: true,
    text: [{ stop: `This stops ${said()}.`, restart: `This stops ${said()} and starts it again.`, remove: `This stops ${said()} and removes the definition icebath wrote. Your conversations and settings stay.` }[verb], work(), ends()].filter(Boolean).join('\n\n') }) })
  const go = (/** @type {Change['verb']} */ verb) => { change.run({ verb, interrupt: !!report.peek()?.working }) }
  const install = () => dialog('Install the background service', (close) => {
    const runs = signal('signin'), start = signal(true)
    const put = act('Install the service', () => DaemonService.Install({ start: start.peek(), boot: runs.peek() === 'boot', manual: runs.peek() === 'manual' }), (a) => { report.reload(); return did(a.outcome?.lines.join('\n') ?? '') })
    return h('div.confirm', h('p.prose', 'It keeps the server of this settings folder running, so conversations, schedules and chat apps go on when no window is open.'), terminalWay([put]), form({ action: put, submit: 'Install it', cancel: close, run: async () => { if ((await put.run()).tone !== 'bad') close() } },
      segments({ label: 'When it runs', value: runs, options: [{ value: 'signin', title: 'From sign-in on' }, { value: 'boot', title: 'Also while nobody is signed in' }, { value: 'manual', title: 'When I start it' }] }), check('Start it right away', '', start)))
  })
  const mine = (/** @type {Report} */ r) => r.here && !r.managedBy
  return sheet(terminalWay([change]), show(report, (r) => {
    const unit = () => r().unit, run = () => r().runtime, up = () => ['running', 'starting'].includes(unit()?.state ?? '')
    return [
      when(() => !!r().refusal, () => note('need', () => r().refusal)),
      when(() => !!run()?.updatePaused, () => note('warn', 'An update is in progress, and nothing starts until it is over.')),
      when(() => r().windowsServiceSession, () => note('warn', 'The server runs elevated in the Windows service session, where it refuses the ordinary programs of the account.')),
      block('Background service', when(() => r().here, () => h('div.row',
        when(() => !!unit() && !up(), () => button({ title: 'Start it', key: 's', run: () => go('start') }, { small: true, action: change })), when(up, () => [button({ title: 'Restart it', key: 'r', run: () => go('restart') }, { small: true, action: change }), button({ title: 'Stop it', key: 'x', run: () => go('stop') }, { small: true, kind: 'no', action: change })]),
        when(() => mine(r()) && (unit() ? unit()?.owned : r().available), () => button({ title: 'Install the service', key: 'i', run: install }, { small: true, label: () => (unit() ? 'Install it again' : 'Install the service') })), when(() => !!unit()?.owned && mine(r()), () => button({ title: 'Remove it', key: 'Delete', run: () => go('remove') }, { small: true, kind: 'no', action: change })))),
      when(() => !r().here, () => note('warn', 'This is the service of the server\'s computer, and only a client there changes it. In the terminal on that computer press ', h('code', 'Alt+K'), ' on this page, and the browser it opens may.')), outcome(change),
      when(() => !!unit(), () => facts([['State', st(() => marks[unit()?.state ?? ''] ?? 'off', () => unit()?.state ?? '')], ['Starts', () => (unit()?.enabled ? (unit()?.lingers ? 'by itself, also while nobody is signed in' : 'by itself at sign-in') : 'when somebody starts it')], ['What it is', () => unit()?.said ?? ''], ['Runs as', () => unit()?.account || 'the account of the server']]),
        () => h('div.pad', st('off', 'Not installed'), h('p.help', () => (r().managedBy ? `${r().managedBy} manages the icebath service of this computer. Change it there.` : r().available ? `The server runs as long as something keeps it open. An installation uses ${r().backend}.` : r().unavailable)))),
      when(() => !!unit(), () => h('div.pad', kv(() => [['Program', [unit()?.program, ...(unit()?.arguments ?? [])].join(' ')], ['Definition', unit()?.file ?? ''], ['Written by', unit()?.owned ? 'icebath' : r().managedBy || 'somebody else, so icebath does not change it']]))),
      when(() => !!unit()?.stale, () => note('warn', 'It starts another program than this icebath, which an update or a moved installation leaves behind. Install it again to correct that.')),
      each(() => r().notes, (_, i) => i, (n) => h('p.help.pad', () => n.value))),
      block('The server that answers', null, facts([['State', st(() => marks[run()?.state ?? ''] ?? 'on', () => run()?.state ?? 'not known')], ['How it runs', () => (run()?.embedded ? 'inside a program, and it stops with it' : run()?.supervisor ? `started by ${run()?.supervisor}` : 'started by hand')], ['Listens at', () => run()?.address || 'no address'], ['Since', since(() => run()?.since, 'not known')], ['Process', () => String(run()?.pid ?? '')], ['Version', () => run()?.version || 'development build'], ['Profiles', () => run()?.profiles.join(', ') || 'none named']]),
        h('p.help.pad', () => r().working || 'It works on nothing now.'), each(() => r().parked, (p) => p.profile, (p) => note('warn', h('b', () => p.value.profile), ' is not served. ', () => p.value.why))),
      when(() => !r().serving || !!r().observed?.detail || !!r().observed?.outdated, () => block('What other clients on that computer find', null, h('div.pad', st(() => marks[r().observed?.state ?? ''] ?? 'warn', () => seen[r().observed?.state ?? ''] ?? r().observed?.state ?? ''), h('p.help', () => r().observed?.detail ?? ''), when(() => !!r().observed?.outdated, () => h('p.help', 'It runs another build than this icebath and needs a restart.'))))),
    ]
  }, { what: 'The background service' }))
}
