// Backups: archives of everything, quick snapshots, the databases, and the setup of another agent brought over.

import { each, h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { BackupService } from '../gen/backup.js'
import { ProfileService } from '../gen/profile.js'
import { act, parts, task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, note as nothing, partly, worked } from '../link/outcome.js'
import { settingsForm } from '../settingsform/form.js'
import { settingLink } from '../shell/nav.js'
import { saveFile } from '../ui/download.js'
import { file, form, input } from '../ui/fields.js'
import { bytes, moment, number } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, facts, meter, note, outcome, show, st } from '../ui/parts.js'
import { bars, block, check, frame, oneLine, reveal, runView, several, sheet, since, views } from './common.js'
import { part } from './health.js'
import { importsPart } from './imports.js'
import { counted } from './prune.js'
import { remarks, restoreDialog, restoring, signerOf, step } from './restore.js'
import { Sha256 } from './sha256.js'

/** @typedef {import('../gen/backup.js').Archive} Archive */
/** @typedef {import('../gen/backup.js').Snapshot} Snapshot */
/** @typedef {import('./common.js').Going} Going */
/** @template {any[]} A @typedef {import('../link/act.js').Action<A, Going>} Run */

export const BACKUPS = ['backup', 'migrate']
/** @type {Record<string, string>} */
const reasons = { hand: 'made by hand', schedule: 'on schedule', update: 'before an update', snapshot: 'taken by hand', restore: 'before a restore' }

/** @param {import('../shell/registry.js').Visit} visit */
export const backupsPage = (visit) => frame({ title: 'Backups', main: views('Backups', visit, () => [
  { value: 'archives', title: 'Archives', view: () => archivesPart(visit) }, { value: 'snapshots', title: 'Snapshots', view: snapshotsPart }, { value: 'databases', title: 'Databases', view: databasesPart },
  { value: 'import', title: 'Import from another agent', view: importsPart }, { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) }]) })

/** Where a slash command of the server leads. @param {string} argument @param {string} target */
export const openBackups = (argument, target) => ({ more: { tab: target === 'migrate' ? 'import' : target === 'snapshot' ? 'snapshots' : argument.startsWith('check') ? 'databases' : '' } })

/** What a verification found. @param {import('../gen/backup.js').Done} d */
const verified = (d) => {
  const more = { detail: remarks(d) }
  if (d.problems.length || d.signer === 'forged') return failed('It is damaged.', more)
  return ['own', 'trusted'].includes(d.signer) ? did('Every file in it is as it was packed, and the databases open.', more) : partly(`Every file in it is as it was packed, and the databases open. It is ${signerOf(d.signer)[1]}.`, more)
}

