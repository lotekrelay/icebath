// Extensions that a project brings in its own folder. None runs before the person allowed it for the files as they are.

import { each, h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { ExtensionService } from '../../gen/extensions.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did } from '../../link/outcome.js'
import { settingLink } from '../../shell/nav.js'
import { input, toggle } from '../../ui/fields.js'
import { button, empty, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { grantList } from './review.js'

/** @typedef {import('../../gen/extensions.js').ProjectExtension} Local */

const marks = /** @type {Record<string, [import('../../ui/parts.js').Mark, string]>} */ ({ on: ['ok', 'allowed'], off: ['off', 'off'], waiting: ['need', 'waits for your word'], changed: ['need', 'changed since you allowed it'], broken: ['fail', 'broken'] })

/** @param {import('../../shell/registry.js').Visit} visit */
export function projects(visit) {
  const folder = visit.param('folder'), typed = signal(folder.value)
  const list = load(() => ExtensionService.Projects({ folder: folder.value }), { every: 15_000, name: 'The project extensions' })
  const again = () => { list.reload(); return did() }
  const allow = act('Answer for the extension', (/** @type {Local} */ e, /** @type {boolean} */ on) => ExtensionService.AllowProject({ folder: folder.value || e.root, dir: e.dir, on }), again)
  const turn = act('Turn it on or off', (/** @type {Local} */ e, /** @type {boolean} */ on) => ExtensionService.TurnProject({ dir: e.dir, on }), again)
  const forget = act('Forget the answer', (/** @type {Local} */ e) => ExtensionService.ForgetProject({ folder: folder.value || e.root, dir: e.dir }), again, { confirm: (e) => ({ title: `Forget what you said about ${e.title}?`, text: 'It stops, and the next conversation in that project asks again.', yes: 'Forget it' }) })
  const set = act('Save the setting', (/** @type {Local} */ e, /** @type {string} */ key, /** @type {string} */ value) => ExtensionService.SetProjectSetting({ folder: folder.value || e.root, dir: e.dir, key, value }), again)
  const one = (/** @type {{ readonly value: Local, peek(): Local }} */ e) => h('section.project', { class: () => (['waiting', 'changed'].includes(e.value.state) ? 'gate brackets' : '') }, h('div.row', h('h3', () => e.value.title), st(() => marks[e.value.state]?.[0] ?? 'off', () => marks[e.value.state]?.[1] ?? e.value.state), () => (e.value.running ? tag('runs now', { ice: true }) : null), h('span.grow'),
    when(() => e.value.state === 'on' || e.value.state === 'off', () => toggle({ label: `Turn ${e.peek().title} on`, bare: true, on: () => e.value.state === 'on', run: (on) => { turn.run(e.peek(), on) }, disabled: () => turn.pending.value }))),
  h('p.help', () => e.value.description), h('p.help', h('code', () => e.value.dir)), () => (e.value.why ? h('p.help', e.value.why) : null), () => (e.value.replaces ? note('warn', 'It takes the place of the extension with the same name of this profile while you work in the project.') : null),
  () => (e.value.review.length ? [label('What it may do'), grantList(e.value.review)] : null),
  each(() => e.value.settings, (s) => s.key, (s) => { const text = signal(s.peek().typed); return h('form.row.bottom', { novalidate: true, onsubmit: (/** @type {Event} */ ev) => { ev.preventDefault(); set.run(e.peek(), s.peek().key, text.peek().trim()) } }, input({ label: s.peek().title || s.peek().key, value: text, help: [s.peek().about, ' ', () => (s.value.kept ? 'You set it.' : 'It has its default.')] }), button({ title: `Save ${s.peek().key}`, run: () => {} }, { type: 'submit', small: true, label: 'Save', disabled: () => text.value === s.value.typed })) }),
  h('div.row.acts', when(() => e.value.state === 'waiting' || e.value.state === 'changed', () => [button({ title: 'Allow it', run: () => { allow.run(e.peek(), true) } }, { kind: 'go', action: allow }), button({ title: 'Do not allow it', run: () => { allow.run(e.peek(), false) } }, { disabled: () => allow.pending.value })]),
    when(() => e.value.state === 'on' || e.value.state === 'off', () => button({ title: 'Forget my answer', run: () => { forget.run(e.peek()) } }, { small: true, kind: 'ghost' }))))
  return h('div.scroll', h('div.pad.stack', h('p.prose', 'A project can bring extensions in its own folder. They run only while you work in it, and only once you allowed them. When their files change you are asked again.'),
    show(list, (now) => [
      when(() => !now().on, () => note('warn', 'Extensions of projects are turned off in this profile. ', h('a', { href: settingLink('extensions.projects') ?? '' }, 'Turn them on'))),
      h('form.row.bottom', { novalidate: true, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); folder.value = typed.peek().trim(); list.reload() } }, input({ label: 'Folder of a project on the server\'s computer', value: typed, focus: true, placeholder: '/home/you/code/project' }), button({ title: 'Look in it', run: () => {} }, { type: 'submit', disabled: () => !typed.value.trim() })),
      outcome(allow), outcome(turn), outcome(forget), outcome(set), terminalWay(() => [allow, turn, forget, set].map((a) => a.outcome.value?.error)),
      when(() => !!folder.value, () => [label(() => now().root || folder.value), each(() => now().extensions, (e) => e.dir, one, () => empty('This project brings no extension', 'One would be a folder under .icebath/plugins in it.')), () => now().refused.map((r) => note('warn', h('code', r.dir), ' ', r.why))]),
      when(() => now().agreed.length > 0, () => [label('What you said about other projects'), each(() => now().agreed, (e) => e.dir, one)]),
      when(() => !folder.value && !now().agreed.length, () => h('p.help', 'You have not answered for an extension of any project yet.')),
    ], { what: 'The project extensions' })))
}
