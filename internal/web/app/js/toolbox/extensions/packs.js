// Packs: a file that names extensions, settings and skills which belong together. Looking into one, installing it, making one, and checking a folder or a
// file of one's own against the rules of an install.

import { h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { ExtensionService, FindingLevel, Verdict } from '../../gen/extensions.js'
import { act } from '../../link/act.js'
import { here } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed, note as said, partly } from '../../link/outcome.js'
import { saveFile } from '../../ui/download.js'
import { errorOf, form, input, toggle } from '../../ui/fields.js'
import { moment } from '../../ui/format.js'
import { browse, commandButtons } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, facts, kv, label, note, outcome, show, st } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { goOn } from '../skills/shared.js'
import { grantList, needFields, reviewed } from './review.js'
import { brief } from './shared.js'

/** @typedef {import('../../gen/extensions.js').Pack} Pack */
/** @typedef {import('../../gen/extensions.js').PackReview} PackReview */
/** @typedef {import('../../gen/extensions.js').PackStep} PackStep */

/** How the parts of a pack went, each in the server's sentence. @param {PackStep[]} steps */
const stepList = (steps) => h('div.switches', steps.map((s) => h('div.switchline', h('div.row', st(s.done ? 'done' : 'fail', s.part)), h('p.help', s.said))))
/** @param {PackStep[]} steps @param {string} well @param {string} [none] */
const wentWith = (steps, well, none = 'Nothing had to change.') => { const bad = steps.filter((s) => !s.done).length; return !steps.length ? said(none) : !bad ? did(well) : bad === steps.length ? failed('None of it worked. Each part says why.') : partly(`${steps.length - bad} of ${steps.length} parts worked. The others say why not.`) }

/** @param {import('../../shell/registry.js').Visit} visit */
export function packs(visit) {
  const chosen = visit.param('pack')
  const list = load(() => ExtensionService.Packs({}), { name: 'The packs' })
  const install = () => installPack(() => list.reload())
  const commands = (/** @type {Pack} */ p) => [{ title: 'Remove', key: 'Delete', danger: true, run: () => removePack(p, () => list.reload()) }]
  return h('div.tabfill', h('div.set-h.filters', h('span.help.grow', 'A pack is a file that names extensions, settings and skills which belong together.'), button({ title: 'Install a pack', key: 'i', run: install }, { small: true }), button({ title: 'Make a pack', key: 'm', run: makePack }, { small: true }), button({ title: 'Check a folder or a file', key: 'c', run: check }, { small: true })),
    show(list, (now) => browse({
      label: 'Packs', items: () => now().packs, key: (p) => p.name, chosen, commands, need: (p) => p.gaps.length > 0, focus: true,
      row: (p) => [h('b.clip', () => p().name), st(() => (p().gaps.length ? 'warn' : 'ok'), () => (p().gaps.length ? 'incomplete' : 'complete')), h('span.muted.clip', () => `${p().parts.length} extensions, ${p().skills.length} skills`)],
      detail: (p) => h('div.scroll', h('div.dh', h('h2', () => p().name)), facts([['Version', () => p().version || 'not given'], ['By', () => p().author || 'not given'], ['Installed', () => moment(p().installed)]]),
        h('div.inset', () => (p().gaps.length ? note('warn', h('strong', 'Parts of it are missing. '), h('span.pre', p().gaps.join('\n'))) : null), commandButtons(() => commands(p()))),
        h('div.pad.stack', kv(() => [['From', p().source], ['Extensions', p().parts.join(', ')], ['Came with it', p().brought.join(', ')], ['Skills', p().skills.join(', ')], ['Settings it set', p().seeded.join(', ')]]))),
      empty: () => empty('No pack is installed', 'Somebody gave you a pack file, or its address? You see every part of it before anything is installed.', button({ title: 'Install a pack', run: install }, { kind: 'go' }), button({ title: 'Make a pack', run: makePack })),
    }), { what: 'The packs' }))
}