/** @param {import('../shell/registry.js').Visit} visit */
function archivesPart(visit) {
  const list = load(() => BackupService.Archives({}), { name: 'The archives', every: 30_000 })
  const restore = restoring(() => list.reload())
  /** @type {Run<[{ profiles: string[], alone: boolean, bare: boolean, output: string }]>} */
  const create = task('Make a backup', (o) => BackupService.Create(o), { background: true, progress: step, outcome: (m) => {
    const d = m.done
    if (!d) return null
    list.reload()
    if (!d.archive) return failed('No archive was made.', { detail: remarks(d) })
    visit.item.value = d.archive.path
    const said = `${d.archive.name} holds ${counted(d.archive.files, 'one file', '% files')}, ${bytes(d.archive.size)}.`, detail = [...d.archive.failed.map(oneLine), ...remarks(d), ...(d.pruned.length ? [`${counted(d.pruned.length, 'One old archive was', '% old archives were')} deleted to make room: ${d.pruned.map((p) => p.split(/[\\/]/).at(-1)).join(', ')}.`] : [])]
    return d.archive.failed.length || d.problems.length ? partly(said, { detail }) : did(said, { detail })
  } })
  /** @type {Run<[Archive]>} */
  const verify = task('Verify the archive', (a) => BackupService.Verify({ path: a.path }), { progress: step, outcome: (m) => (m.done ? verified(m.done) : null) })
  /** @type {Blob[]} */
  let held = []
  /** @type {Uint8Array[]} */
  let loose = []
  let sum = new Sha256()
  const got = signal(0), whole = signal(0)
  let name = ''
  const download = task('Download the archive', (/** @type {Archive} */ a) => { held = []; loose = []; sum = new Sha256(); got.value = 0; whole.value = a.size; name = a.name; return BackupService.Download({ path: a.path }) }, { background: true, outcome: (m) => {
    if (m.fileName) name = m.fileName
    if (m.chunk.length) {
      sum.update(m.chunk)
      loose.push(m.chunk)
      got.value = sum.size
      // A browser keeps large blobs on disk, so an archive larger than its memory arrives too.
      if (loose.length >= 32) { held.push(new Blob(/** @type {any} */ (loose))); loose = [] }
    }
    if (!m.sha256) return null
    if (m.size !== sum.size || m.sha256 !== sum.hex()) return failed('It did not arrive as the server sent it, so nothing was saved.', { next: 'Download it again.' })
    saveFile(name, [...held, .../** @type {any} */ (loose)], 'application/zip')
    held = []
    loose = []
    return did(`${name} is saved. It holds the settings of every profile in it, and their keys unless they were left out. Keep it where only you can read it.`)
  } })
  const remove = act('Delete the archive', (/** @type {Archive} */ a) => BackupService.Remove({ path: a.path }), () => { list.reload(); return did('The archive is deleted.') }, { confirm: (a) => ({ title: `Delete ${reveal(a.name)}?`, text: `Made ${moment(a.made)}, ${bytes(a.size)}. What only it holds cannot be brought back.`, yes: 'Delete it', danger: true }) })
  const prune = act('Delete old archives', (/** @type {number} */ keep) => BackupService.Prune({ keep }), (a) => { list.reload(); return a.removed.length ? did(`${counted(a.removed.length, 'One archive is', '% archives are')} deleted.`, { detail: a.removed.map(oneLine) }) : nothing('There was none to delete.') })
  const commands = (/** @type {Archive} */ a) => [
    { title: 'Restore', key: 'r', when: () => !a.problem, run: () => restoreDialog({ name: a.name, which: { path: a.path }, made: a.made, profiles: a.profiles, shared: a.shared, signer: a.signer, secrets: a.secrets }, restore.run) },
    { title: 'Download', key: 'd', when: () => !a.problem, run: () => { download.run(a) } }, { title: 'Verify', key: 'y', run: () => { verify.run(a) } }, { title: 'Delete', key: 'Delete', danger: true, run: () => { remove.run(a) } }]
  const uploading = () => uploadDialog(restore.run)
  return [
    h('div.sys-band', h('div.row', h('div.grow', show(list, (l) => [h('b', () => (l().schedule === 'off' ? 'No backup is made by itself' : l().schedule === 'full' ? 'A full backup is made on schedule' : 'A snapshot is taken on schedule')), h('p.help', () => [l().next ? `The next one ${moment(l().next)}.` : '', l().last ? `The last one ${moment(l().last?.at)}${l().last?.failure ? ` failed: ${reveal(l().last?.failure ?? '')}` : ' worked'}.` : ''].filter(Boolean).join(' '), ' ', settingLink('backup.schedule') ? h('a', { href: settingLink('backup.schedule') }, 'Change the schedule') : null)], { what: 'The archives' })),
      button({ title: 'Upload one', key: 'u', run: uploading }, {}), button({ title: 'Delete old ones', key: 'o', run: () => keepDialog({ what: 'archive', names: (n) => beyond(list.peek()?.archives ?? [], n, (a) => a.name), about: 'Archives made by hand, on schedule and before updates are counted apart.', run: prune }) }, {}), button({ title: 'Make a backup', key: 'n', run: () => createDialog(create) }, { kind: 'go', action: create })),
    runView(create, { label: 'Making a backup' }), restore.view()),
    h('div.sys-fill', show(list, (l) => browse({
      label: 'Archives', items: () => l().archives, key: (a) => a.path, chosen: visit.item, focus: true, commands, need: (a) => !!a.problem,
      row: (a) => [h('b.clip', () => moment(a().made) || reveal(a().name)), st(() => (a().problem ? 'fail' : signerOf(a().signer)[0]), () => (a().problem ? 'cannot be read' : a().signer)), h('span.muted.clip', () => reasons[a().reason] ?? a().reason), h('span.muted.num', () => bytes(a().size))],
      detail: (a) => h('div.scroll', h('div.dh', h('h2', () => reveal(a().name)), h('p.help', st(() => signerOf(a().signer)[0], () => signerOf(a().signer)[1]))), commandButtons(() => commands(a())),
        when(() => download.args.value?.[0].path === a().path || (!download.pending.value && !!download.outcome.value), () => h('div.sys-run', when(() => download.pending.value, () => [h('div.row.apart', st('run', () => `${bytes(got.value)} of ${bytes(whole.value)}`), button({ title: 'Stop', run: () => download.stop() }, { small: true })), meter(() => [whole.value ? got.value / whole.value : 0], 'Downloading', { small: true })]), outcome(download))),
        runView(verify, { label: 'Verifying' }), outcome(remove), outcome(prune),
        when(() => !!a().problem, () => note('need', () => reveal(a().problem))),
        facts([['Made', () => moment(a().made)], ['Why', () => reasons[a().reason] ?? a().reason], ['On', () => reveal(a().host) || 'not known'], ['By icebath', () => reveal(a().version) || 'development build'], ['Files', () => `${number(a().files)}, ${bytes(a().bytes)} unpacked`], ['Keys and passwords', () => (a().secrets ? 'in it' : 'left out')]]),
        part('What it holds', h('p.prose', () => [a().profiles.length ? `${counted(a().profiles.length, 'The profile', 'The profiles')} ${a().profiles.map(reveal).join(', ')}` : 'No profile', a().shared ? 'and what every profile shares, the conversations among it.' : 'without what the profiles share.'].join(' ')), when(() => a().left.length > 0, () => h('p.help', 'Left out by the settings: ', () => a().left.map(oneLine).join(', '), '.'))),
        when(() => a().failed.length > 0, () => part('What could not be packed', h('ul.sys-plain', each(() => a().failed, (_, i) => i, (f) => h('li', () => oneLine(f.value)))))), part('Where it is', h('p', h('code.sys-break', () => reveal(a().path))))),
      empty: () => empty('No backup yet', () => ['An archive holds the settings, keys, memory and conversations of every profile, signed by this icebath. They are kept in ', h('code', () => l().folder), '.'], button({ title: 'Make a backup', run: () => createDialog(create) }, { kind: 'go' }), button({ title: 'Upload one', run: uploading })),
    }), { what: 'The archives' }))]
}

