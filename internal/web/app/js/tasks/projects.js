// The projects: named folders the agent works in, with their conversations and boards, and whether what is in them builds and passes its tests.

import { each, h, when } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { ProjectService } from '../gen/plugins_projects.js'
import { stayed } from '../link/here.js'
import { act, did, load, ongoing } from '../link/link.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead, placeNav } from '../shell/layout.js'
import { area, choices, errorOf, form, input, segments, tabs } from '../ui/fields.js'
import { ago, money, short } from '../ui/format.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog, menu } from '../ui/overlay.js'
import { button, empty, facts, iconButton, kv, label, outcome, show, st, tag } from '../ui/parts.js'
import { checking, checksView } from './checks.js'
import { boards } from './desk.js'
import { conversation, flag, folder, linesOf, pagesLine, talkLink } from './parts.js'

/** @typedef {import('../gen/plugins_projects.js').Project} Project */
/** @typedef {import('../gen/plugins_projects.js').TreeNode} TreeNode */
/** @typedef {{ key: string, name: string, path: string, project: Project | null, node: TreeNode | null }} Item project is unset for a folder that is no project yet. */

/** @param {import('../shell/registry.js').Visit} visit */
export function projectsPage(visit) {
  const archived = visit.param('archived'), tab = visit.param('tab')
  const list = load(() => ProjectService.List({ archived: archived.value === 'yes' }), { name: 'The projects', topics: ['projects'] })
  // No signal tells that a conversation began or went on, so what counts them follows the running ones and looks again from time to time.
  const tree = load(() => { ongoing.value; return ProjectService.Tree({ previews: 3 }) }, { name: 'The folders with conversations', topics: ['projects'], every: 15_000 })
  const again = () => { list.reload(); tree.reload() }
  const items = computed(() => {
    /** @type {Item[]} */
    const own = (list.value?.projects ?? []).map((p) => ({ key: p.id, name: p.name, path: p.folders[0]?.path ?? '', project: p, node: tree.value?.projects.find((n) => n.id === p.id) ?? null }))
    const found = (tree.value?.projects ?? []).filter((n) => n.auto).map((n) => ({ key: n.id, name: n.label, path: n.path, project: null, node: n }))
    return [...own, ...found]
  })
  const known = () => items.value.flatMap((i) => (i.project ? i.project.folders.map((f) => f.path) : [i.path])).filter(Boolean)
  const create = (from = '') => creating({ known, from, again, done: (id) => visit.go(id) })
  const use = act('Change the default project', (/** @type {string} */ project) => ProjectService.Use({ project }), (a) => { again(); return did(a.message) })
  const archive = act('Archive the project', (/** @type {Project} */ p) => ProjectService.Archive({ project: p.id, restore: p.archived }), (a) => { again(); return did(a.message) }, { confirm: (p) => (p.archived ? null : { title: `Archive ${p.name}?`, text: 'Its folders no longer count as this project, and no conversation starts in it. The folders and the conversations stay as they are.', yes: 'Archive', danger: true }) })
  const remove = act('Delete the project', (/** @type {Project} */ p) => ProjectService.Delete({ project: p.id }), (a) => { again(); return did(a.message) }, { confirm: (p) => ({ title: `Delete ${p.name} for good?`, text: 'Its name, its description and what belongs to it are gone. The folders on disk and the conversations stay.', yes: 'Delete', danger: true }) })
  const commands = (/** @type {Item} */ i) => {
    const p = i.project
    if (!p) return [{ title: 'Make it a project', run: () => create(i.path) }]
    return [
      { title: 'Work in it by default', key: 'u', when: () => !p.archived && list.value?.active !== p.id, run: () => { use.run(p.id) } }, { title: 'No default project', when: () => list.value?.active === p.id, run: () => { use.run('') } },
      { title: 'Edit', when: () => !p.archived, run: () => editing(p, again) }, { title: 'Bring it back', when: () => p.archived, run: () => { archive.run(p) } }, { title: 'Archive', key: 'Delete', danger: true, when: () => !p.archived, run: () => { archive.run(p) } },
      { title: 'Delete for good', key: 'Delete', danger: true, when: () => p.archived, run: () => { remove.run(p) } },
    ]
  }
  return layout({
    sideLabel: 'Tasks', side: placeNav(),
    head: [pagesLine(), pageHead({ title: 'Projects', up: [], about: 'Named folders the agent works in', actions: [
      segments({ label: 'Projects or their settings', value: tab, options: [{ value: '', title: 'Projects' }, { value: 'settings', title: 'Settings' }] }),
      h('button.btn', { type: 'button', 'aria-haspopup': 'menu', onclick: (/** @type {any} */ e) => menu(e.currentTarget, () => [{ title: archived.value ? 'Hide archived projects' : 'Show archived projects', run: () => { archived.value = archived.value ? '' : 'yes' } }, { title: 'Look for repositories', run: () => finding(again, create) }, { title: 'Whose folder is it?', run: () => locating(known, (id) => visit.go(id)) }]) }, 'More'),
      button({ title: 'New project', key: 'n', run: () => create() }, { kind: 'go' })] })],
    main: () => (tab.value === 'settings' ? untrack(() => h('div.fullform', settingsForm({ visit }))) : show(list, () => browse({
      label: 'Projects', items: () => items.value, key: (i) => i.key, chosen: visit.item, focus: true, commands,
      row: (i) => [h('b.clip', () => i().name), h('span', () => (checking(i().path) ? st('run', 'checking') : i().project?.archived ? st('off', 'archived') : i().project?.id === list.value?.active && i().project ? st('on', 'default') : i().project ? null : h('span.muted', 'found'))), h('span.muted.clip', () => i().path || 'No folder'), h('span.muted', () => (i().node?.count ? `${i().node?.count} ${i().node?.count === 1 ? 'conversation' : 'conversations'}` : ''))],
      detail: (i) => detail({ i, list, again, commands, acts: [use, archive, remove], visit, known }),
      empty: () => empty('No project yet', 'A project names the folders that belong together. Conversations, cards and worktrees find their folder through it.', button({ title: 'New project', run: () => create() }, { kind: 'go', focus: true }), button({ title: 'Look for repositories', run: () => finding(again, create) })),
    }), { what: 'The projects' })),
  })
}