/** @param {() => void} changed */
function installPack(changed) {
  const drop = act('Drop the review', (/** @type {string} */ token, /** @type {string} */ profile) => ExtensionService.CancelPack({ token, profile }), () => did())
  const at = here.at
  let token = ''
  dialog('Install a pack', (close) => {
    const from = signal(''), pack = signal(/** @type {PackReview | null} */ (null)), steps = signal(/** @type {PackStep[] | null} */ (null))
    const agreed = signal(/** @type {string[]} */ ([]))
    /** What is typed for each extension, by its name. @type {Map<string, import('../../core/signal.js').Signal<Record<string, string>>>} */
    const values = new Map()
    const look = act('Look into the pack', () => ExtensionService.ShowPack({ source: from.peek().trim() }), (r) => { token = r.token; for (const p of r.parts) values.set(p.name, signal({})); pack.value = r; return did() })
    const dangerous = () => (pack.value?.parts ?? []).filter((p) => p.review?.dangerous && agreed.value.includes(p.name))
    const install = act('Install the pack', () => ExtensionService.InstallPack({ token, agreed: agreed.peek(), anyway: dangerous().map((p) => p.name), values: Object.fromEntries([...values].map(([name, v]) => [name, { values: Object.fromEntries(Object.entries(v.peek()).filter(([, x]) => x.trim())) }]).filter(([, v]) => Object.keys(/** @type {any} */ (v).values).length)) }),
      (a) => { token = ''; for (const v of values.values()) v.value = {}; steps.value = a.steps; changed(); return wentWith(a.steps, 'The pack is installed.') }, {
        confirm: () => (dangerous().length ? { title: `Install ${dangerous().map((p) => p.title || p.name).join(', ')} although the scan calls it dangerous?`, text: dangerous().map((p) => p.review?.report).join('\n\n'), yes: 'Install it anyway', danger: true } : null) })
    const asked = (/** @type {import('../../gen/extensions.js').PackPart} */ p) => p.asks.length > 0 || !!p.review?.dangerous
    /** @type {HTMLElement} */
    let box
    goOn(() => box, () => [pack.value, steps.value])
    return h('div.confirm', { ref: (/** @type {any} */ x) => { box = x } }, () => {
      const r = pack.value
      if (steps.value) return [outcome(install), stepList(steps.value), h('div.row.acts', button({ title: 'Close', run: close }, { kind: 'go', focus: true }))]
      if (!r) return form({ action: look, submit: 'Look into it', cancel: close, ready: () => !!from.value.trim(), run: () => look.run() }, input({ label: 'Where the pack file is', value: from, focus: true, placeholder: 'https://... or /home/you/my.pack.yaml', error: errorOf(look, 'source'), help: 'An https address, or the whole path of a file on the server\'s computer. Everything it names is fetched and scanned first.' }))
      return h('section.gate.brackets', { 'aria-label': `${r.name} waits for your word` }, h('h3', r.name), h('p.help', r.description), facts([['Version', r.version || 'not given'], ['By', r.author || 'not given'], ['From', r.source]]),
        label('Extensions'), r.parts.length ? r.parts.map((p) => h('details.packpart', { open: asked(p) || !!p.problem }, h('summary', st(p.problem ? 'fail' : p.installed ? 'ok' : asked(p) ? 'need' : 'on', p.title || p.shown), ' ', h('span.muted', brief(p.ref))),
          p.problem ? note('need', p.problem) : p.installed ? h('p.help', 'It is here already, at this very version.') : null, p.review ? reviewed(p.review) : null, p.review?.missing.length ? needFields(p.review.missing, /** @type {any} */ (values.get(p.name))) : null,
          asked(p) && !p.problem ? h('div.row.apart.switchline', h('span', h('b', `Install ${p.title || p.name} with the pack`), p.asks.map((a) => h('p.help', a))), toggle({ label: `Install ${p.title || p.name} with the pack`, bare: true, on: () => agreed.value.includes(p.name), run: (on) => { agreed.value = on ? [...agreed.peek(), p.name] : agreed.peek().filter((x) => x !== p.name) } })) : null)) : h('p.help', 'None.'),
        r.settings.length ? [label('Settings'), h('div.switches', r.settings.map((s) => h('div.switchline', h('b', s.title || s.key), h('p.help', s.problem || (s.kept ? `Stays ${s.from}, which you set` : `${s.from || 'not set'} becomes ${s.to}`)))))] : null,
        r.skills.length ? [label('Skills'), h('div.switches', r.skills.map((s) => h('div.switchline', h('div.row', st(s.problem ? 'fail' : s.installed ? 'ok' : 'on', s.name || s.id), h('span.muted', `${s.source}, ${s.trust}`)), h('p.help', s.problem || (s.installed ? 'It is here already.' : '')))))] : null,
        outcome(install), terminalWay(() => [install.outcome.value?.error]), h('p.help', () => (r.parts.some((p) => asked(p) && !agreed.value.includes(p.name)) ? 'What you did not switch on is left out.' : '')),
        h('div.row.acts', button({ title: 'Install the pack', run: () => { install.run() } }, { kind: 'go', action: install, focus: true }), button({ title: 'Do not install', run: close }, { disabled: () => install.pending.value })))
    })
  }, { wide: true, onclose: () => { if (token) drop.run(token, at.name) } })
}

