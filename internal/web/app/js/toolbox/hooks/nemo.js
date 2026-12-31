// NeMo Relay: plugins of others that see and change every prompt, reply and tool call. What it can do, how it stands and its words are the server's.

import { choose, each, h, when } from '../../core/dom.js'
import { address } from '../../core/router.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { ConfigService } from '../../gen/config.js'
import { NemoRelayService } from '../../gen/plugins_nemorelay.js'
import { RunnerService } from '../../gen/runner.js'
import { act, task } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { live } from '../../link/live.js'
import { load } from '../../link/load.js'
import { did, failed, partly } from '../../link/outcome.js'
import { parseValue, writeValue } from '../../settingsform/yaml.js'
import { area, form, toggle } from '../../ui/fields.js'
import { ago, moment, number } from '../../ui/format.js'
import { table } from '../../ui/list.js'
import { button, empty, facts, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { Mark } from '../../gen/status.js'

/** @typedef {import('../../gen/plugins_nemorelay.js').Plugin} Plugin */
/** @typedef {import('../../gen/plugins_nemorelay.js').PluginsResponse} File */
/** @typedef {import('../../gen/plugins_nemorelay.js').Standing} Standing */

const OFF = 'nemo_relay.off'
/** @param {string} mark @returns {import('../../ui/parts.js').Mark} */
const markOf = (mark) => /** @type {Record<string, import('../../ui/parts.js').Mark>} */ ({ [Mark.GOOD]: 'ok', [Mark.WARN]: 'warn', [Mark.BAD]: 'fail' })[mark] ?? 'off'
/** @param {Plugin} p @returns {import('../../ui/parts.js').Mark} */
const stateOf = (p) => (p.state === 'loaded' ? 'ok' : p.state === 'failed' ? 'fail' : p.state === 'refused' ? 'warn' : 'off')

export function nemo() {
  const status = live(() => NemoRelayService.Watch({}), { name: 'NeMo Relay' })
  const switching = task('Turn NeMo Relay on or off', (/** @type {Standing} */ s, /** @type {boolean} */ on) => NemoRelayService.Switch({ on }), {
    progress: (/** @type {string[] | undefined} */ shown, m) => (m.line && !m.done ? [...(shown ?? []), m.line].slice(-200) : shown ?? []),
    outcome: (m) => (m.done ? (m.ok ? did(m.line) : failed(m.line)) : null), background: true,
    confirm: (s, on) => ({ title: on ? 'Turn NeMo Relay on?' : 'Turn NeMo Relay off?', text: [s.confirm, on ? s.warning : ''].filter(Boolean).join('\n\n'), yes: on ? 'Turn it on' : 'Turn it off', danger: on }) })
  const restart = act('Restart NeMo Relay', () => RunnerService.Control({ name: 'nemo-relay', verb: 'restart', unit: 'runtime' }), (a) => (a.refusal ? failed(a.refusal, { detail: a.done, next: a.hint }) : did(a.done, { detail: a.notes })))
  const keep = act('Change which plugins run', (/** @type {{ from: string[], to: string[] }} */ x) => ConfigService.Set({ key: OFF, value: writeValue(x.to) }), (a) => did(a.note))
  const off = load(() => ConfigService.Get({ key: OFF }), { name: 'The plugins kept out' })
  const list = () => { const v = off.value?.setting ? parseValue(off.value.setting.value) : []; return /** @type {string[]} */ (Array.isArray(v) ? v.map(String) : []) }
  const turn = async (/** @type {Plugin} */ p) => { const from = list(), to = p.keptOff ? from.filter((n) => !p.keptBy.includes(n)) : [...from, p.name]; if ((await keep.run({ from, to })).tone !== 'bad') off.reload() }
  return show(status, (now) => {
    const s = () => /** @type {Standing} */ (now().standing)
    return when(() => !!now().standing, () => [
      h('div.dh', h('div.row.apart', h('div.row', h('h2', 'NeMo Relay'), st(() => markOf(s().mark), () => s().headline)), h('div.row',
        when(() => s().on, () => button({ title: 'Restart', run: () => { restart.run() } }, { action: restart })), when(() => switching.pending.value, () => button({ title: 'Stop', run: () => switching.stop() }, { kind: 'no' })),
        toggle({ label: 'NeMo Relay is on', bare: true, on: () => s().on, run: (to) => { switching.run(s(), to) }, disabled: () => switching.pending.value }))), h('p.help.pre', () => s().warning)),
      outcome(switching), outcome(restart), outcome(keep),
      when(() => (switching.progress.value?.length ?? 0) > 0, () => h('div.pad', h('pre.code', { tabindex: 0, 'aria-label': 'The steps' }, () => switching.progress.value?.join('\n')))),
      when(() => s().restartSaid, () => h('div.pad', note('warn', () => s().restartSaid))),
      when(() => s().why && s().phase !== 'running', () => h('div.pad', note(s().phase === 'broken' ? 'warn' : '', () => s().why))),
      when(() => s().unsupported, () => h('div.pad', note('warn', () => s().unsupported))),
      () => facts([['Now', s().phaseSaid], ['Installation', s().installedSaid], ...(s().relay ? [/** @type {[string, any]} */ (['Version', s().relay])] : []), ...(s().python ? [/** @type {[string, any]} */ (['Python', s().python])] : []), ...(s().pid ? [/** @type {[string, any]} */ (['Process', String(s().pid)])] : []),
        ...(s().since ? [/** @type {[string, any]} */ (['Since', ago(s().since)])] : []), ...(s().nextStart ? [/** @type {[string, any]} */ (['Starts again', ago(s().nextStart)])] : []), ['Conversations open in it', number(s().sessions)], ...counted(s())]),
      h('div.pad.stack.w-wide-stack', label('Plugins'), h('p.help', () => s().pluginsSaid)),
      when(() => s().plugins.length > 0, () => table({ label: 'Plugins of NeMo Relay', items: () => s().plugins, key: (p) => `${p.name} ${p.kind}`, commands: (p) => [{ title: p.keptOff ? 'Let it run' : 'Keep it out', key: 'Space', run: () => { turn(p) } }], columns: [
        { title: 'Runs', width: '62px', cell: (p) => toggle({ label: p().title, bare: true, tab: false, on: () => !p().keptOff, run: () => { turn(p()) }, disabled: () => keep.pending.value || off.state !== 'ready' }) },
        { title: 'Plugin', class: 'name', cell: (p) => () => p().title }, { title: 'State', cell: (p) => () => st(stateOf(p()), p().said) }, { title: '', wide: true, cell: (p) => () => (p().dynamic ? tag('dynamic') : null) }] })),
      h('div.pad.stack.w-wide-stack', label('The plugins file'), h('p.help', h('code', () => s().pluginsFile)), file(s)),
      when(() => s().failures.length > 0, () => h('div.pad.stack.w-wide-stack', label('What failed lately'), () => [...s().failures].reverse().map((f) => h('div.line', h('time.muted', moment(f.at)), ' ', f.what)))),
      when(() => s().events.length > 0, () => h('div.pad.stack.w-wide-stack', label('What the plugins reported'), h('div.row.w-cats', () => Object.entries(s().eventCounts).map(([k, n]) => tag(`${k} ${number(n)}`))), () => [...s().events].reverse().slice(0, 40).map((e) => h('div.line.row', h('span.muted', e.at), h('b', e.name), h('span.help', [e.kind, e.category].filter(Boolean).join(', ')))))),
      when(() => s().configPaths.length > 0, () => h('div.pad.stack', label('Files it reads'), () => s().configPaths.map((p) => h('code', p)))),
      when(() => s().on && !!s().log, () => h('p.pad', h('a', { href: address('logs', s().log) }, 'Read its log'))),
    ])
  }, { what: 'NeMo Relay' })
}

/** @param {Standing} s @returns {[string, any][]} */
function counted(s) {
  const c = s.counts
  if (!c) return []
  return /** @type {[string, number][]} */ ([['Tool calls through it', c.tools], ['Model requests through it', c.models + c.streams], ['Refused by a plugin', c.refusals], ['Went on without it', c.fallbacks], ['Steps not recorded', c.lost], ['Starts', c.starts], ['Ended by itself', c.exits]]).filter(([, n]) => n).map(([k, n]) => [k, number(n)])
}

/** The plugins file, with what the runtime says of it. While NeMo Relay is on, reading it here checks it. @param {() => Standing} s */
function file(s) {
  const text = signal(''), base = signal('')
  const read = load(() => { s().pluginsFile; return NemoRelayService.Plugins({}) }, { name: 'The plugins file' })
  const last = signal(/** @type {File | null} */ (null))
  effect(() => { const now = read.value; if (!now) return; untrack(() => { if (text.peek() === base.peek()) text.value = now.text; base.value = now.text; last.value = now }) })
  const judge = (/** @type {File} */ a) => { if (stayed()) last.value = a; return a.failure ? failed(a.message || a.failure) : a.diagnostics.some((d) => d.level === 'error') ? failed(a.message) : a.diagnostics.length ? partly(a.message) : did(a.message) }
  const check = act('Check the file', () => NemoRelayService.Save({ text: text.peek(), check: true }), judge)
  const save = act('Save the file', () => NemoRelayService.Save({ text: text.peek() }), (a) => { const o = judge(a); if (a.saved && stayed()) base.value = text.peek(); return a.saved || o.tone === 'bad' ? o : failed(a.message) })
  return show(read, (now) => [
    when(() => !(last.value ?? now()).exists, () => empty('There is no plugins file yet', 'Write one below. It is made when you save it.')),
    form({ action: save, submit: 'Save the file', run: () => save.run(), ready: () => text.value !== base.value, cancel: () => { text.value = base.peek() } }, area({ label: 'plugins.toml', value: text, rows: 12 }), outcome(check)),
    h('div.row', button({ title: 'Check it', run: () => { check.run() } }, { action: check, small: true })),
    choose(() => last.value, (f) => (f ? [f.failure ? h('p.e', f.failure) : null, each(() => f.diagnostics, (d, i) => i, (d) => h('div.line', st(d.peek().level === 'error' ? 'fail' : 'warn', d.peek().level), ' ', d.peek().message, d.peek().component ? h('p.help', [d.peek().component, d.peek().field].filter(Boolean).join(', ')) : null))] : null)),
  ], { what: 'The plugins file' })
}
