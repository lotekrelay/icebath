// Where skills come from: updates of the ones from the hub, repositories to install from, project folders that are trusted, the skills icebath
// ships, and taking everything to another computer.

import { each, h, when } from '../../core/dom.js'
import { signal } from '../../core/signal.js'
import { SkillsService } from '../../gen/plugins_skills.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed, note as said, partly } from '../../link/outcome.js'
import { saveFile } from '../../ui/download.js'
import { area, errorOf, file, form, input, toggle } from '../../ui/fields.js'
import { table } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, label, note, outcome, show, st } from '../../ui/parts.js'
import { terminalWay } from '../parts.js'
import { staged } from './install.js'
import { HERE, known, lined, lines, some, troubles } from './shared.js'

/** @typedef {import('../../gen/plugins_skills.js').Synced} Synced */
/** @typedef {import('../../gen/plugins_skills.js').Pending} Pending */

/** What bringing the shipped skills up to date did, a line for each part. @param {Synced | null} s */
const synced = (s) => (s ? /** @type {[string, string[]][]} */ ([['Added', s.copied], ['Updated', s.updated], ['Moved', s.relocated], ['Kept as you changed them', s.modified], ['No longer shipped', s.cleaned], ['Left out by the curator', s.suppressed], ['Taken from another folder', s.deferred], ['Recorded as installed', s.backfilled]]).filter(([, all]) => all.length).map(([what, all]) => `${what}: ${all.join(', ')}`) : [])

/** @param {import('../../shell/registry.js').Visit} visit */
export function sources(visit) {
  const all = known()
  const again = () => all.reload()
  return h('div.scroll', h('div.pad.stack.wide-stack', show(all, (now) => [
    label('From the hub'), updates(visit, again), label('Repositories to install from'), taps(),
    label('Skills of projects'), projects(now, again), label('Skills icebath ships'), shipped(now, again, visit), label('To another computer and back'), carry(again), label('Folders'), reload(now, again),
  ], { what: 'The skills' })))
}

const marks = /** @type {Record<string, [import('../../ui/parts.js').Mark, string]>} */ ({ up_to_date: ['ok', 'up to date'], update_available: ['on', 'update there'], unavailable: ['warn', 'registry did not answer'], orphaned: ['fail', 'its folder is gone'], invalid_install: ['fail', 'recorded wrongly'] })

/** @param {import('../../shell/registry.js').Visit} visit @param {() => void} again */
function updates(visit, again) {
  const asked = signal(false)
  const checks = load(() => (asked.value ? SkillsService.Check({}) : null), { name: 'The updates' })
  const done = (/** @type {{ ok: boolean }} */ m, /** @type {readonly import('./shared.js').Line[]} */ all) => { again(); if (asked.peek()) checks.reload(); return m.ok ? did('The updates are done.') : failed(troubles(all) || 'Not every skill was updated. The lines say which.') }
  const update = lined('Update the skills', (/** @type {string} */ name) => SkillsService.Update({ name }), done)
  const audit = lined('Scan every skill again', (/** @type {boolean} */ deep) => SkillsService.Audit({ deep }), (m, all) => (m.ok ? did('The scan ended. The lines hold what it found.') : failed(troubles(all) || 'The scan did not run.')))
  return [h('div.row.acts', button({ title: 'Look for updates', key: 'u', run: () => { if (asked.peek()) checks.reload(); else asked.value = true } }), button({ title: 'Update everything', run: () => { update.run('') } }, { action: update }),
    button({ title: 'Scan everything again', run: () => { audit.run(false) } }, { action: audit }), button({ title: 'Scan with the Python code', run: () => { audit.run(true) } }, { kind: 'ghost', disabled: () => audit.pending.value })),
  lines(update, 'The updates'), outcome(update), lines(audit, 'The scan'), outcome(audit), terminalWay(() => [update.outcome.value?.error]),
  show(checks, (c) => table({
    label: 'Updates', items: () => c().skills, key: (s) => s.name, open: (s) => visit.go(s.name),
    columns: [{ title: 'Skill', class: 'name', cell: (s) => () => s().name }, { title: 'State', cell: (s) => st(() => marks[s().status]?.[0] ?? 'off', () => marks[s().status]?.[1] ?? s().status) }, { title: 'From', wide: true, cell: (s) => () => s().identifier },
      { title: '', right: true, width: '100px', cell: (s) => () => (s().status === 'update_available' ? button({ title: 'Update', run: () => { update.run(s().name) } }, { small: true, kind: 'ghost', disabled: () => update.pending.value }) : null) }],
    empty: () => empty('Nothing from the hub is installed', 'Skills you install from a registry show here with their updates.', h('a.btn', { href: visit.link('', { tab: 'hub' }) }, 'Look in the hub')) }), { what: 'The updates' })]
}

