// The gate before an extension gets into the profile: where it comes from, what it asks for, what the scan found and what it lacks. Installing, updating
// and trying something of the catalog all go through it.

import { choose, h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { ExtensionService } from '../../gen/extensions.js'
import { act } from '../../link/act.js'
import { here } from '../../link/here.js'
import { did } from '../../link/outcome.js'
import { errorOf, form, input } from '../../ui/fields.js'
import { dialog } from '../../ui/overlay.js'
import { button, facts, label, note, outcome, st, tag } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { goOn } from '../skills/shared.js'
import { brief, loaded, outside } from './shared.js'

/** @typedef {import('../../gen/extensions.js').Review} Review */
/** @typedef {import('../../gen/extensions.js').Need} Need */
/** @typedef {import('../../core/signal.js').Signal<Record<string, string>>} Values */

/** What an extension may do, in the server's words. @param {string[]} grants */
export const grantList = (grants) => (grants.length ? h('ul.grants', grants.map((g) => h('li', g))) : h('p.help', 'It asks for nothing.'))

/** The values an extension needs, one field each. What is typed goes to the server with the install and is kept nowhere here. @param {Need[]} needs @param {Values} values */
export const needFields = (needs, values) => needs.map((n) => input({
  label: n.name, type: n.secret ? 'password' : 'text', complete: n.secret ? 'new-password' : 'off', help: [n.description, n.url ? [' ', outside(n.url, 'Where to get it')] : null],
  value: { get value() { return values.value[n.name] ?? '' }, set value(v) { values.value = { ...values.peek(), [n.name]: v } } } }))

/** What a review says, for the gate of one extension and for each part of a pack. @param {Review} r */
export const reviewed = (r) => [
  h('p.help', r.description),
  facts([['Version', r.replaces ? `${r.version}, in place of ${r.replacedVersion || 'the one here'}` : r.version || 'not given'], ['From', r.source === 'catalog' ? `the catalog${r.tier ? `, ${r.tier}` : ''}` : r.source], ['Runs as', r.runtime || 'files alone, no program'], ['By', r.author || 'not given'], ['License', r.license || 'not given']]),
  r.url ? h('p.help', outside(r.url), r.commit ? ` at ${brief(r.commit)}` : '') : null,
  r.widened ? note('need', h('strong', 'It asks for more than the version you have. '), 'Read what it may do before you go on.') : null,
  label('What it may do'), grantList(r.grants),
  label('What the scan found'),
  r.report ? [note(r.dangerous ? 'need' : 'warn', r.dangerous ? 'The scan calls it dangerous, so it is not installed unless you insist.' : 'The scan advises caution.'), h('pre.code.report', { tabindex: 0, 'aria-label': 'What the scan found' }, r.report)] : h('p.help', 'The server reports no finding.'),
  r.builds ? note('', 'It comes as Go source, which is compiled on the server\'s computer during the install. That can take minutes.') : null,
  r.notes.length ? [label('Worth knowing'), h('ul.grants', r.notes.map((n) => h('li', n)))] : null,
  r.works.length ? h('p.help', `It works together with ${r.works.join(', ')}.`) : null, r.portable ? h('p.help', 'It is a package in the Agent Plugins format.') : null,
  r.tags.length ? h('div.row.wrap', r.tags.map((t) => tag(t))) : null,
]

/**
 * Opens the gate. Without a source and a name it asks for a source.
 * @param {{ source?: string, update?: string, title?: string, done?: (name: string) => void }} o done is called with the extension once the dialog of an install that worked is gone. update is the name of an installed extension to bring up to date.
 */
export function reviewExtension({ source = '', update = '', title = '', done = () => {} }) {
  const drop = act('Drop the review', (/** @type {string} */ token, /** @type {string} */ profile) => ExtensionService.Cancel({ token, profile }), () => did())
  const from = signal(source), ref = signal(''), values = signal(/** @type {Record<string, string>} */ ({}))
  const review = signal(/** @type {Review | null} */ (null))
  /** @type {import('../../core/signal.js').Signal<'ask' | 'look' | 'gate' | 'done'>} */
  const step = signal(/** @type {any} */ (source || update ? 'look' : 'ask'))
  /** The profile the review is for. */
  const at = here.at
  let token = '', there = ''
  dialog(update ? `Update ${title || update}` : title || source ? `Install ${title || source}` : 'Install an extension', (close) => {
    const inspect = act('Look at it', () => (update ? ExtensionService.Update({ name: update }) : ExtensionService.Inspect({ source: from.peek().trim(), ref: ref.peek().trim() })), (r) => { token = r.token; review.value = r; step.value = 'gate'; return did() })
    const install = act('Install the extension', (/** @type {boolean} */ anyway) => ExtensionService.Install({ token, anyway, values: Object.fromEntries(Object.entries(values.peek()).filter(([, v]) => v.trim())) }), (a) => {
      token = ''
      values.value = {}
      step.value = 'done'
      const name = a.extension?.name ?? review.peek()?.name ?? ''
      there = name
      return loaded(a.activation, `${a.extension?.title || name} ${review.peek()?.replaces ? 'is updated' : 'is installed'}${a.extension && !a.extension.on ? ' and turned off' : ''}.`)
    }, { confirm: (anyway) => (anyway ? { title: `Install ${review.peek()?.title} although the scan calls it dangerous?`, text: review.peek()?.report, yes: 'Install it anyway', danger: true } : null) })
    const look = async () => { if (from.peek() || update) step.value = 'look'; await inspect.run() }
    if (source || update) queueMicrotask(look)
    /** @type {HTMLElement} */
    let box
    goOn(() => box, () => [step.value, inspect.pending.value])
    return h('div.confirm', { ref: (/** @type {any} */ x) => { box = x } }, choose(() => step.value, (now) => {
      const r = review.peek()
      if (now === 'ask' || (now === 'look' && !source && !update)) return form({ action: inspect, submit: 'Look at it', cancel: close, ready: () => !!from.value.trim(), run: () => inspect.run() },
        input({ label: 'Where it is', value: from, focus: true, placeholder: 'A name of the catalog, owner/repo, https://... or a folder', error: errorOf(inspect, 'source'), help: 'A folder is one on the server\'s computer, with its whole path. Add #folder for a part of a repository. It is fetched and scanned first, and you see what it asks for before anything is installed.' }),
        input({ label: 'Branch, tag or commit', value: ref, help: 'Leave it empty for the newest.' }))
      if (now === 'look') return [when(() => inspect.pending.value, () => st('run', 'It is fetched and scanned')), outcome(inspect), terminalWay(() => [inspect.outcome.value?.error]),
        when(() => !inspect.pending.value, () => h('div.row.acts', button({ title: 'Try again', run: look }, { focus: true }), button({ title: 'Close', run: close }, { kind: 'ghost' })))]
      if (now === 'gate' && r) return h('form.gate.brackets', { novalidate: true, 'aria-label': `${r.title} waits for your word`, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (!install.pending.peek()) install.run(r.dangerous) } }, h('h3', r.title), reviewed(r),
        r.missing.length ? [label('What it needs from you'), needFields(r.missing, values), h('p.help', () => (r.missing.every((n) => values.value[n.name]?.trim()) ? 'They are saved in the keys of this profile.' : 'Without them it is installed and says that it needs them.'))] : null,
        outcome(install), terminalWay(() => [install.outcome.value?.error]),
        h('div.row.acts', button({ title: r.dangerous ? 'Install it anyway' : r.replaces ? 'Update it' : 'Install it', run: () => {} }, { type: 'submit', kind: r.dangerous ? 'no' : 'go', action: install, focus: !r.dangerous && !r.missing.length }), button({ title: 'Do not install', run: close }, { focus: r.dangerous, disabled: () => install.pending.value })))
      return [outcome(install), h('div.row.acts', button({ title: 'Close', run: close }, { kind: 'go', focus: true }))]
    }))
  }, { wide: true, onclose: () => { if (token) drop.run(token, at.name); if (there && here.at === at) done(there) } })
}
