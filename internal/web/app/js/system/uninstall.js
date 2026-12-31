// Removing icebath from the server's computer. The server plans it, the page shows every item, and nothing goes before the person typed the word
// the plan names.

import { h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { UninstallService } from '../gen/uninstall.js'
import { task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, partly } from '../link/outcome.js'
import { input, segments } from '../ui/fields.js'
import { table } from '../ui/list.js'
import { button, note, show, st } from '../ui/parts.js'
import { block, nothingYet, reveal, runView, said, several, terminalWay } from './common.js'

/** @typedef {import('./common.js').Mark} Mark */
/** @type {Record<string, [Mark, string]>} */
const outcomes = { stopped: ['done', 'stopped'], removed: ['done', 'removed'], later: ['warn', 'goes once the server ended'], kept: ['off', 'kept'], failed: ['fail', 'failed'] }

/** @param {{ value: string }} plan Whether the plan shows, a part of the address, so /uninstall leads to it. */
export function uninstallBlock(plan) {
  const open = { get value() { return !!plan.value }, set value(v) { plan.value = v ? 'plan' : '' }, peek: () => untrack(() => !!plan.value) }
  return h('div.sys-remove', block('Remove icebath', button({ title: 'Plan the removal', run: () => { open.value = !open.peek() } }, { small: true, kind: 'no', label: () => (open.value ? 'Close' : 'Plan the removal') }), h('p.help.pad', 'Takes icebath off the server\'s computer, with or without your data. Planning it changes nothing.'), when(() => open.value, planned)))
}

function planned() {
  const mode = signal('program'), chosen = signal(/** @type {string[]} */ ([])), every = signal(true), word = signal('')
  const scope = () => ({ mode: mode.value, everyProfile: mode.value !== 'program' && every.value, profiles: mode.value === 'program' || every.value ? [] : chosen.value })
  const ready = () => mode.value === 'program' || every.value || chosen.value.length > 0
  const plan = load(() => (ready() ? UninstallService.Plan({ scope: scope() }) : null), { name: 'The plan of the removal' })
  /** @type {string[]} */
  let known = []
  const names = () => (plan.value ? (known = plan.value.profiles) : known)
  const current = () => plan.state === 'ready' && !plan.busy
  /** @type {import('../link/act.js').Action<[], import('./common.js').Going>} */
  const run = task('Remove icebath', () => UninstallService.Run({ scope: plan.peek()?.scope ?? scope(), confirm: word.peek().trim() }), {
    background: true,
    confirm: () => ({ title: `Remove icebath from ${plan.peek()?.computer || 'this computer'}?`, text: mode.peek() === 'program' ? 'The program goes and your data stays.' : 'Conversations, settings, keys and memory of these profiles are deleted and cannot be brought back without a backup.', yes: 'Remove it', danger: true, body: () => h('p.help', `${plan.peek()?.items.filter((i) => i.goes).length ?? 0} things are removed, all of them in the list behind this.`) }),
    progress: (going = nothingYet(), m) => (m.step ? { ...said(going, m.step), status: m.step } : m.done ? said(going, `${m.done.title} ${m.done.where}: ${(outcomes[m.done.outcome] ?? ['', m.done.outcome])[1]}${m.done.why ? `. ${m.done.why}` : ''}`, (outcomes[m.done.outcome] ?? ['off', ''])[0]) : going),
    outcome: (m) => {
      const a = m.account
      if (!a) return null
      const bad = a.done.filter((d) => d.outcome === 'failed'), more = { detail: [...bad.map((d) => `${d.title}: ${d.why}`), ...a.notes, a.ends ? 'The server stops now, so this page loses it.' : ''].map(reveal) }
      return bad.length ? (bad.length < a.done.length ? partly : failed)('Part of it could not be removed.', more) : did('icebath is removed.', more)
    },
  })
  return h('div.sys-form', h('div.pad.sys-form',
    segments({ label: 'What to remove', value: mode, options: [{ value: 'program', title: 'Only the program' }, { value: 'everything', title: 'The program and the data' }, { value: 'data', title: 'Only the data' }], onpick: () => { word.value = '' } }),
    when(() => mode.value !== 'program', () => h('div', h('div.row', h('button.sw', { type: 'button', role: 'switch', 'aria-label': 'Every profile', 'aria-checked': () => String(every.value), onclick: () => { every.value = !every.peek(); word.value = '' } }), h('span', 'Every profile')), when(() => !every.value, () => several('Profiles', () => names().map((n) => ({ value: n, title: n })), chosen)))),
    when(() => !ready(), () => h('p.help', 'Choose the profiles whose data goes.'))),
  show(plan, (p) => [
    when(() => !p().local, () => note('warn', 'This removes icebath from the server\'s computer', () => (p().computer ? `, ${p().computer},` : ''), ' and not from yours.')),
    table({ label: 'What the removal does', items: () => p().items.map((i, n) => ({ i, n })), key: (x) => `${x.n} ${x.i.title} ${x.i.where}`, group: (x) => (x.i.goes ? 'Goes' : 'Stays'), columns: [
      { title: 'What', class: 'name', cell: (x) => () => x().i.title }, { title: '', cell: (x) => st(() => (x().i.goes ? (x().i.runs ? 'run' : 'warn') : 'off'), () => (x().i.goes ? (x().i.runs ? 'runs, is stopped first' : 'removed') : 'kept')) }, { title: 'Profile', wide: true, cell: (x) => () => x().i.profile || 'all' }, { title: 'Where', class: 'desc', cell: (x) => () => reveal(x().i.kept || x().i.where) }] }),
    h('form.pad.narrow.form', { onsubmit: (/** @type {Event} */ e) => e.preventDefault() }, input({ label: `Type ${p().confirm} to go on`, value: word, help: 'Then the button works, and it asks once more.' }),
      h('div.row', button({ title: 'Remove icebath', run: () => { run.run() } }, { kind: 'no', action: run, disabled: () => !current() || word.value.trim() !== p().confirm })))], { what: 'The plan of the removal' }),
  terminalWay([run]), runView(run, { label: 'Removing', stop: false }))
}