/** @param {Pack} p @param {() => void} changed */
function removePack(p, changed) {
  const take = signal(false), steps = signal(/** @type {PackStep[] | null} */ (null))
  dialog(`Remove the pack ${p.name}?`, (close) => {
    const remove = act('Remove the pack', () => ExtensionService.RemovePack({ name: p.name, take: take.peek() }), (a) => { steps.value = a.steps; changed(); return wentWith(a.steps, 'The pack is removed.', 'The pack is removed. What it brought stays.') })
    const only = [...p.only, ...p.onlySkills]
    return h('div.confirm', h('p.prose', 'icebath forgets that these things belong together. The settings it set stay as they are.'),
      only.length ? h('div.row.apart.switchline', h('span', h('b', 'Uninstall what only this pack brought'), h('p.help', only.join(', '))), toggle({ label: 'Uninstall what only this pack brought', bare: true, on: () => take.value, run: (on) => { take.value = on } })) : null,
      outcome(remove), terminalWay(() => [remove.outcome.value?.error]), () => (steps.value?.length ? stepList(steps.value) : null),
      h('div.row.acts', when(() => !steps.value, () => button({ title: 'Remove it', run: () => { remove.run() } }, { kind: 'no', action: remove })), button({ title: 'Close', run: close }, { focus: true })))
  })
}

function makePack() {
  const name = signal(''), on = signal(true), path = signal(''), left = signal(/** @type {string[]} */ ([]))
  dialog('Make a pack', (close) => {
    const make = act('Make the pack', () => ExtensionService.ExportPack({ name: name.peek().trim(), on: on.peek(), path: path.peek().trim() }), (a) => {
      left.value = a.left
      if (!path.peek().trim()) saveFile(`${name.peek().trim() || 'my-icebath-pack'}.yaml`, [a.text], 'text/yaml')
      const where = a.path ? `It is written to ${a.path}.` : 'Your browser saved it.'
      return a.left.length ? partly(`${where} ${a.left.length} ${a.left.length === 1 ? 'thing is' : 'things are'} not in it.`) : did(where)
    })
    return h('div.confirm', form({ action: make, submit: 'Make it', cancel: close, run: () => make.run() }, h('p.prose', 'It names the extensions of this profile at the version they have, the settings you changed and the skills from the hub. Keys and passwords are never in it.'),
      input({ label: 'Name', value: name, focus: true, placeholder: 'my-icebath-pack' }), h('div.row.apart.switchline', h('span', 'Only extensions that are on'), toggle({ label: 'Only extensions that are on', bare: true, on: () => on.value, run: (v) => { on.value = v } })),
      input({ label: 'Write it to a file on the server\'s computer', value: path, placeholder: '/home/you/my.pack.yaml', help: 'Leave it empty, and this browser saves it.', error: errorOf(make, 'path') })),
    terminalWay(() => [make.outcome.value?.error]), () => (left.value.length ? [label('Not in it'), h('ul.grants', left.value.map((l) => h('li', l)))] : null))
  })
}

const verdicts = /** @type {Record<string, [import('../../ui/parts.js').Mark, string]>} */ ({ [Verdict.VALID]: ['ok', 'It can be installed'], [Verdict.WARNED]: ['warn', 'It can be installed, and has warnings'], [Verdict.REFUSED]: ['fail', 'An install would be refused'] })
const levels = /** @type {Record<string, [import('../../ui/parts.js').Mark, string]>} */ ({ [FindingLevel.NOTED]: ['on', 'note'], [FindingLevel.WARNED]: ['warn', 'warning'], [FindingLevel.REFUSED]: ['fail', 'refused'] })

/** Checks a folder or a pack file on the server's computer, for whoever writes one. */
function check() {
  const path = signal(''), found = signal(/** @type {import('../../gen/extensions.js').ValidateResponse | null} */ (null))
  dialog('Check a folder or a pack file', (close) => {
    const run = act('Check it', () => ExtensionService.Validate({ path: path.peek().trim() }), (a) => { found.value = a; return did() })
    return h('div.confirm', form({ action: run, submit: 'Check it', cancel: close, ready: () => !!path.value.trim(), run: () => run.run() }, input({ label: 'Folder of an extension, or a pack file, on the server\'s computer', value: path, focus: true, placeholder: '/home/you/code/my-extension', help: 'It is held against the rules of an install and started once to see what it registers. This profile stays as it is.' })),
      () => { const r = found.value; return r ? h('div.stack', h('div.row', st(verdicts[r.verdict]?.[0] ?? 'off', verdicts[r.verdict]?.[1] ?? 'No verdict'), h('b', r.title || r.name)), h('p.help', r.path),
        r.findings.length ? h('div.switches', r.findings.map((f) => h('div.switchline', h('div.row', st(levels[f.level]?.[0] ?? 'on', levels[f.level]?.[1] ?? ''), h('code', f.line ? `${f.file}:${f.line}` : f.file)), h('p.help.pre', f.text)))) : null,
        r.registered.length ? [label('What it registers'), kv(r.registered.map((g) => /** @type {[string, any]} */ ([g.noun, g.names.join(', ')])))] : null, r.pack ? null : [label('What it may do'), grantList(r.allows)]) : null })
  }, { wide: true })
}
