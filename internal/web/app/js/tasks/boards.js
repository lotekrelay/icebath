// The boards: which one is in use, what each is for, and moving one to another computer.

import { h, when } from '../core/dom.js'
import { signal, untrack } from '../core/signal.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { act, did, load, partly, tell } from '../link/link.js'
import { saveFile } from '../ui/download.js'
import { area, errorOf, file, form, input, select } from '../ui/fields.js'
import { bytes, moment } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, facts, kv, label, outcome, show, st } from '../ui/parts.js'
import { boards } from './desk.js'
import { flag, folder, linesOf } from './parts.js'

/** @typedef {import('../gen/plugins_kanban.js').Board} Board */

/** @param {import('./desk.js').BoardDesk} desk @param {import('../shell/registry.js').Visit} visit */
export function boardsView(desk, visit) {
  const use = act('Use the board', (/** @type {string} */ slug) => KanbanService.UseBoard({ slug }), (a) => did(a.message))
  const back = act('Bring the board back', (/** @type {string} */ slug) => KanbanService.SaveBoard({ slug, create: true }), (a) => did(a.message))
  const remove = act('Remove the board', (/** @type {Board} */ b) => KanbanService.RemoveBoard({ slug: b.slug, delete: b.archived }), (a) => did(a.message), {
    confirm: (b) => (b.archived ? { title: `Delete ${b.name || b.slug} for good?`, text: 'Its cards, comments, attempts and files go with it. Export it first if you may want them again.', yes: 'Delete', danger: true } : { title: `Archive ${b.name || b.slug}?`, text: 'Its cards stop, and nothing on it starts until it is brought back.', yes: 'Archive', danger: true }),
  })
  const shownOne = signal('')
  const go = (/** @type {string} */ slug) => visit.go('', { board: slug })
  const commands = (/** @type {Board} */ b) => [
    { title: 'Open it', when: () => !b.archived, run: () => go(b.slug) }, { title: 'Bring it back', when: () => b.archived, run: () => { back.run(b.slug) } }, { title: 'Use it', key: 'u', when: () => !b.archived && !b.current, run: () => { use.run(b.slug) } },
    { title: 'Edit', when: () => !b.archived, run: () => boardDialog(b) }, { title: 'Export', run: () => exporting(b) }, { title: b.archived ? 'Delete for good' : 'Archive', key: 'Delete', danger: true, when: () => b.archived || !b.current, run: () => { remove.run(b) } },
  ]
  return h('div.boardsview', h('div.row.apart.viewhead', h('p.help', 'Cards without another board go to the one in use, and so do the ones an agent adds.'), h('div.row', button({ title: 'Import a board', run: () => importing(go) }), button({ title: 'New board', key: 'n', run: () => newBoard(go) }, { kind: 'go' }))),
    browse({
      label: 'Boards', items: () => boards.value?.boards ?? [], key: (b) => b.slug, chosen: shownOne, focus: true, commands,
      row: (b) => [h('b', () => b().name || b().slug), st(() => (b().archived ? 'off' : b().current ? 'on' : ''), () => (b().archived ? 'archived' : b().current ? 'in use' : `${b().total} cards`)), h('span.muted.clip', () => b().description || b().projectName || b().slug), h('span.muted', () => (b().counts.blocked ? `${b().counts.blocked} blocked` : ''))],
      detail: (b) => detail(b, desk, commands, [use, back, remove]), empty: () => empty('No board yet', 'A board holds the cards the agents work on.', button({ title: 'New board', run: () => newBoard(go) }, { kind: 'go' })),
    }))
}

/** @param {() => Board} b @param {import('./desk.js').BoardDesk} desk @param {(b: Board) => import('../core/keys.js').Command[]} commands @param {import('../link/act.js').Action<any, any>[]} acts */
function detail(b, desk, commands, acts) {
  const slug = untrack(b).slug
  const whole = load(() => { boards.value; return KanbanService.ShowBoard({ slug }) }, { name: 'The board' })
  return [h('div.dh', h('h2', () => b().name || b().slug), h('p.help', () => b().description || 'No description yet.')), h('div.padded', commandButtons(() => commands(b()), { go: true })), acts.map((a) => outcome(a)),
    show(whole, (now) => () => { const rows = desk.tally(now().counts); return rows.length ? facts(rows) : h('p.help.padded', 'It has no cards.') }, { what: 'The board' }),
    h('div.padded', label('About it'), kv(() => [['Short name', b().slug], ['Project', b().projectName], ['Repository', b().workdir], ['Workers may write in', b().writable.join(', ')], ['Added', moment(b().created)], ['Kept in', h('code', b().file)]]))]
}

/** @param {(slug: string) => void} [done] */
export const newBoard = (done) => boardDialog(null, done)