/** @param {Run<[{ profiles: string[], alone: boolean, bare: boolean, output: string }]>} create */
function createDialog(create) {
  dialog('Make a backup', (close) => {
    const profiles = load(() => ProfileService.List({}), { name: 'The profiles' }), chosen = signal(/** @type {string[]} */ ([])), shared = signal(true), keys = signal(true), output = signal('')
    effect(() => { const all = profiles.value; if (all) untrack(() => { chosen.value = all.profiles.map((p) => p.name) }) })
    const wish = () => ({ profiles: chosen.value.length === profiles.value?.profiles.length ? [] : chosen.value, alone: !shared.value, bare: !keys.value })
    const asked = settled(wish, 250), inside = load(() => (profiles.value && chosen.value.length && asked.value ? BackupService.Contents(asked.value) : null), { name: 'What it would hold' })
    return h('div.confirm', show(profiles, (p) => h('div', h('span.flabel', 'Profiles'), several('Profiles', () => p().profiles.map((x) => ({ value: x.name, title: x.name })), chosen)), { what: 'The profiles' }),
      check('What the profiles share', 'The conversations of every profile and the server\'s own state.', shared), check('Keys and passwords', 'With them a restore needs nothing else. Whoever has the file has them too.', keys),
      show(inside, (c) => h('div', h('span.flabel', () => `It would hold ${number(c().files)} files, ${bytes(c().bytes)}`), h('div.sys-inside', bars(() => c().parts.map((x, i) => ({ key: `${i} ${x.title}`, name: x.title, size: x.bytes, shown: bytes(x.bytes), about: x.kind === 'secret' ? 'keys and passwords' : counted(x.files, 'one file', '% files') })))), when(() => c().left.length > 0, () => h('p.help', 'Left out by the settings: ', () => c().left.join(', '), '.'))), { what: 'What it would hold', idle: () => h('p.help', 'Choose at least one profile.') }),
      h('details', h('summary', 'Somewhere else than the folder for backups'), h('div.sys-gap', input({ label: 'File or folder on the server\'s computer', value: output, placeholder: 'The folder for backups' }))),
      h('div.row.acts', button({ title: 'Make it', run: () => { const w = untrack(wish); close(); create.run({ ...w, output: output.peek().trim() }) } }, { kind: 'go', focus: true, disabled: () => !chosen.value.length }), button({ title: 'Cancel', run: close }, { kind: 'ghost' })))
  }, { wide: true })
}

