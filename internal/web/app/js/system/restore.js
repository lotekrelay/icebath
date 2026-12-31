// Restoring a backup: what it holds, what it replaces, stated before it does, and how it went, with the way back.

import { each, h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { BackupService } from '../gen/backup.js'
import { ProfileService } from '../gen/profile.js'
import { task } from '../link/act.js'
import { load } from '../link/load.js'
import { asks, did, failed, partly } from '../link/outcome.js'
import { input, segments } from '../ui/fields.js'
import { moment, number } from '../ui/format.js'
import { dialog } from '../ui/overlay.js'
import { button, facts, note, st } from '../ui/parts.js'
import { check, nothingYet, reveal, runView, said, several } from './common.js'
import { counted } from './prune.js'

/** @typedef {import('../gen/backup.js').Done} Done */
/** @typedef {import('../gen/backup.js').Event} Event_ */
/** @typedef {import('./common.js').Going} Going */
/** @typedef {{ path?: string, snapshot?: string, upload?: string }} Which */
/** @typedef {{ name: string, which: Which, made: Date | null, profiles: string[], shared: boolean, signer: string, secrets?: boolean }} Kept What can be restored: an archive, a snapshot or an upload. */
/** @typedef {Which & { profiles?: string[], alone?: boolean, common?: boolean, as?: string, trust?: boolean, others?: boolean }} Wish */

/** @type {Record<string, [import('./common.js').Mark, string]>} */
export const signers = { own: ['ok', 'signed by this icebath'], trusted: ['ok', 'signed by a key you trust'], other: ['warn', 'signed by another icebath'], unsigned: ['warn', 'not signed'], forged: ['fail', 'the signature is false'] }
/** @param {string} s @returns {[import('./common.js').Mark, string]} */
export const signerOf = (s) => signers[s] ?? ['off', s || 'not known']

/** Folds the messages of a backup task into what the page shows. @param {Going | undefined} going @param {Event_} m @returns {Going} */
export const step = (going = nothingYet(), m) => (m.progress ? { ...going, status: `${number(m.progress.done)} of ${number(m.progress.total)} files`, share: m.progress.total ? m.progress.done / m.progress.total : null } : m.line ? said(going, m.line) : going)

/** What the server said about something it finished, one part per line. @param {Done} d */
export const remarks = (d) => [
  ...d.problems, ...d.fewer, ...(d.parked.length ? [d.staging, ...d.parked.map((p) => p.said)] : []), d.relinked, ...d.damage.map((x) => [`${x.title}: ${x.problem}`, x.restored ? `It was repaired from the snapshot ${x.restored}.` : x.failure].filter(Boolean).join(' ')),
  ...(d.kept.filter((k) => k.how === 'local').length ? [`${counted(d.kept.filter((k) => k.how === 'local').length, 'One file stayed as it is on this computer', '% files stayed as they are on this computer')}.`] : [])].filter(Boolean).map(reveal)

/** The one restore of the page. @param {() => void} ended */
export function restoring(ended) {
  const undo = signal('')
  /** @type {import('../link/act.js').Action<[Wish, string], Going>} */
  const run = task('Restore the backup', (/** @type {Wish} */ o, /** @type {string} */ _) => { undo.value = ''; return BackupService.Restore(o) }, {
    background: true, progress: step,
    outcome: (m, _, name) => {
      const d = m.done
      if (!d) return null
      if (d.untrusted) return asks({ title: 'Trust this backup?', text: `${d.key ? `Another icebath signed ${name}, with the key ${d.key}.` : `Nobody signed ${name}.`} A backup can hold settings that run programs. Restore it only when you know where it comes from.`, yes: 'Trust it and restore', danger: true }, { trust: true })
      if (d.windows) return asks({ title: 'Restore while other windows are open?', text: `${counted(d.windows, 'Another window has', '% other windows have')} these profiles open. What they are doing is replaced under them.`, yes: 'Restore anyway', danger: true }, { others: true })
      ended()
      undo.value = d.undo
      const more = { detail: remarks(d) }, files = counted(d.written, 'One file is restored.', '% files are restored.')
      if (d.problems.length) return (d.written ? partly : failed)(d.written ? files : 'Nothing was restored.', more)
      return more.detail.length ? partly(files, more) : did(files, more)
    },
  })
  return { run, view: () => [runView(run, { label: 'Restoring', stop: false }), when(() => !!undo.value && !run.pending.value, () => h('div.pad.row', h('span.help', 'What it replaced is kept in the snapshot ', h('code', undo), '.'), button({ title: 'Put it back', run: () => { const id = undo.peek(); restoreDialog({ name: `the snapshot ${id}`, which: { snapshot: id }, made: null, profiles: [], shared: true, signer: 'own' }, run) } }, { small: true })))] }
}

/** Asks what of a backup is restored, and says what that replaces. @param {Kept} kept @param {import('../link/act.js').Action<[Wish, string], Going>} run */
export function restoreDialog(kept, run) {
  dialog('Restore a backup', (close) => {
    const part = signal('all'), chosen = signal([...kept.profiles]), name = signal(''), shared = signal(kept.shared)
    const profiles = load(() => ProfileService.List({}), { name: 'The profiles' })
    const have = () => (profiles.value?.profiles ?? []).map((p) => p.name)
    const into = () => (part.value === 'common' ? [] : part.value === 'as' ? (name.value.trim() ? [name.value.trim()] : []) : kept.profiles.length ? (part.value === 'some' ? chosen.value : kept.profiles) : [])
    const taken = () => part.value === 'as' && have().includes(name.value.trim())
    const ready = () => (part.value === 'some' ? chosen.value.length > 0 : part.value === 'as' ? /^[a-z0-9][a-z0-9_-]*$/.test(name.value.trim()) && chosen.value.length === 1 : true)
    const state = () => part.value === 'common' || (part.value === 'all' ? kept.shared : part.value === 'as' ? false : kept.shared && shared.value)
    /** @returns {Wish} */
    const wish = () => ({ ...kept.which, ...(part.peek() === 'some' ? { profiles: chosen.peek(), alone: !shared.peek() } : part.peek() === 'as' ? { profiles: chosen.peek(), as: name.peek().trim(), alone: true } : part.peek() === 'common' ? { common: true } : {}) })
    return h('div.confirm', facts([['Backup', reveal(kept.name)], ...(kept.made ? [/** @type {[string, any]} */ (['Made', moment(kept.made)])] : []), ['Signature', st(...signerOf(kept.signer))], ...(kept.secrets === undefined ? [] : [/** @type {[string, any]} */ (['Keys and passwords', kept.secrets ? 'in it' : 'left out, so the ones here stay'])])]),
      kept.profiles.length ? segments({ label: 'What to restore', value: part, options: [{ value: 'all', title: 'All of it' }, { value: 'some', title: 'Some profiles' }, { value: 'as', title: 'One under a new name' }, ...(kept.shared ? [{ value: 'common', title: 'Only what profiles share' }] : [])], onpick: (v) => { chosen.value = v === 'as' ? kept.profiles.slice(0, 1) : [...kept.profiles] } }) : null,
      when(() => part.value === 'some', () => [several('Profiles', () => kept.profiles.map((p) => ({ value: p, title: p })), chosen), kept.shared ? check('What profiles share too', 'The conversations of every profile, programs\' pins and the server\'s own state.', shared) : null]),
      when(() => part.value === 'as', () => [kept.profiles.length > 1 ? several('Profile', () => kept.profiles.map((p) => ({ value: p, title: p })), { get value() { return chosen.value }, set value(v) { chosen.value = v.slice(-1) } }) : null, h('div.narrow', input({ label: 'New name', value: name, focus: true, help: 'Lowercase letters, digits and dashes.' }))]),
      note('warn', h('b', 'What it replaces'), h('ul.sys-plain', each(() => into().map((p) => ({ p, there: have().includes(p) })), (x) => `${x.p} ${x.there}`, (x) => h('li', h('span', x.peek().there ? ['The files of the profile ', h('code', x.peek().p), ': its settings, keys, memory and skills, by those of the backup.'] : ['Nothing: the profile ', h('code', x.peek().p), ' does not exist, and is made.']))),
        when(state, () => h('li', h('span', 'The state every profile shares, the conversations among it. What was written since the backup is gone from there.'))), when(() => !kept.profiles.length, () => h('li', h('span', 'The files the snapshot holds, by how they were when it was taken.')))),
      h('p', 'First a snapshot of what is replaced is taken, so it can be put back.')),
      when(taken, () => h('p.e', 'That profile exists, so its files are replaced.')),
      h('div.row.acts', button({ title: 'Restore', run: () => { close(); run.run(wish(), reveal(kept.name)) } }, { kind: 'no', disabled: () => !ready() || run.pending.value }), button({ title: 'Cancel', run: close }, { kind: 'ghost', focus: true })))
  }, { mark: 'red', wide: true })
}
