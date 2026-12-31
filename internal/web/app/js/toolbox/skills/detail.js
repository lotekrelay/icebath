// One skill: how it stands and why, what the agent reads, where it is on, what changed it, and everything that can be done to it.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, signal } from '../../core/signal.js'
import { PackageService } from '../../gen/packages.js'
import { CuratorService } from '../../gen/plugins_curator.js'
import { SkillsService } from '../../gen/plugins_skills.js'
import { act, task } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did, failed, note as said, partly } from '../../link/outcome.js'
import { tabs, toggle } from '../../ui/fields.js'
import { ago, moment } from '../../ui/format.js'
import { commandButtons, table } from '../../ui/list.js'
import { dialog, menu } from '../../ui/overlay.js'
import { button, empty, facts, iconButton, kv, label, note, outcome, show, st, tag } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { tied } from '../tied.js'
import { publishSkill } from './publish.js'
import { HERE, inTurn, lined, lines, markOf, patch, skillText, some, sourceOf, troubles } from './shared.js'

/** @typedef {import('../../gen/plugins_skills.js').Skill} Skill */
/** @typedef {import('../../gen/plugins_curator.js').Skill} Tended */
/** @typedef {import('../../core/keys.js').Command} Command */
/** @typedef {ReturnType<typeof skillActions>} Actions */

/** Everything that changes skills. @param {() => void} again Runs after each change. */
export function skillActions(again) {
  const told = (/** @type {{ message: string }} */ a) => { again(); return did(a.message) }
  return {
    turn: act('Turn skills on or off', (/** @type {string[]} */ names, /** @type {boolean} */ enabled, /** @type {string} */ surface = '') => SkillsService.Toggle({ names, enabled, surface }), (a) => { again(); return a.changed.length ? did(a.said) : said(a.said) }),
    pin: act('Pin the skill', (/** @type {string} */ name, /** @type {boolean} */ pinned) => CuratorService.Pin({ name, pinned }), told),
    lock: act('Lock the skill', (/** @type {string} */ name, /** @type {boolean} */ locked) => CuratorService.Lock({ name, locked }), told),
    adopt: act('Hand the skill to the agent', (/** @type {string} */ name) => CuratorService.Adopt({ name }), told),
    archive: act('Archive the skill', (/** @type {string} */ name) => CuratorService.Archive({ name }), told, { confirm: (name) => ({ title: `Archive ${name}?`, text: 'It moves to the archive, and the agent no longer loads it. You can restore it from Upkeep.', yes: 'Archive' }) }),
    restore: act('Restore the skill', (/** @type {string} */ name) => CuratorService.Restore({ name }), told),
    uninstall: act('Uninstall the skill', (/** @type {string} */ name) => SkillsService.Uninstall({ name }), (a) => { again(); return a.ok ? did(a.message) : failed(a.message) }, { confirm: (name) => ({ title: `Uninstall ${name}?`, text: 'Its folder is removed from this profile, with every change made to it here. You can install it from the hub again.', yes: 'Uninstall', danger: true }) }),
    check: act('Look for an update', (/** @type {string} */ name) => SkillsService.Check({ name }), (a) => { const c = a.skills[0]; return !c ? said('It was not installed from the hub, so there is nothing to compare it with.') : standingOf(c.status) }),
    update: lined('Update the skill', (/** @type {string} */ name, /** @type {boolean} */ force) => SkillsService.Update({ name, force }), (m, all) => { again(); return m.ok ? did(all.filter((l) => l.text.trim()).at(-1)?.text.trim() || 'It is up to date.') : failed(troubles(all) || 'It was not updated. The lines say why.') }, {
      confirm: (name, force) => (force ? { title: `Overwrite your changes to ${name}?`, text: 'The version from its registry takes the place of the one here, with every change you made to it.', yes: 'Overwrite', danger: true } : null) }),
    audit: lined('Scan the skill again', (/** @type {string} */ name, /** @type {boolean} */ deep) => SkillsService.Audit({ name, deep }), (m, all) => (m.ok ? did('The scan ended. The lines hold what it found.') : failed(troubles(all) || 'The scan did not run.'))),
    reset: act('Reset the skill', (/** @type {string} */ name, /** @type {boolean} */ restore) => SkillsService.Reset({ name, restore }), (a) => { again(); return a.synced?.problems.length ? partly(a.message, { detail: a.synced.problems }) : did(a.message) }, {
      confirm: (name, restore) => (restore ? { title: `Put the shipped copy of ${name} back?`, text: 'It overwrites the copy in this profile, and your changes to it are lost.', yes: 'Put it back', danger: true } : null) }),
  }
}