/** Sends an archive of this computer to the server, has it verified, and leads to the restore. @param {Parameters<typeof restoreDialog>[1]} run */
function uploadDialog(run) {
  dialog('Restore an archive of this computer', (close) => {
    /** @type {import('../core/signal.js').Signal<File | null>} */
    const picked = signal(/** @type {any} */ (null)), sent = signal(0)
    /** @type {import('../core/signal.js').Signal<import('../gen/backup.js').UploadResponse | null>} */
    const there = signal(/** @type {any} */ (null))
    let sum = new Sha256()
    const upload = task('Send the archive', (/** @type {File} */ _) => { sum = new Sha256(); sent.value = 0; there.value = null; return BackupService.Upload({}) }, {
      send: (f) => parts(f, (chunk) => { sum.update(chunk); sent.value = sum.size; return { chunk } }, 1 << 20),
      outcome: (m) => { if (m.size !== sum.size || m.sha256 !== sum.hex()) return failed('It did not arrive as it was sent.', { next: 'Send it again.' }); there.value = m; return did() } })
    /** @type {Run<[string]>} */
    const verify = task('Verify the archive', (id) => BackupService.Verify({ upload: id }), { progress: step, outcome: (m) => (m.done ? verified(m.done) : null) })
    const start = async () => { const f = picked.peek(); if (f && worked(await upload.run(f))) await verify.run(there.peek()?.upload ?? '') }
    return h('div.confirm', h('p.help', 'The server gets a copy, checks it and keeps it for an hour. Nothing is restored before you say what.'),
      form({ action: upload, submit: 'Send it', cancel: close, ready: () => !!picked.value && !verify.pending.value, run: () => { start() } }, file({ label: 'The archive', value: picked, accept: '.zip' })),
      when(() => upload.pending.value, () => h('div.sys-run', st('run', () => `${bytes(sent.value)} of ${bytes(picked.value?.size ?? 0)}`), meter(() => [picked.value?.size ? sent.value / picked.value.size : 0], 'Sending', { small: true }))), runView(verify, { label: 'Verifying' }),
      when(() => !!there.value?.archive, () => { const a = /** @type {Archive} */ (there.peek()?.archive); return [facts([['Made', moment(a.made)], ['On', reveal(a.host)], ['Profiles', a.profiles.map(reveal).join(', ') || 'none'], ['Signature', st(...signerOf(a.signer))]]), a.problem ? note('need', reveal(a.problem)) : null,
        h('div.row', button({ title: 'Choose what to restore', run: () => { close(); restoreDialog({ name: picked.peek()?.name ?? a.name, which: { upload: there.peek()?.upload }, made: a.made, profiles: a.profiles, shared: a.shared, signer: a.signer, secrets: a.secrets }, run) } }, { kind: 'go', disabled: () => verify.pending.value || !!a.problem || verify.outcome.value?.tone === 'bad' }))] }))
  }, { wide: true })
}

/** What goes when only the newest few of each kind stay. @template {{ made: Date | null, reason: string }} T @param {T[]} all @param {number} keep @param {(x: T) => string} name */
function beyond(all, keep, name) {
  /** @type {Map<string, T[]>} */
  const kinds = new Map()
  for (const x of all) kinds.set(x.reason, [...(kinds.get(x.reason) ?? []), x])
  return [...kinds.values()].flatMap((list) => list.sort((a, b) => (b.made?.getTime() ?? 0) - (a.made?.getTime() ?? 0)).slice(keep).map(name))
}

