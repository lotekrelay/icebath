// The key proxy: it stands between Docker sandboxes and the providers and puts the real API keys on requests, so what runs in a sandbox never has them.

import { each, h, when } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { LogsService } from '../gen/logs.js'
import { EgressService, Tone } from '../gen/plugins_egress.js'
import { RunnerService } from '../gen/runner.js'
import { SecretService } from '../gen/secrets.js'
import { act, task } from '../link/act.js'
import { here } from '../link/here.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { choices, field, form, input, segments } from '../ui/fields.js'
import { bytes, moment } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, facts, inline, kv, note, outcome, show, st } from '../ui/parts.js'
import { settingsForm } from '../settingsform/form.js'
import { frame, tabbed } from './frame.js'

/** @typedef {import('../gen/plugins_egress.js').StatusResponse} Status */
/** @typedef {import('../link/schema.js').Init<import('../gen/plugins_egress.js').TurnRequest>} Turn */

/** The settings sections of the page. */
export const EGRESS = ['proxy']
/** The proxy among the server's services, by the names EgressService gives it. */
const SERVICE = 'key-proxy', UNIT = 'proxy'

/** @type {Record<string, import('../ui/parts.js').Mark>} */
const tones = { [Tone.STEP]: 'on', [Tone.GOOD]: 'done', [Tone.WARN]: 'warn', [Tone.BAD]: 'fail' }
/** The states of a unit with their marks. @type {Record<string, import('../ui/parts.js').Mark>} */
const states = { running: 'ok', starting: 'run', waiting: 'warn', failed: 'fail', stopped: 'off' }
/** @type {Record<string, string>} */
const verbs = { up: 'Start it', down: 'Stop it', restart: 'Restart it' }

/** @param {import('../shell/registry.js').Visit} visit */
export function egressPage(visit) {
  const tab = visit.param('tab', 'state')
  const status = load(() => EgressService.Status({}), { name: 'The key proxy' })
  const services = live(() => RunnerService.WatchServices({}), { name: 'The state of the key proxy' })
  const unit = computed(() => services.value?.services.find((s) => s.name === SERVICE)?.units.find((u) => u.name === UNIT && u.profile === here.profile.value) ?? null)
  // The proxy starts, ends and fails by itself too. The stream says so, and the rest is read again.
  let was = ''
  effect(() => { const now = `${unit.value?.state} ${unit.value?.pid}`; if (was && now !== was) untrack(() => status.reload()); was = now })
  return frame({
    title: 'Key proxy', about: 'Keeps your API keys out of sandboxes',
    main: tabbed({ label: 'Key proxy', value: tab, options: () => [
      { value: 'state', title: 'State', view: () => show(status, (now) => state(now, status, services, unit), { what: 'The key proxy' }) },
      { value: 'keys', title: 'What passes through it', count: () => status.value?.mappings.length || null, view: () => show(status, (now) => keys(now, tab), { what: 'The key proxy' }) },
      { value: 'record', title: 'Record', view: () => log() },
      { value: 'settings', title: 'Rules and settings', view: () => settingsForm({ visit }) },
    ] }),
  })
}

/**
 * @param {() => Status} now @param {import('../link/load.js').Source<Status>} status @param {import('../link/load.js').Source<import('../gen/runner.js').ServicesResponse>} services
 * @param {{ readonly value: import('../gen/runner.js').Unit | null }} unit
 */