/** @param {{ i: () => Item, list: import('../link/load.js').Source<import('../gen/plugins_projects.js').ListResponse>, again: () => void, commands: (i: Item) => import('../core/keys.js').Command[], acts: import('../link/act.js').Action<any, any>[], visit: import('../shell/registry.js').Visit, known: () => string[] }} o */
function detail({ i, list, again, commands, acts, visit, known }) {
  const first = untrack(i)
  const part = visit.param('part'), at = signal(first.path)
  const paths = () => (i().project ? /** @type {Project} */ (i().project).folders.map((f) => f.path) : [i().path]).filter(Boolean)
  effect(() => { if (!paths().includes(at.value)) at.value = paths()[0] ?? '' })
  return [
    h('div.dh', h('div.row.apart', h('h2', () => i().name), h('div.row', commandButtons(() => commands(i())))), h('p.help', () => i().project?.description || (i().project ? 'No description yet.' : 'icebath found this folder through conversations or on the disk. It is no project of its own yet.'))),
    acts.map((a) => outcome(a)),
    () => { const n = i().node; return n ? facts([['Conversations', String(n.count)], ['Last active', ago(n.active) || 'Never'], ['Tokens', short(n.tokens)], ['Cost', money(n.cost)]]) : null },
    tabs({ label: 'About the project', value: part, options: () => [
      { value: '', title: 'Folders', count: () => paths().length || null, view: () => folders({ i, again, known }) },
      { value: 'check', title: 'Build and test', view: () => h('div.pad', { 'data-focus': '' }, when(() => paths().length > 1, () => h('div.f.narrow', h('div.flabel', 'Folder'), choices({ label: 'Folder', value: at, options: () => paths().map((p) => ({ value: p, title: p })) }))), () => { const f = at.value; return f ? untrack(() => checksView({ folder: f })) : h('p.help', 'Give the project a folder first.') }) },
      { value: 'talks', title: 'Conversations', view: () => talks({ id: first.key, project: first.project, again }) },
      ...(first.project ? [{ value: 'boards', title: 'Boards', view: () => bound(first.key, list, again) }] : []),
    ] }),
  ]
}