function taps() {
  const list = load(() => SkillsService.Taps({}), { topics: ['skills'], name: 'The repositories' })
  const repo = signal(''), path = signal('')
  const add = act('Add the repository', () => SkillsService.Tap({ repo: repo.peek().trim(), path: path.peek().trim() }), (a) => { list.reload(); if (!a.changed) return said('It was there already.'); repo.value = ''; path.value = ''; return did('It is added. The hub lists its skills with the others.') })
  const remove = act('Remove the repository', (/** @type {string} */ name) => SkillsService.Tap({ repo: name, remove: true }), (a) => { list.reload(); return a.changed ? did(`Removed. Skills installed from it stay.`) : said('It was gone already.') })
  return [h('p.help', 'The hub shows the skills of a GitHub repository you add here beside those of the registries.'),
    show(list, (now) => h('div.switches', each(() => now().taps, (t) => t.repo, (t) => h('div.row.apart.switchline', h('span', h('b', () => t.value.repo), ' ', h('span.muted', () => t.value.path)), button({ title: 'Remove', run: () => { remove.run(t.peek().repo) } }, { small: true, kind: 'ghost', disabled: () => remove.pending.value, label: 'Remove' })), () => h('p.help', 'None yet.'))), { what: 'The repositories' }),
    outcome(remove), form({ action: add, submit: 'Add it', ready: () => /^[^/\s]+\/[^/\s]+$/.test(repo.value.trim()), run: () => add.run() },
      h('div.row.bottom', input({ label: 'Repository', value: repo, placeholder: 'owner/name', error: errorOf(add, 'repo') }), input({ label: 'Folder with the skills', value: path, placeholder: 'skills/' })))]
}

/** @param {() => import('../../gen/plugins_skills.js').ListResponse} now @param {() => void} again */
function projects(now, again) {
  const folder = signal(''), asked = signal('')
  const found = load(() => (asked.value ? SkillsService.List({ surface: HERE, scope: { directory: asked.value } }) : null), { name: 'The project' })
  const trust = act('Trust the folder', (/** @type {string} */ path, /** @type {boolean} */ untrust) => SkillsService.Trust({ path, untrust }), (a) => {
    again(); found.reload()
    const detail = a.lines.map((l) => l.text).filter((t) => t.trim() && t.trim() !== a.said)
    return !a.ok ? failed(a.said, { detail }) : a.changed ? did(a.said, { detail }) : said(a.said, { detail })
  })
  return [h('p.help', 'A project can bring skills of its own. The agent loads them in that folder once you trust it, and only then, because a skill tells the agent what to do.'),
    h('div.switches', each(() => now().trusted, (d) => d, (d) => h('div.row.apart.switchline', h('code', () => d.value), button({ title: `Stop trusting ${d.peek()}`, run: () => { trust.run(d.peek(), true) } }, { small: true, kind: 'ghost', label: 'Stop trusting', disabled: () => trust.pending.value })), () => h('p.help', 'No folder is trusted.'))),
    h('form.row.bottom', { novalidate: true, onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); asked.value = folder.peek().trim(); found.reload() } }, input({ label: 'Folder of a project on the server\'s computer', value: folder, placeholder: '/home/you/code/project' }), button({ title: 'Look at it', run: () => {} }, { type: 'submit', disabled: () => !folder.value.trim() })),
    show(found, (f) => h('div.row.apart', () => (!f().project ? h('p.help', 'No project with skills of its own is in that folder.') : h('span', h('code', f().project), ' ', h('span.help', `holds ${some(f().projectSkills, 'skill')}`))),
      () => (f().project ? button({ title: f().projectTrusted ? 'Stop trusting it' : 'Trust it', run: () => { trust.run(f().project, f().projectTrusted) } }, { action: trust, kind: f().projectTrusted ? '' : 'go' }) : null)), { what: 'The project' }),
    outcome(trust), terminalWay(() => [trust.outcome.value?.error])]
}