/** Asks how many of the newest stay, and names what goes. @param {{ what: string, names: (n: number) => string[], about: string, run: import('../link/act.js').Action<[number], any> }} o */
function keepDialog({ what, names, about, run }) {
  dialog(`Delete old ${what}s`, (close) => {
    const keep = signal('5'), n = () => (/^\d+$/.test(keep.value) && Number(keep.value) > 0 ? Number(keep.value) : 0), gone = computed(() => (n() ? names(n()) : []))
    return h('div.confirm', h('p.help', about), h('form.form', { onsubmit: (/** @type {Event} */ e) => e.preventDefault() }, h('div.narrow', input({ label: 'Keep the newest', value: keep, inputmode: 'numeric', focus: true, error: () => (n() ? '' : 'A number of one or more.') })),
      when(() => gone.value.length > 0, () => h('div', h('span.flabel', () => `${counted(gone.value.length, `This ${what} is`, `These % ${what}s are`)} deleted`), h('ul.sys-plain.sys-long', each(gone, (_, i) => i, (g) => h('li', h('code', () => reveal(g.value)))))), () => h('p.help', 'Nothing goes with that number.')), outcome(run),
      h('div.row.acts', button({ title: 'Delete them', run: async () => { if ((await run.run(untrack(n))).tone !== 'bad') close() } }, { kind: 'no', action: run, disabled: () => !gone.value.length }), button({ title: 'Cancel', run: close }, { kind: 'ghost' }))))
  }, { mark: 'red' })
}

function snapshotsPart() {
  const list = load(() => BackupService.Snapshots({}), { name: 'The snapshots', every: 30_000 }), chosen = signal('')
  const restore = restoring(() => list.reload())
  /** @type {Run<[Snapshot]>} */
  const verify = task('Verify the snapshot', (s) => BackupService.Verify({ snapshot: s.id }), { progress: step, outcome: (m) => (m.done ? verified(m.done) : null) })
  const remove = act('Delete the snapshot', (/** @type {Snapshot} */ s) => BackupService.RemoveSnapshot({ id: s.id }), () => { list.reload(); return did('The snapshot is deleted.') }, { confirm: (s) => ({ title: `Delete the snapshot ${reveal(s.label || s.id)}?`, text: `Taken ${moment(s.made)}. The way back to that moment is gone then.`, yes: 'Delete it', danger: true }) })
  const prune = act('Delete old snapshots', (/** @type {number} */ keep) => BackupService.PruneSnapshots({ keep }), (a) => { list.reload(); return a.removed ? did(`${counted(a.removed, 'One snapshot is', '% snapshots are')} deleted.`) : nothing('There was none to delete.') })
  const taking = () => dialog('Take a snapshot', (close) => {
    const label = signal('')
    const take = act('Take a snapshot', () => BackupService.Snapshot({ label: label.peek().trim() }), (a) => { list.reload(); if (a.snapshot) chosen.value = a.snapshot.id; return a.snapshot ? (a.snapshot.failed.length ? partly('The snapshot is taken without some files.', { detail: a.snapshot.failed.map(oneLine) }) : did()) : nothing('Nothing needed a snapshot.') })
    return h('div.confirm', h('p.help', 'Copies the settings, keys and databases of every profile beside them, in a few seconds. It is a way back on this computer, and no backup when the disk fails.'), form({ action: take, submit: 'Take it', cancel: close, run: async () => { if ((await take.run()).tone === 'good') close() } }, input({ label: 'Label', value: label, focus: true, placeholder: 'Before I change the hooks', help: 'You may leave it empty.' })))
  })
  const commands = (/** @type {Snapshot} */ s) => [
    { title: 'Restore', key: 'r', when: () => !s.problem, run: () => restoreDialog({ name: `the snapshot ${s.label || s.id}`, which: { snapshot: s.id }, made: s.made, profiles: s.profiles, shared: s.shared, signer: s.signer }, restore.run) },
    { title: 'Verify', key: 'y', run: () => { verify.run(s) } }, { title: 'Delete', key: 'Delete', danger: true, run: () => { remove.run(s) } }]
  return [
    h('div.sys-band', h('div.row', h('p.help.grow', 'Quick copies on the server\'s computer, taken before changes that could go wrong. ', () => (list.value?.kept ? `The newest ${number(list.value.kept)} of each kind are kept by themselves.` : '')), button({ title: 'Delete old ones', key: 'o', run: () => keepDialog({ what: 'snapshot', names: (n) => beyond(list.peek()?.snapshots ?? [], n, (s) => `${s.label || s.id}, ${moment(s.made)}`), about: 'Snapshots taken by hand, on schedule and before updates and restores are counted apart.', run: prune }) }, {}), button({ title: 'Take a snapshot', key: 'n', run: taking }, { kind: 'go' })), outcome(prune), restore.view()),
    h('div.sys-fill', show(list, (l) => browse({
      label: 'Snapshots', items: () => l().snapshots, key: (s) => s.id, chosen, focus: true, commands, need: (s) => !!s.problem,
      row: (s) => [h('b.clip', () => reveal(s().label) || moment(s().made)), st(() => (s().problem ? 'fail' : signerOf(s().signer)[0]), () => (s().problem ? 'cannot be read' : s().signer)), h('span.muted', () => reasons[s().reason] ?? s().reason), h('span.muted.num', () => bytes(s().bytes))],
      detail: (s) => h('div.scroll', h('div.dh', h('h2', () => reveal(s().label || s().id)), h('p.help', () => `${moment(s().made)}, ${reasons[s().reason] ?? s().reason}`)), commandButtons(() => commands(s())), runView(verify, { label: 'Verifying' }), outcome(remove), when(() => !!s().problem, () => note('need', () => reveal(s().problem))),
        facts([['Taken', since(() => s().made)], ['Files', () => `${number(s().files)}, ${bytes(s().bytes)}`], ['Profiles', () => s().profiles.map(reveal).join(', ') || 'none'], ['With what they share', () => (s().shared ? 'yes' : 'no')], ['ID', h('code', () => s().id)]]),
        when(() => s().failed.length + s().skipped.length > 0, () => part('What is not in it', h('ul.sys-plain', each(() => [...s().failed, ...s().skipped], (_, i) => i, (f) => h('li', () => oneLine(f.value))))))),
      empty: () => empty('No snapshot yet', 'Take one before you change something you may want back. icebath takes one itself before an update and before a restore.', button({ title: 'Take a snapshot', run: taking }, { kind: 'go' })),
    }), { what: 'The snapshots' }))]
}