/** @param {{ i: () => Item, again: () => void, known: () => string[] }} o */
function folders({ i, again, known }) {
  const project = untrack(i).key
  const said = (/** @type {import('../gen/plugins_projects.js').ChangeResponse} */ a) => { again(); return did(a.message) }
  const path = signal(''), role = signal(''), main = signal(false)
  const add = act('Add the folder', () => ProjectService.AddFolder({ project, path: path.peek().trim(), label: role.peek().trim(), main: main.peek() }), (a) => { path.value = ''; role.value = ''; main.value = false; return said(a) })
  const first = act('Make it the main folder', (/** @type {string} */ p) => ProjectService.MainFolder({ project, path: p }), said)
  const drop = act('Take the folder out', (/** @type {string} */ p) => ProjectService.RemoveFolder({ project, path: p }), said, { confirm: (p) => ({ title: 'Take this folder out?', text: `${p} no longer belongs to the project. The folder itself stays on disk.`, yes: 'Take it out', danger: true }) })
  const all = () => i().project?.folders ?? (i().path ? [{ path: i().path, label: '', missing: false }] : [])
  return h('div.pad.stack', each(all, (f) => f.path, (f, n) => h('section.folder', h('div.row.apart', h('div.row.wrap', h('code', () => f.value.path), () => (n.value === 0 ? tag('main') : null), () => (f.value.label ? tag(f.value.label, { ice: true }) : null), () => (f.value.missing ? st('fail', 'not on the disk') : null)),
    when(() => !!i().project && !i().project?.archived, () => h('div.row', when(() => n.value > 0, () => button({ title: 'Make it the main one', run: () => { first.run(f.peek().path) } }, { small: true, kind: 'ghost', action: first })), button({ title: 'Name its role', run: () => labelling(project, f.peek(), again) }, { small: true, kind: 'ghost' }), iconButton('close', `Take ${f.peek().path} out`, () => { drop.run(f.peek().path) })))), when(() => !f.value.missing, () => about(f.peek().path))), () => h('p.help', 'It has no folder. Conversations and checks need one.')), outcome(first), outcome(drop),
  when(() => !!i().project && !i().project?.archived, () => [label('Add a folder'), h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); add.run() } }, folder({ label: 'Folder', value: path, known, help: 'A full path on the server\'s computer.', error: errorOf(add, 'path') }), input({ label: 'Its role', value: role, placeholder: 'Such as web or api' }), flag('Make it the main folder', 'Conversations of the project start in the main one.', main), outcome(add), h('div.row', button({ title: 'Add it', run: () => {} }, { type: 'submit', action: add, disabled: () => !path.value.trim() })))]))
}

/** What the server finds in a folder. @param {string} path */
function about(path) {
  const found = load(() => ProjectService.Facts({ folder: path }), { name: 'What is in the folder' }), where = load(() => ProjectService.Locate({ folder: path }), { name: 'The branch of the folder' })
  return show(found, (f) => kv(() => [['Branch', where.value?.branch ?? ''], ['Built with', f().manifests.join(', ')], ['Package managers', f().managers.join(', ')], ['Checks', f().verify.join(', ')], ['Tells the agent', f().contextFiles.join(', ')]]), { what: 'What is in the folder', loading: () => null })
}

/** @param {string} project @param {import('../gen/plugins_projects.js').Folder} f @param {() => void} again */
function labelling(project, f, again) {
  const role = signal(f.label)
  const save = act('Name the role', () => ProjectService.Label({ project, path: f.path, label: role.peek().trim() }), (a) => { again(); return did(a.message) })
  dialog('The role of the folder', (close) => h('div.confirm', h('p.help', h('code', f.path)), form({ action: save, submit: 'Save', cancel: close, run: async () => { if ((await save.run()).tone !== 'bad') close() } }, input({ label: 'Role', value: role, focus: true, placeholder: 'Such as web or api', help: 'Empty takes it away.' }))))
}