/** The outcomes of what was done to a skill, each on the skill it was for. @param {Actions} do_ */
export const outcomesOf = (do_) => tied([[do_.turn, (names) => names.join(' ')], ...[do_.pin, do_.lock, do_.adopt, do_.check, do_.reset, do_.uninstall, do_.archive, do_.update, do_.audit].map((a) => /** @type {[typeof a, (name: string) => string]} */ ([a, (name) => name]))])

/** What an update check says about one skill. @param {string} status */
export function standingOf(status) {
  switch (status) {
    case 'up_to_date': return did('It is up to date.')
    case 'update_available': return said('An update is there.')
    case 'unavailable': return partly('Its registry could not be asked, or no longer has it.')
    case 'orphaned': return partly('Its folder is gone, although it is recorded as installed.')
    case 'invalid_install': return partly('It is recorded under a path that is not a skill of this profile.')
  }
  return said(status)
}

/**
 * What can be done to a skill, the ones a person looks for first in front. Enter in the list runs the first.
 * @param {Skill} s @param {Tended | undefined} c What the curator knows of it. @param {Actions} do_ @param {{ read: () => void, compare: () => void }} go
 * @returns {Command[]}
 */
export const commandsOf = (s, c, do_, go) => [
  { title: 'Read it', key: 'r', run: go.read },
  { title: s.enabled ? 'Turn it off' : 'Turn it on', key: 'o', when: () => !s.essential, run: () => { inTurn(do_.turn, [s.name], !s.enabled, '') } },
  { title: s.pinned ? 'Unpin' : 'Pin', key: 'p', when: () => !!c?.eligible, run: () => { inTurn(do_.pin, s.name, !s.pinned) } },
  { title: s.locked ? 'Unlock' : 'Lock', key: 'l', when: () => !!c, run: () => { inTurn(do_.lock, s.name, !s.locked) } },
  { title: 'Look for an update', key: 'u', when: () => s.source === 'hub', run: () => { do_.check.run(s.name) } },
  { title: 'Compare with the shipped copy', key: 'd', when: () => s.modified, run: go.compare },
]

/** @param {Skill} s @param {Tended | undefined} c @param {Actions} do_ @returns {Command[]} */
const more = (s, c, do_) => [
  { title: 'Update it', when: () => s.source === 'hub', run: () => { do_.update.run(s.name, false) } },
  { title: 'Update it over my changes', danger: true, when: () => s.source === 'hub', run: () => { do_.update.run(s.name, true) } },
  { title: 'Scan it again', when: () => s.source === 'hub', run: () => { do_.audit.run(s.name, false) } },
  { title: 'Scan it again, with its Python code', when: () => s.source === 'hub', run: () => { do_.audit.run(s.name, true) } },
  { title: 'Follow the shipped copy again', when: () => s.modified, run: () => { do_.reset.run(s.name, false) } },
  { title: 'Put the shipped copy back', danger: true, when: () => s.source === 'builtin', run: () => { do_.reset.run(s.name, true) } },
  { title: 'Let the curator look after it', when: () => !!c?.eligible && !c.tended, run: () => { do_.adopt.run(s.name) } },
  { title: 'Publish it', when: () => s.source === 'local' || s.source === 'create_dir', run: () => publishSkill(s) },
  { title: 'Archive it', when: () => !!c?.eligible && c.state !== 'archived' && !c.needed, run: () => { do_.archive.run(s.name) } },
  { title: 'Uninstall it', danger: true, when: () => s.source === 'hub', run: () => { do_.uninstall.run(s.name) } },
]

/**
 * @param {{ item: () => Skill, tended: (name: string) => Tended | undefined, scope: () => { directory?: string }, surfaces: () => { name: string, title: string }[], do_: Actions, went: ReturnType<typeof tied>, visit: import('../../shell/registry.js').Visit,
 *   commands: (s: Skill) => Command[], changed: () => void }} o
 */