function state(now, status, services, unit) {
  const turn = task('Change the key proxy', (/** @type {Turn} */ how) => EgressService.Turn(how), {
    progress: (/** @type {import('../gen/plugins_egress.js').TurnLine[] | undefined} */ lines, m) => (m.line ? [...(lines ?? []), m.line] : lines),
    outcome: (m) => (m.done ? (m.done.ok ? did(m.done.note) : failed(m.done.note)) : null), background: true,
    confirm: (how) => {
      if (how.rotate) return { title: 'Make new stand-in tokens?', text: untrack(now).rotateWarning, yes: 'Make new ones', danger: true }
      if (!how.on) return { title: 'Turn the key proxy off?', text: 'Sandboxes started from then on get your real API keys, and their traffic no longer passes the rules of the proxy.', yes: 'Turn it off', danger: true }
      return null
    },
  })
  effect(() => { if (turn.outcome.value) untrack(() => status.reload()) })
  const control = act('Change the key proxy', (/** @type {string} */ verb) => RunnerService.Control({ name: SERVICE, unit: UNIT, verb, profile: here.profile.peek() }), (a) => {
    status.reload()
    return a.refusal ? failed([a.done, a.refusal].filter(Boolean).join(' '), { next: a.hint, detail: a.notes }) : did(a.done, { detail: a.notes })
  }, { confirm: (verb) => (verb === 'up' ? null : {
    title: `${verb === 'down' ? 'Stop' : 'Restart'} the key proxy?`, yes: verbs[verb] ?? verb, danger: true,
    text: `Docker sandboxes reach no provider ${verb === 'down' ? 'until it runs again' : 'while it restarts'}.${verb === 'down' && untrack(now).enforce ? ' New sandboxes refuse to start without it.' : ''}` }) })
  const reload = act('Read the rules again', () => EgressService.Reload({}), () => did('The proxy uses the rules as they are now. New or changed API keys need a restart.'))
  const busy = () => turn.pending.value
  return h('div.scroll',
    h('div.dh', h('div.row.apart', h('h2', () => (now().enabled ? 'Your keys are hidden from sandboxes' : 'Sandboxes get your real keys')),
      h('div.row', when(() => now().enabled, () => button({ title: 'Turn it off', run: () => { turn.run({ on: false }) } }, { kind: 'no', action: turn }), () => button({ title: 'Turn it on', run: () => turningOn(now, turn) }, { kind: 'go', action: turn })))),
    h('p.help', 'A Docker sandbox sends a stand-in token, and the proxy puts the real key in its place on the way to the provider.')),
    outcome(turn), outcome(control), outcome(reload),
    () => (services.state === 'broken' || services.state === 'ended' ? note('warn', 'It is not known whether the proxy runs. ', services.error?.message ?? '') : null),
    facts([
      ['Hides keys', () => (now().enabled ? st('ok', 'On') : st('off', 'Off'))],
      ['Proxy', () => { const u = unit.value; return u ? st(states[u.state] ?? 'warn', u.said || u.state) : now().pid ? st(now().listening ? 'ok' : 'warn', now().listening ? 'Running' : 'Started, not listening yet') : st('off', 'Not running') }],
      ['Reads the keys from', () => now().credentialSource], ['Sandboxes without it', () => (now().enforce ? 'Refuse to start' : 'Start all the same')], ['Port', () => String(now().port)],
    ]),
    () => (unit.value?.unwell ? note('warn', unit.value.unwell) : null),
    () => (now().uncoveredNote ? note('warn', inline(now().uncoveredNote)) : null),
    h('div.pad.stack',
      h('div.row.acts', each(() => (unit.value?.verbs ?? []).filter((v) => verbs[v]), (v) => v, (v) => button({ title: verbs[v.peek()], run: () => { control.run(v.peek()) } }, { action: control, kind: v.peek() === 'down' ? 'no' : '', disabled: busy })),
        when(() => !!now().config, () => [button({ title: 'Read the rules again', run: () => { reload.run() } }, { action: reload, disabled: busy }), button({ title: 'Set it up again', run: () => turningOn(now, turn, true) }, { kind: 'ghost', action: turn })]),
        when(() => !!now().rotateWarning, () => button({ title: 'New stand-in tokens', run: () => { turn.run({ on: true, again: true, rotate: true }) } }, { kind: 'no', action: turn }))),
      () => { const lines = turn.progress.value ?? []; return lines.length ? h('div.steps-said', { role: 'log', 'aria-label': 'What the server does' }, lines.map((l) => h('p', { class: l.tone === Tone.DETAIL ? 'help' : '' }, tones[l.tone] ? st(tones[l.tone], '', { bare: true }) : null, h('span', inline(l.text))))) : null },
      when(busy, () => h('div.row', button({ title: 'Stop', run: () => turn.stop() }, { small: true }))),
      kv(() => [['Program', now().binary || 'Not installed. Turning the proxy on installs it.'], ['Version', now().version], ['Rules file', now().config], ['Certificate', now().authority]])))
}