/** @param {{ id: string, project: Project | null, again: () => void }} o */
function talks({ id, project, again }) {
  const cursor = signal('')
  /** @type {import('../core/signal.js').Signal<import('../gen/sessions.js').Session[]>} */
  const before = signal(/** @type {import('../gen/sessions.js').Session[]} */ ([]))
  const page = load(() => { ongoing.value; return ProjectService.Sessions({ project: id, page: 25, cursor: cursor.value }) }, { name: 'The conversations of the project', every: 10_000 })
  const seen = () => { const p = page.value?.project, now = [...(cursor.value ? [] : p?.shelf ?? []), ...(p?.previews ?? []), ...(p?.repos ?? []).flatMap((x) => x.lanes.flatMap((l) => l.sessions))].sort((a, b) => (b.updated?.getTime() ?? 0) - (a.updated?.getTime() ?? 0)), had = new Set(before.value.map((s) => s.id)); return [...before.value, ...now.filter((s, i) => !had.has(s.id) && now.findIndex((x) => x.id === s.id) === i)] }
  const lane = (/** @type {string} */ session) => page.value?.project?.repos.flatMap((r) => r.lanes).find((l) => l.sessions.some((s) => s.id === session))?.label ?? ''
  const session = signal('')
  const enter = act('Move the conversation', () => ProjectService.Enter({ project: id, session: session.peek() }), (a) => { session.value = ''; page.reload(); again(); return did(a.message || (a.folder ? `It works in ${a.folder} from here on.` : '')) })
  return h('div.pad.stack', { 'data-focus': '' }, show(page, () => [each(seen, (s) => s.id, (s) => h('div.row.apart.line', h('div.clip', h('b', () => s.value.title || s.value.preview || 'Untitled'), h('div.help.clip', () => [ago(s.value.updated), lane(s.value.id) || s.value.gitBranch, s.value.directory].filter(Boolean).join(', '))), talkLink(() => s.value.id, 'Open')), () => h('p.help', 'No conversation worked here yet.')),
    () => (page.value?.project?.cursor ? h('div.row', button({ title: 'Older ones', run: () => { before.value = untrack(seen); cursor.value = page.peek()?.project?.cursor ?? '' } }, { small: true, kind: 'ghost' })) : null)], { what: 'The conversations' }),
  project && !project.archived ? [label('Move a conversation here'), h('form.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); enter.run() } }, conversation({ label: 'Conversation', value: session, help: 'Its commands run in the main folder of the project from then on.' }), outcome(enter), h('div.row', button({ title: 'Move it here', run: () => {} }, { type: 'submit', action: enter, disabled: () => !session.value })))] : null)
}

/** The boards of a project. @param {string} project @param {import('../link/load.js').Source<import('../gen/plugins_projects.js').ListResponse>} list @param {() => void} again */
function bound(project, list, again) {
  const bind = act('Change the board', (/** @type {string} */ board, /** @type {string} */ to) => ProjectService.Bind({ board, project: to }), (a) => { again(); return did(a.message) })
  return h('div.pad.stack', { 'data-focus': '' }, h('p.help', 'New cards on a board that belongs to a project belong to it too, and work in its folders.'), outcome(bind),
    each(() => list.value?.boards ?? [], (b) => b.slug, (b) => h('div.row.apart.line', h('div', h('b', () => b.value.name || b.value.slug), h('div.help', () => { const n = boards.value?.boards.find((x) => x.slug === b.value.slug)?.total; return [n === undefined ? '' : `${n} cards`, b.value.project && b.value.project !== project ? `belongs to ${list.value?.projects.find((p) => p.id === b.value.project)?.name ?? 'another project'}` : ''].filter(Boolean).join(', ') })),
      () => (b.value.project === project ? button({ title: 'Take it out', run: () => { bind.run(b.peek().slug, '') } }, { small: true, kind: 'ghost', action: bind }) : button({ title: 'Give it to this project', run: () => { bind.run(b.peek().slug, project) } }, { small: true, action: bind }))), () => h('p.help', 'There is no board.')))
}

/** @param {{ known: () => string[], from: string, again: () => void, done: (id: string) => void }} o */
function creating({ known, from, again, done }) {
  const name = signal(from.split(/[\\/]/).filter(Boolean).at(-1) ?? ''), slug = signal(''), about = signal(''), main = signal(from), more = signal(''), board = signal(''), use = signal(false)
  let made = ''
  const create = act('Make the project', () => ProjectService.Create({ name: name.peek().trim(), slug: slug.peek().trim(), description: about.peek(), folders: [main.peek().trim(), ...linesOf(more.peek())].filter(Boolean), board: board.peek(), use: use.peek() }), (a) => { made = a.project; again(); return did(a.message || `${name.peek().trim()} is there.`) })
  dialog('New project', (close) => h('div.confirm', form({ action: create, submit: 'Make it', cancel: close, ready: () => !!name.value.trim(), run: async () => {
    const o = await create.run()
    if (o.tone === 'bad') return
    close()
    done(made)
  } }, input({ label: 'Name', value: name, focus: true, error: errorOf(create, 'name') }), folder({ label: 'Main folder', value: main, known, help: 'A full path on the server\'s computer. Conversations of the project start there.' }), area({ label: 'What it is', value: about, rows: 2 }),
  h('details', h('summary', 'More choices'), h('div.form.inner', area({ label: 'More folders', value: more, rows: 2, help: 'One full path on each line.' }), input({ label: 'Short name', value: slug, placeholder: 'Made from the name', help: 'What commands, branches and boards call it. It cannot be changed later.' }),
    h('div.f', h('div.flabel', 'Board'), choices({ label: 'Board', value: board, options: () => [{ value: '', title: 'None' }, ...(boards.value?.boards ?? []).filter((b) => !b.archived).map((b) => ({ value: b.slug, title: b.name || b.slug }))] })))), flag('Work in it by default', 'New conversations of this profile start there.', use))))
}

/** @param {Project} p @param {() => void} again */
function editing(p, again) {
  const name = signal(p.name), about = signal(p.description)
  const save = act('Change the project', () => ProjectService.Change({ project: p.id, name: name.peek().trim(), description: about.peek() }), (a) => { again(); return did(a.message) })
  dialog(`Edit ${p.name}`, (close) => h('div.confirm', form({ action: save, submit: 'Save', cancel: close, ready: () => !!name.value.trim(), run: async () => { const o = await save.run(); if (o.tone !== 'bad') close() } }, input({ label: 'Name', value: name, focus: true, error: errorOf(save, 'name') }), area({ label: 'What it is', value: about, rows: 3 }), h('p.help', 'Commands go on calling it ', h('code', p.slug), '.'))))
}

/** The repositories on the server's computer. @param {() => void} again @param {(from: string) => void} create */
function finding(again, create) {
  const scan = act('Look for repositories', () => ProjectService.Repos({ scan: true }), (a) => { if (stayed()) repos.value = a.repos; again(); return did(a.policy?.enabled === false ? 'Looking is turned off in the settings, so these come from conversations alone.' : '') })
  const repos = signal(/** @type {import('../gen/plugins_projects.js').Found[] | null} */ (null))
  dialog('Repositories', (close) => {
    const first = load(() => ProjectService.Repos({}), { name: 'The repositories' })
    return h('div.confirm', h('div.row.apart', h('p.help', () => (first.value?.policy?.roots.length ? `Looks in ${first.value.policy.roots.join(', ')}` : 'Looks where conversations worked. The settings name more folders to look in.')), button({ title: 'Look again', run: () => { scan.run() } }, { small: true, action: scan })), outcome(scan),
      show(first, (now) => h('div.found', each(() => repos.value ?? now().repos, (r) => r.root, (r) => h('div.row.apart.line', h('div.clip', h('b', () => r.value.label), h('div.help.clip', () => [r.value.root, r.value.sessions ? `${r.value.sessions} conversations` : ''].filter(Boolean).join(', '))), button({ title: 'Make it a project', run: () => { close(); create(r.peek().root) } }, { small: true })), () => h('p.help', 'None was found.'))), { what: 'The repositories' }))
  }, { wide: true })
}

/** @param {() => string[]} known @param {(id: string) => void} open */
function locating(known, open) {
  const path = signal(''), answer = signal(/** @type {import('../gen/plugins_projects.js').LocateResponse | null} */ (null))
  const find = act('Find the project', () => ProjectService.Locate({ folder: path.peek().trim() }), (a) => { if (stayed()) answer.value = a; return did() })
  dialog('Whose folder is it?', (close) => h('div.confirm', form({ action: find, submit: 'Find it', cancel: close, ready: () => !!path.value.trim(), run: () => find.run() }, folder({ label: 'Folder', value: path, known, focus: true })),
    () => { const a = answer.value; return a ? h('div.stackish', kv([['Folder', h('code', a.folder)], ['Branch', a.branch], ['Project', a.project?.name ?? 'None of them']]), a.project ? h('div.row', button({ title: 'Open the project', run: () => { close(); open(a.project?.id ?? '') } })) : null) : null }))
}