export function skillDetail({ item: s, tended, scope, surfaces, do_, went, visit, commands, changed }) {
  const name = s().name, part = visit.param('part', 'read')
  // It is read again when the list brings the skill anew. A skill that left the list keeps its last value here, so nothing asks for it any more.
  const listed = computed(() => s())
  const whole = load(() => { listed.value; return SkillsService.Show({ name, surface: HERE, scope: scope() }) }, { name: 'The skill' })
  const c = () => tended(name)
  return [
    h('div.dh', h('div.row', h('h2', () => s().name), st(() => markOf(s()), () => s().shown), () => (s().pinned ? tag('pinned') : null), () => (s().locked ? tag('locked') : null), () => (s().modified ? tag('changed by you', { ice: true }) : null), h('span.grow'),
      when(() => !s().essential, () => toggle({ label: `Turn ${name} on`, bare: true, on: () => s().enabled, run: (on) => { do_.turn.run([name], on) }, disabled: () => do_.turn.pending.value }))),
    h('p.help', () => s().description)),
    facts([['Command', () => (s().command ? `/${s().command}` : h('span.muted', 'none'))], ['Origin', () => sourceOf(s().source)], ['Trust', () => (s().source === 'hub' ? s().trust : null)], ['Listed under', () => s().categoryTitle],
      ['Used', () => (s().useCount ? some(s().useCount, 'time') : 'never')], ['Last touched', () => (s().lastActivity ? ago(s().lastActivity) : 'never')]].filter(([k]) => k !== 'Trust' || s().source === 'hub').map(([k, v]) => /** @type {[string, any]} */ ([k, v]))),
    h('div.row.acts.inset', commandButtons(() => commands(s())), iconButton('more', `More for ${name}`, (e) => menu(/** @type {Element} */ (e.currentTarget), () => more(s(), c(), do_)), { 'aria-haspopup': 'menu' })),
    () => (s().commandNote ? h('div.inset', note('warn', s().commandNote)) : null),
    h('div.inset', when(() => went.is(do_.update, name), () => lines(do_.update, 'The update')), when(() => went.is(do_.audit, name), () => lines(do_.audit, 'The scan')), went.shown(name),
      terminalWay(() => Object.values(do_).filter((a) => a !== do_.restore && went.is(/** @type {any} */ (a), name)).map((a) => a.outcome.value?.error))),
    tabs({ label: 'Parts of the skill', value: part, options: () => [
      { value: 'read', title: 'What the agent reads', view: () => show(whole, (now) => reading(now), { what: 'The skill' }) },
      { value: 'needs', title: 'What it needs', view: () => show(whole, (now) => needs(now, () => { whole.reload(); changed() }), { what: 'The skill' }) },
      { value: 'where', title: 'Where it is on', view: () => where(s, surfaces, do_) },
      { value: 'changes', title: 'Changes', view: () => changesOf(name, changed) },
    ] }),
  ]
}

/** @param {() => import('../../gen/plugins_skills.js').ShowResponse} now */
const reading = (now) => h('div.pad.reading', { 'data-read': '', tabindex: -1 },
  () => (now().findings.length ? h('div.stack.findings-of', now().findings.map((f) => h('p.help', st(f.severity === 'error' ? 'fail' : 'warn', f.severity), ' ', h('span', f.message), ' ', h('code', f.rule)))) : null),
  choose(() => now().content, (text) => (text.trim() ? skillText(text) : empty('It says nothing', 'Its SKILL.md is empty, so the agent learns nothing from it.'))),
  () => (now().files.length ? [label('Files beside it'), h('ul.filelist', now().files.map((f) => h('li', h('code', f))))] : null),
  kv(() => [['Folder', now().dir || now().skill?.path], ['Tags', now().tags.join(', ')], ['Related skills', now().related.join(', ')]]))

/** What a skill asks for before it works, and the schedule it offers. @param {() => import('../../gen/plugins_skills.js').ShowResponse} now @param {() => void} again */
function needs(now, again) {
  const install = task('Install the Python packages', (/** @type {string} */ name) => PackageService.Install({ names: [name] }), {
    background: true, progress: (/** @type {string | undefined} */ was, m) => m.progress?.text || m.line?.text || was,
    outcome: (m) => { if (!m.done) return null; again(); return m.done.ok ? did('The packages are installed.') : failed(m.done.error || m.done.failed.map((x) => `${x.name}: ${x.detail}`).join('\n')) } })
  const ready = () => now().readiness
  return h('div.pad.stack',
    h('div.row', st(() => (ready() === 'available' ? 'ok' : ready() === 'setup_needed' ? 'warn' : ready() === 'unsupported' ? 'fail' : 'off'), () => (ready() === 'available' ? 'It has everything it needs' : ready() === 'setup_needed' ? 'It needs something first' : ready() === 'unsupported' ? 'It does not work on this computer' : ready()))),
    () => (now().setupNote ? note('warn', h('span.pre', now().setupNote)) : null),
    () => { const sets = now().skill?.pythonSets ?? []; return sets.length ? [label('Python packages'), h('div.switches', sets.map((p) => h('div.row.apart.switchline', h('b', p.title || p.name),
      p.unsupported ? h('span.help', p.unsupported) : p.installed ? st('ok', 'installed') : button({ title: 'Install', run: () => { install.run(p.name) } }, { small: true, action: install }))))] : null },
    when(() => install.pending.value, () => h('p.help', { role: 'status' }, () => install.progress.value ?? 'Starting')), outcome(install),
    () => (now().blueprintError ? note('warn', now().blueprintError) : null),
    () => { const b = now().blueprint; return b ? [label('The schedule it offers'), kv([['When', b.schedule], ['Sends the result to', b.deliver], ['Asks the agent', b.noAgent ? 'nothing: it runs its script alone' : b.prompt || 'what the skill says'], ['Model', [b.provider, b.model].filter(Boolean).join(' / ')], ['Tools', b.toolsets.join(', ')]])] : null })
}