function databasesPart() {
  /** @type {import('../core/signal.js').Signal<import('../gen/backup.js').Damage[] | null>} */
  const found = signal(/** @type {any} */ (null))
  /** @type {Run<[boolean]>} */
  const run = task('Check the databases', (mend) => BackupService.Check({ mend }), { progress: step, confirm: (mend) => (mend ? { title: 'Repair the damaged databases?', text: 'Each is replaced by its copy in the newest snapshot that is in order. What was written to it since that snapshot is gone.', yes: 'Repair them', danger: true, body: () => h('ul.sys-plain', (found.peek() ?? []).filter((d) => d.copy).map((d) => h('li', h('b', reveal(d.title)), h('span', `from the snapshot ${d.copy}`)))) } : null),
    outcome: (m, mend) => {
      const d = m.done
      if (!d) return null
      found.value = d.damage
      const left = d.damage.filter((x) => !x.restored)
      if (!d.damage.length && !d.problems.length) return did('Every database is in order.')
      return left.length || d.problems.length ? failed(mend ? `${counted(left.length, 'One database is', '% databases are')} still damaged.` : `${counted(left.length, 'One database is', '% databases are')} damaged.`, { detail: d.problems.map(reveal) }) : did('The databases are repaired.')
    } })
  return sheet(block('The databases of the features', [button({ title: 'Check them', key: 'c', run: () => { run.run(false) } }, { small: true, kind: 'go', action: run }), when(() => !!found.value?.some((d) => d.copy && !d.restored), () => button({ title: 'Repair them', key: 'p', run: () => { run.run(true) } }, { small: true, kind: 'no', action: run }))],
    h('p.help.pad', 'Opens each one and reads it through. Checking changes nothing. A damaged one can be put back from the newest snapshot that has it in order.'), runView(run, { label: 'Checking' }),
    when(() => !!found.value?.length, () => h('div.sys-lines', each(() => found.value ?? [], (d) => `${d.profile} ${d.path}`, (d) => h('div.sys-line', h('span.k', () => reveal(d.value.title), when(() => !!d.value.profile, () => h('span.muted', ' @', () => d.value.profile))), h('div.v', st(() => (d.value.restored ? 'done' : 'fail'), () => (d.value.restored ? 'repaired' : reveal(d.value.problem))), h('p.help', h('code', () => reveal(d.value.path))), h('p.help', () => (d.value.restored ? `From the snapshot ${d.value.restored}.` : d.value.failure ? reveal(d.value.failure) : d.value.copy ? `The snapshot ${d.value.copy} has a copy that is in order.` : 'No snapshot has a copy that is in order.')))))))))
}