/** @param {() => import('../../gen/plugins_skills.js').ListResponse} now @param {() => void} again @param {import('../../shell/registry.js').Visit} visit */
function shipped(now, again, visit) {
  const changed = load(() => SkillsService.Modified({}), { topics: ['skills'], name: 'The changed skills' })
  const opt = act('Take the shipped skills or not', (/** @type {boolean} */ out, /** @type {boolean} */ remove) => SkillsService.OptOut({ out, remove, sync: !out }), (a) => {
    again()
    const detail = [a.removed.length ? `Removed: ${a.removed.join(', ')}` : '', ...a.kept.map((k) => `Kept ${k.name}: ${k.reason}`), ...synced(a.synced)]
    return a.synced?.problems.length ? partly(a.message, { detail: [...detail, ...a.synced.problems] }) : did(a.message, { detail })
  })
  const dry = act('Look what would go', () => SkillsService.OptOut({ out: true, remove: true, dry: true }), (a) => { if (stayed()) would.value = { removed: a.removed, kept: a.kept }; return did() })
  const would = signal(/** @type {{ removed: string[], kept: { name: string, reason: string }[] } | null} */ (null))
  const leave = async () => {
    would.value = null
    if ((await dry.run()).tone === 'bad' || !would.value) return
    dialog('No longer take the shipped skills', (close) => h('div.confirm', h('p.prose', 'New versions of icebath add and update no skill in this profile then, apart from the ones it cannot work without.'),
      () => (would.value?.removed.length ? [h('p.help', `These ${would.value.removed.length} are as they were shipped and can go now too:`), h('p.namelist', would.value.removed.join(', '))] : h('p.help', 'None of them would be removed.')),
      () => would.value?.kept.map((k) => h('p.help', `${k.name} stays: ${k.reason}`)),
      h('div.row.acts', button({ title: 'Keep them, take no new ones', run: () => { close(); opt.run(true, false) } }, { focus: true }), when(() => would.value?.removed.length, () => button({ title: 'Remove them too', run: () => { close(); opt.run(true, true) } }, { kind: 'no' })), button({ title: 'Cancel', run: close }, { kind: 'ghost' }))), { wide: true })
  }
  const repair = act('Repair the optional skills', (/** @type {boolean} */ restore) => SkillsService.Repair({ restore }), (a) => {
    again()
    const detail = [a.restored.length ? `Put back: ${a.restored.join(', ')}` : '', a.backfilled.length ? `Recorded: ${a.backfilled.join(', ')}` : '', a.backedUp.length ? `Moved aside to ${a.backupDir}: ${a.backedUp.join(', ')}` : '']
    return detail.some(Boolean) ? did('The optional skills are in order.', { detail }) : said('There was nothing to repair.')
  }, { confirm: (restore) => (restore ? { title: 'Put the official copies back?', text: 'Every official optional skill here is replaced by its official copy. A copy that differs is moved aside first, not deleted.', yes: 'Put them back', danger: true } : null) })
  return [h('div.row.apart.switchline', h('span', h('b', 'Take the skills icebath ships'), h('p.help', () => (now().optedOut ? 'This profile takes none, apart from the ones the agent cannot work without.' : 'They are added and updated with icebath. One you changed is left alone.'))),
    toggle({ label: 'Take the skills icebath ships', bare: true, on: () => !now().optedOut, run: (on) => { if (on) opt.run(false, false); else leave() }, disabled: () => opt.pending.value || dry.pending.value })), outcome(opt), outcome(dry),
  show(changed, (c) => h('p.help', () => (c().names.length ? ['You changed: ', c().names.map((n, i) => [i ? ', ' : '', h('a', { href: visit.link(n, {}) }, n)])] : 'You changed none of them.')), { what: 'The changed skills' }),
  h('div.row.acts', button({ title: 'Record optional skills put here by hand', run: () => { repair.run(false) } }, { action: repair }), button({ title: 'Put the official copies back', run: () => { repair.run(true) } }, { kind: 'no', disabled: () => repair.pending.value })), outcome(repair), terminalWay(() => [repair.outcome.value?.error])]
}