/** Where the skill is on: everywhere, or not in one app. @param {() => Skill} s @param {() => { name: string, title: string }[]} surfaces @param {Actions} do_ */
const where = (s, surfaces, do_) => h('div.pad.stack', h('p.help', () => (s().essential ? 'The agent cannot work without this skill, so it is on in every app.' : s().enabled ? 'A skill that is on can still be off in one app.' : 'It is off everywhere. Turn it on, and each app follows its own switch again.')),
  h('div.switches', each(surfaces, (x) => x.name, (x) => h('div.row.apart.switchline', h('b', () => x.value.title), toggle({
    label: `${s().name} in ${x.value.title}`, bare: true, on: () => s().essential || (s().enabled && !s().disabledOn.includes(x.value.name)), disabled: () => s().essential || !s().enabled || do_.turn.pending.value,
    run: (on) => { do_.turn.run([s().name], on, x.peek().name) } })))))

/** Every recorded change to a skill, each of which can be taken back. @param {string} name @param {() => void} changed */
export function changesOf(name, changed) {
  const list = load(() => CuratorService.Changes({ skill: name }), { topics: ['skills'], name: 'The changes' })
  const revert = act('Take the change back', (/** @type {string} */ id) => CuratorService.Revert({ id }), (a) => { list.reload(); changed(); return did(a.message) }, { confirm: () => ({ title: 'Take this change back?', text: 'The files go back to how they were before it. That is recorded as a change of its own, so you can take it back too.', yes: 'Take it back' }) })
  return [h('div.inset', outcome(revert), terminalWay(() => [revert.outcome.value?.error])), show(list, (now) => table({
    label: 'Changes', items: () => now().changes, key: (c) => c.id,
    commands: (c) => [{ title: 'Take the change back', key: 'z', run: () => { revert.run(c.id) } }],
    columns: [
      { title: 'When', width: '170px', cell: (c) => () => h('span', { title: moment(c().when) }, ago(c().when)) },
      ...(name ? [] : [{ title: 'Skill', class: 'name', cell: (/** @type {() => import('../../gen/plugins_curator.js').Change} */ c) => () => c().skill }]),
      { title: 'What', cell: (c) => () => (c().into ? `${c().action} into ${c().into}` : c().action) },
      { title: 'By', width: '100px', cell: (c) => () => c().actor },
      { title: 'Files', right: true, wide: true, width: '120px', cell: (c) => () => (c().before === c().after ? c().after : `${c().before} to ${c().after}`) },
      { title: '', right: true, width: '120px', cell: (c) => button({ title: 'Take back', run: () => { revert.run(c().id) } }, { small: true, kind: 'ghost', disabled: () => revert.pending.value }) },
    ],
    empty: () => empty('No change is recorded', name ? 'What the agent, the curator or you change about it from now on shows here, and can be taken back.' : 'What the agent, the curator or you change about the skills shows here, and can be taken back.'),
  }), { what: 'The changes' })]
}

/** Shows what differs from the copy icebath ships. @param {string} name @param {Actions} do_ */
export function compare(name, do_) {
  dialog(`${name} beside the shipped copy`, (close) => {
    const found = load(() => SkillsService.Diff({ name }), { name: 'The differences' })
    return h('div.confirm', show(found, (now) => (now().files.length ? now().files.map((f) => fileDiff(f.path, f.status, f.diff)) : empty('Nothing differs', 'Your copy is the shipped one.')), { what: 'The differences' }),
      h('div.row.acts', button({ title: 'Put the shipped copy back', run: async () => { if ((await do_.reset.run(name, true)).tone === 'good') close() } }, { kind: 'no', action: do_.reset }), button({ title: 'Keep mine', run: close }, { focus: true })))
  }, { wide: true })
}

/** One file of a difference, opened by its name. @param {string} path @param {string} kind @param {string} text */
export function fileDiff(path, kind, text) {
  const open = signal(true)
  const body = computed(() => (open.value ? (text ? patch(text, { label: `Changes to ${path}` }) : h('p.help', kind === 'binary' ? 'It is not text, so its change cannot be shown.' : `The file was ${kind}.`)) : null))
  return h('details.filediff', { open: true, ontoggle: (/** @type {any} */ e) => { open.value = e.target.open } }, h('summary', h('b', path), ' ', h('span.muted', kind)), () => body.value)
}
