// Code warnings: the dangerous patterns the server looks for in what the agent writes, how often each was found, and a scan by hand.

import { each, h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { SecurityGuidanceService } from '../gen/plugins_securityguidance.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { did, note as nothing } from '../link/outcome.js'
import { area, form, input, segments, toggle } from '../ui/fields.js'
import { table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, inline, note, outcome, show, st } from '../ui/parts.js'
import { listSetting } from './state.js'

/** The setting that turns patterns off, by the name the service gives it. */
const RULES_OFF = 'security_guidance.rules_off'

export function warnings() {
  const status = live(() => SecurityGuidanceService.Watch({}), { name: 'The code warnings' })
  const off = listSetting(RULES_OFF, 'Change the pattern'), turn = off.action
  /** @param {import('../gen/plugins_securityguidance.js').Rule} rule @param {boolean} on */
  const change = (rule, on) => off.change((now) => (on ? now.filter((x) => x !== rule.name) : [...now.filter((x) => x !== rule.name), rule.name]),
    { title: `Turn “${rule.title}” off?`, yes: 'Turn it off' }, on ? { title: `Turn “${rule.title}” on?`, text: `${rule.about}.`, yes: 'Turn it on' } : null)
  return show(status, (now) => h('div.warnings',
    h('div.pad.stack', () => (now().enabled ? null : note('warn', h('strong', 'Code warnings are off.'), ' Nothing checks what the agent writes.')), h('p.prose', () => inline(now().said)), () => now().overrides.map((line) => note('warn', inline(line))),
      h('div.row', button({ title: 'Scan a file or a text', key: 's', run: scanning })), outcome(turn)),
    table({
      label: 'Patterns', items: () => now().rules, key: (r) => r.name,
      columns: [
        { title: 'Pattern', class: 'name', cell: (r) => () => r().title },
        { title: 'What it catches', class: 'desc', wide: true, cell: (r) => () => r().about },
        { title: 'Since the start', width: '190px', cell: (r) => h('span', { title: () => r().tally }, () => (r().broken || r().refused ? st('fail', r().state) : r().warned ? st('warn', r().state) : h('span.muted', r().state))) },
        { title: 'On', width: '70px', right: true, cell: (r) => toggle({ label: untrack(r).title, bare: true, tab: false, on: () => r().on, run: (on) => { change(untrack(r), on) }, disabled: () => turn.pending.value }) },
      ],
      commands: (r) => [{ title: r.on ? 'Turn the pattern off' : 'Turn the pattern on', key: 't', run: () => { change(r, !r.on) } }],
    })), { what: 'The code warnings' })
}

/** Looks at one file or text, the way the agent's own writes are looked at. */
function scanning() {
  const how = signal('path'), path = signal(''), text = signal('')
  const found = signal(/** @type {import('../gen/plugins_securityguidance.js').ScanResponse | null} */ (null))
  const scan = act('Scan it', () => SecurityGuidanceService.Scan(how.peek() === 'path' ? { path: path.peek().trim() } : { path: path.peek().trim() || 'text', text: text.peek(), cwd: '/' }), (a) => { found.value = a; return a.findings.length ? nothing(a.said) : did(a.said) })
  dialog('Scan a file or a text', (close) => h('div.confirm',
    h('div', segments({ label: 'What to scan', value: how, options: [{ value: 'path', title: 'A file' }, { value: 'text', title: 'A text' }], onpick: () => { scan.clear(); found.value = null } })),
    form({ action: scan, submit: 'Scan it', cancel: close, ready: () => (how.value === 'path' ? !!path.value.trim() : !!text.value.trim()), run: () => scan.run() },
      when(() => how.value === 'text', () => area({ label: 'Text', value: text, rows: 8 })),
      input({ label: 'File', value: path, focus: true, help: 'A path on the server\'s computer. For a text it says what kind of file it would be, such as app.js.' })),
    when(() => !!found.value?.findings.length, () => h('div.list', each(() => found.value?.findings ?? [], (f) => f.name, (f) => h('div.line', h('b', () => f.value.title), h('p.help', () => f.value.about), h('p.prose', () => inline(f.value.reminder))))))), { wide: true })
}