/** Turning it on, with what can be chosen before. @param {() => Status} now @param {import('../link/act.js').Action<[Turn], any>} turn @param {boolean} [again] */
function turningOn(now, turn, again = false) {
  const source = signal(''), port = signal(''), stopped = signal('start')
  const wrong = () => (port.value.trim() && !/^\d{1,5}$/.test(port.value.trim()) ? 'A port is a number.' : '')
  dialog(again ? 'Set the key proxy up again' : 'Turn the key proxy on', (close) => {
    const stores = load(() => SecretService.Sources({ bare: true }), { name: 'The secret stores' })
    return h('div.confirm', form({
      action: turn, submit: again ? 'Set it up' : 'Turn it on', cancel: close, ready: () => !wrong(),
      // What the server does shows on the page, so the dialog makes way for it.
      run: () => { close(); turn.run({ on: true, again, credentialSource: source.peek(), tunnelPort: Number(port.peek().trim()) || 0, stopped: stopped.peek() === 'stopped' }) },
    }, h('p.prose', 'icebath looks for your provider keys, installs the proxy when it is missing, and makes a certificate and a stand-in token for each key.'),
    field({ label: 'Read the real keys from', help: 'The environment, or one of your API key sources.' }, (tied) => choices({ tied, value: source, options: () => [{ value: '', title: `As it is: ${now().credentialSource || 'env'}` }, { value: 'env', title: 'The environment' }, ...(stores.value?.sources ?? []).map((s) => ({ value: s.name, title: s.label }))] })),
    input({ label: 'Port', value: port, placeholder: String(untrack(now).port), inputmode: 'numeric', error: wrong, help: 'The proxy takes the two ports after it too.' }),
    h('div.f', h('div.flabel', 'Then'), segments({ label: 'Then', value: stopped, options: [{ value: 'start', title: 'Start the proxy' }, { value: 'stopped', title: 'Leave it stopped' }] }))))
  })
}

/** @param {() => Status} now @param {{ value: string }} tab */
const keys = (now, tab) => [
  () => (now().uncoveredNote ? note('warn', inline(now().uncoveredNote)) : null),
  table({
    label: 'Keys the proxy puts in', items: () => now().mappings, key: (m) => m.env,
    columns: [
      { title: 'Key', class: 'name', cell: (m) => [() => m().env, () => (m().aliases.length ? h('span.muted', ` also ${m().aliases.join(', ')}`) : null)] },
      { title: 'Goes to', cell: (m) => () => m().hosts.join(', ') }, { title: 'In the headers', wide: true, cell: (m) => () => m().headers.join(', ') },
      { title: 'Sandboxes have', wide: true, cell: () => 'A stand-in token' },
    ],
    empty: () => empty('No key passes through it', 'The proxy finds your provider keys when it is turned on.', button({ title: 'See its state', run: () => { tab.value = 'state' } })),
  }),
]

/** What the proxy wrote about the requests that passed it. */
function log() {
  const file = load(async (call) => {
    // The log of the proxy lies in the proxy's own folder, beside its rules.
    const [{ files }, { config }] = await Promise.all([call(LogsService.Files({})), call(EgressService.Status({}))])
    const folder = config.replace(/[^/\\]*$/, '')
    const one = (folder && files.find((f) => f.paths.some((p) => p.startsWith(folder)))) || null
    return { one, read: one ? await call(LogsService.Read({ file: one.name, count: 300 })) : null }
  }, { every: 5000, name: 'The record of the proxy' })
  return show(file, (now) => () => {
    const { one, read } = now()
    if (!one || !read) return empty('The proxy has written nothing yet', 'Once it runs, every request that passes it is listed here.')
    return h('div.pad', h('p.help', `${one.title}, ${bytes(one.size)}${read.cut ? ', the newest lines' : ''}`), h('div.log.proxylog', { tabindex: 0, role: 'log', 'aria-label': one.title }, [...read.records].reverse().map((r) => h('div', h('time', { title: moment(r.time) }, r.time ? r.time.toLocaleTimeString() : ''), h('span', r.message || r.text)))))
  }, { what: 'The record of the proxy' })
}