/** A new board, or the one that is changed. @param {Board | null} b @param {(slug: string) => void} [done] */
function boardDialog(b, done) {
  const name = signal(b?.name ?? ''), slug = signal(b?.slug ?? ''), about = signal(b?.description ?? ''), workdir = signal(b?.workdir ?? ''), project = signal(b?.project ?? ''), folders = signal((b?.writable ?? []).join('\n')), use = signal(false)
  const short = () => slug.value.trim() || name.value.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')
  const save = act(b ? 'Change the board' : 'Make the board', () => KanbanService.SaveBoard({ slug: untrack(short), create: !b, use: use.peek(), name: name.peek().trim(), description: about.peek(), workdir: workdir.peek().trim(), project: project.peek(), writable: { folders: linesOf(folders.peek()) } }), (a) => did(a.message))
  dialog(b ? `Edit ${b.name || b.slug}` : 'New board', (close) => h('div.confirm', form({ action: save, submit: b ? 'Save' : 'Make it', cancel: close, ready: () => !!short(), run: async () => {
    const o = await save.run()
    if (o.tone === 'bad') return
    const made = untrack(short)
    close()
    tell({ tone: o.tone, said: o.said })
    done?.(made)
  } },
  input({ label: 'Name', value: name, focus: true, error: errorOf(save, 'name') }), b ? null : input({ label: 'Short name', value: slug, placeholder: 'Made from the name', help: 'What commands call it. Lowercase letters, digits and "-".' }),
  area({ label: 'What it is for', value: about, rows: 2 }), select({ label: 'Project', value: project, options: () => [{ value: '', title: 'None' }, ...(boards.value?.projects ?? []).map((p) => ({ value: p.id, title: p.name }))] }),
  folder({ label: 'Repository', value: workdir, help: 'Where its cards get their worktrees. Empty takes the main folder of the project.' }), area({ label: 'Folders its workers may write in', value: folders, rows: 2, help: 'One full path on each line. A card can name others.' }),
  b?.current ? null : flag('Use it', 'New cards go here when nothing else is said.', use))))
}

/** @param {Board} b */
function exporting(b) {
  const files = signal(true), logs = signal(false), here = signal(true), to = signal('')
  const run = act('Export the board', () => KanbanService.ExportBoard({ slug: b.slug, skipAttachments: !files.peek(), logs: logs.peek(), content: here.peek(), to: here.peek() ? '' : to.peek().trim() }), (a) => {
    if (here.peek()) saveFile(a.archive.split(/[\\/]/).at(-1) ?? `${b.slug}.zip`, [/** @type {any} */ (a.content)])
    return did(a.message, { detail: `${bytes(a.size)}, also kept on the server's computer as ${a.archive}` })
  })
  dialog(`Export ${b.name || b.slug}`, (close) => h('div.confirm', form({ action: run, submit: 'Export it', cancel: close, run: () => run.run() },
    flag('With the attached files', 'Without them the cards name files the copy does not have.', files), flag('With the logs of the workers', 'They can hold what a worker read and ran.', logs), flag('Save it to this computer', 'The server keeps its copy either way.', here),
    when(() => !here.value, () => folder({ label: 'Folder or file on the server\'s computer', value: to, help: 'Empty puts it beside the boards.' })))))
}

/** @param {(slug: string) => void} done */
function importing(done) {
  const chosen = signal(/** @type {File | null} */ (null)), path = signal(''), slug = signal(''), use = signal(false)
  let made = ''
  const run = act('Import the board', (/** @type {Record<string, any>} */ from) => KanbanService.ImportBoard({ ...from, slug: slug.peek().trim(), use: use.peek() }), (a) => {
    made = a.board
    const detail = [a.renamed ? `The name ${a.requested} was taken, so it is called ${a.board}.` : '', a.parked ? `${a.parked} cards wait in Triage: their folders are on another computer.` : '', ...a.warnings]
    return a.warnings.length || a.parked ? partly(a.message, { detail }) : did(a.message, { detail })
  })
  dialog('Import a board', (close) => h('div.confirm', form({ action: run, submit: 'Import it', cancel: close, ready: () => !!chosen.value || !!path.value.trim(), run: async () => {
    const f = chosen.peek()
    const o = await run.run(f ? { content: new Uint8Array(await f.arrayBuffer()) } : { path: path.peek().trim() })
    if (o.tone === 'bad') return
    close()
    tell({ tone: o.tone, said: o.said, detail: o.detail })
    done(made)
  } }, file({ label: 'An archive on this computer', value: chosen }), folder({ label: 'Or one on the server\'s computer', value: path, placeholder: '/home/me/board.zip' }), input({ label: 'Short name', value: slug, placeholder: 'The one in the archive' }), flag('Use it', 'New cards go here when nothing else is said.', use))))
}