/** Taking the installed skills to another computer. @param {() => void} again */
function carry(again) {
  const save = act('Save the list', () => SkillsService.Export({}), (a) => { saveFile('icebath-skills.json', [a.snapshot], 'application/json'); return did(`${some(a.skills, 'skill')} and ${some(a.taps, 'repository', 'repositories')} are in the file.`) })
  const open = () => dialog('Install what a file lists', (close) => {
    const picked = signal(/** @type {File | null} */ (null)), text = signal(''), wait = signal(true), force = signal(false)
    const waiting = signal(/** @type {Pending[]} */ ([]))
    const run = lined('Install what the file lists', (/** @type {string} */ snapshot) => SkillsService.Import({ snapshot, yes: !wait.peek(), force: force.peek() }), (m, all) => {
      again()
      waiting.value = m.pending
      const detail = [m.taps ? `Repositories added: ${m.taps}` : '', m.failed.length ? `Not installed: ${m.failed.join(', ')}` : '']
      const words = m.pending.length ? `${some(m.installed, 'skill')} installed, and ${m.pending.length} ${m.pending.length === 1 ? 'waits' : 'wait'} for your word below.` : `${some(m.installed, 'skill')} installed.`
      return m.ok ? did(words, { detail }) : m.installed || m.pending.length ? partly(words, { detail }) : failed(troubles(all) || words, { detail })
    }, { confirm: () => (force.peek() ? { title: 'Install skills the scan advises against?', text: 'Skills the scan is unsure about are installed too. Ones it calls dangerous still are not.', yes: 'Install them', danger: true } : null) })
    return h('div.confirm', form({ action: run, submit: 'Install them', cancel: close, ready: () => !!picked.value || !!text.value.trim(), run: async () => run.run(picked.peek() ? await /** @type {File} */ (picked.peek()).text() : text.peek()) },
      file({ label: 'The file', value: picked, accept: '.json,application/json' }), when(() => !picked.value, () => area({ label: 'Or what it says', value: text, rows: 5 })),
      h('div.row.apart.switchline', h('span', 'Ask before each one that needs your word'), toggle({ label: 'Ask before each one that needs your word', bare: true, on: () => wait.value, run: (on) => { wait.value = on } })),
      h('div.row.apart.switchline', h('span', 'Install the ones the scan is unsure about'), toggle({ label: 'Install the ones the scan is unsure about', bare: true, on: () => force.value, run: (on) => { force.value = on } })),
      lines(run, 'The install')), terminalWay(() => [run.outcome.value?.error]),
    each(() => waiting.value, (p) => p.id, (p) => staged({ pending: p.peek(), installed: () => { again(); waiting.value = waiting.peek().filter((x) => x.id !== p.peek().id) }, dropped: () => { waiting.value = waiting.peek().filter((x) => x.id !== p.peek().id) } })))
  }, { wide: true })
  return [h('p.help', 'A file names the skills you installed from the hub and the repositories you added. Another icebath installs the same from it. Skills made here are not in it.'),
    h('div.row.acts', button({ title: 'Save the list to a file', run: () => { save.run() } }, { action: save }), button({ title: 'Install what a file lists', run: open })), outcome(save)]
}

/** @param {() => import('../../gen/plugins_skills.js').ListResponse} now @param {() => void} again */
function reload(now, again) {
  const scan = act('Read the folders again', () => SkillsService.Reload({}), (a) => {
    again()
    const named = (/** @type {{ name: string }[]} */ all) => all.map((c) => `/${c.name}`).join(', ')
    return did(`${some(a.total, 'command')} of skills and bundles.`, { detail: [a.added.length ? `New: ${named(a.added)}` : '', a.removed.length ? `Gone: ${named(a.removed)}` : ''] })
  })
  return [h('p.help', 'Skills are in ', h('code', () => now().skillsDir), () => (now().createDir && now().createDir !== now().skillsDir ? [', and new ones are made in ', h('code', now().createDir)] : null), '.'),
    () => (now().remote ? note('', `Commands run in ${now().remote}, which does not see the Python packages of this computer.`) : null),
    h('div.row.acts', button({ title: 'Read the folders again', key: 'f', run: () => { scan.run() } }, { action: scan }), h('span.help', () => `Skills ask for ${some(now().secrets, 'secret')} and ${some(now().values, 'setting')}.`)), outcome(scan)]
}
