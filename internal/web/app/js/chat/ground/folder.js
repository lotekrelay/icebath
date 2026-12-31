// The folder the conversation works in: its files, to read, change, rename and take along, the worktrees it uses, and what to do when the folder is
// gone or the shell went elsewhere. All of it is where the commands of the conversation run, which can be another computer or a container.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { draft } from '../../core/store.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { WorkspaceService } from '../../gen/plugins_workspace.js'
import { ReferencesService } from '../../gen/references.js'
import { act } from '../../link/act.js'
import { ask } from '../../link/desk.js'
import { load } from '../../link/load.js'
import { did, failed, note } from '../../link/outcome.js'
import { saveFile } from '../../ui/download.js'
import { form, input, search } from '../../ui/fields.js'
import { bytes, number } from '../../ui/format.js'
import { highlighter, languageOfFile } from '../../ui/highlight.js'
import { taking } from '../part.js'
import { button, copyButton, empty, kv, label, note as said, outcome, show, st } from '../../ui/parts.js'

/** @typedef {import('../chat.js').Chat} Chat */

/** The largest file that is shown and changed here. */
const MOST = 2 << 20
/** The most lines that are drawn. A longer file is changed as text, which has no such limit. */
const LINES = 5000

/** @param {Chat} chat */
const scopeOf = (chat) => ({ profile: chat.profile, sessionId: chat.id, folder: chat.id ? '' : chat.start.value.directory })
/** @param {string} path */
const parentOf = (path) => path.replace(/[^/\\]*$/, '') || path
/** @param {string} path */
const nameOf = (path) => path.split(/[/\\]/).filter(Boolean).pop() ?? path

/** The text of a file, null when it is none. @param {Uint8Array} data */
function textOf(data) {
  if (data.subarray(0, 8000).includes(0)) return null
  try { return new TextDecoder('utf-8', { fatal: true }).decode(data) } catch { return null }
}

/** @param {Chat} chat */
function place(chat) {
  const source = load(() => (chat.id ? AgentService.Workdir({ sessionId: chat.id, profile: chat.profile }) : null), { name: 'The working folder' })
  effect(() => { void [chat.now.state.value?.directory, chat.now.busy.value]; untrack(() => source.reload()) })
  const mend = act('Move the conversation', (/** @type {{ heal?: boolean, follow?: boolean }} */ how) => AgentService.Workdir({ sessionId: chat.id, profile: chat.profile, ...how }), (a) => { source.reload(); return a.moved ? did(a.said) : note(a.said || 'It works where it did before.') })
  return show(source, (now) => [
    () => (now().exists ? null : said('warn', 'The working folder is gone. ', button({ title: 'Go to the nearest folder that exists', run: () => { mend.run({ heal: true }) } }, { small: true, action: mend }))),
    kv(() => [['Works in', h('code.whole', now().directory)], ['There it is', now().terminalDirectory && now().terminalDirectory !== now().directory ? h('code.whole', now().terminalDirectory) : ''],
      ['The shell is in', now().shellDirectory && now().shellDirectory !== (now().terminalDirectory || now().directory) ? [h('code.whole', now().shellDirectory), h('div.row', button({ title: 'Move the conversation there', run: () => { mend.run({ follow: true }) } }, { small: true, kind: 'ghost', action: mend }))] : ''],
      ['Runs on', now().place === 'local' ? 'the server\'s computer' : [now().backend, now().place].filter(Boolean).join(', ')]]), outcome(mend)], { what: 'The working folder' })
}

/** @param {Chat} chat */
function trees(chat) {
  const source = load(() => { void chat.now.agents.value.length; return chat.id ? AgentService.Worktrees({ sessionId: chat.id, profile: chat.profile }) : null }, { name: 'The worktrees' })
  return show(source, (now) => when(() => now().worktrees.length > 0, () => [label('Worktrees'), h('div', each(() => now().worktrees, (w) => w.path + w.subagentId, (w) => h('div.line', h('div.row.apart', h('b', () => w.value.branch), h('span.muted', () => w.value.goal || 'the conversation')), h('code.whole', () => w.value.path))))]), { what: 'The worktrees', loading: () => null })
}

/** @param {Chat} chat @param {{ value: string }} at A folder, or a file, as the address names it. */
function browser(chat, at) {
  const where = load(() => WorkspaceService.Where({ scope: scopeOf(chat) }), { name: 'The files' })
  const query = signal('')
  return show(where, (home) => {
    const path = () => { const p = at.value; return !p ? home().folder : /^([/~]|[A-Za-z]:)/.test(p) ? p : `${home().folder.replace(/\/$/, '')}/${p}` }
    // A folder is written with a slash at its end. What has none is a file, and a folder only when the server has no such file.
    const folder = computed(() => !at.value || at.value.endsWith('/'))
    const stat = load(() => (folder.value ? null : WorkspaceService.Stat({ scope: scopeOf(chat), path: path() })), { name: 'The file' })
    const list = load(() => (folder.value || stat.state === 'broken' ? WorkspaceService.List({ scope: scopeOf(chat), path: path() }) : null), { name: 'The files' })
    effect(() => { list.states.value; stat.states.value })
    const git = load(() => WorkspaceService.Git({ scope: scopeOf(chat), path: path() }), { name: 'The repository' })
    effect(() => { git.states.value })
    const go = (/** @type {string} */ to) => { query.value = ''; at.value = to }
    const crumbs = computed(() => { const all = path().split('/').filter(Boolean); return all.map((name, i) => ({ name, path: `/${all.slice(0, i + 1).join('/')}${i < all.length - 1 || folder.value ? '/' : ''}` })) })
    return [
      h('nav.crumbs', { 'aria-label': 'Folder' }, button({ title: '/', run: () => go('/') }, { small: true, kind: 'ghost' }), each(() => crumbs.value, (c) => c.path, (c) => button({ title: c.peek().name, run: () => go(c.peek().path) }, { small: true, kind: 'ghost' }))),
      () => (git.value?.root ? h('p.help', 'In the repository ', h('code', git.value.root), git.value.branch ? [' on ', h('code', git.value.branch)] : null, '.') : null),
      choose(() => (!folder.value && stat.value ? `file ${stat.value.path}` : list.value ? 'folder' : list.state === 'broken' ? 'gone' : 'loading'), (what) => {
        if (what.startsWith('file ')) return file(chat, what.slice(5), home, go)
        if (what === 'gone') return h('div.empty.broken', { role: 'alert' }, h('h3', st('fail', 'This could not be read')), h('p.help', () => (folder.value ? list : stat).error?.message ?? ''), button({ title: 'The working folder', run: () => go('') }))
        if (what === 'loading') return h('p.help', st('run', 'Reading'))
        const entries = computed(() => (list.value?.entries ?? []).filter((e) => e.name.toLowerCase().includes(query.value.toLowerCase())))
        return [when(() => (list.value?.entries.length ?? 0) > 12, () => search({ value: query, label: 'Find a file in this folder' })),
          h('div.entries', { 'data-rows': '', 'data-focus': true }, h('button.fsline', { type: 'button', 'data-row': '', tabindex: -1, hidden: () => path() === '/', onclick: () => go(parentOf(path().replace(/(.)\/$/, '$1'))) }, h('span.muted', '..')),
            each(() => entries.value, (e) => e.path, (e) => h('button.fsline', { type: 'button', 'data-row': '', tabindex: -1, onclick: () => go(e.peek().path + (e.peek().folder ? '/' : '')) }, h('span', { class: () => (e.value.folder ? 'dir' : '') }, () => (e.value.folder ? `${e.value.name}/` : e.value.name)))),
          ), () => (entries.value.length ? null : h('p.help', query.value ? 'Nothing here has that name.' : 'The folder is empty.'))]
      }),
    ]
  }, { what: 'The files' })
}

/** @param {Chat} chat @param {string} path @param {() => import('../../gen/plugins_workspace.js').WhereResponse} home @param {(to: string) => void} go */
function file(chat, path, home, go) {
  const stat = load(() => WorkspaceService.Stat({ scope: scopeOf(chat), path }), { name: 'The file' })
  const size = computed(() => stat.value?.size ?? -1)
  const read = load(() => (size.value < 0 ? null : WorkspaceService.Read({ scope: scopeOf(chat), path, maxBytes: MOST, ...(size.value > MOST ? { limit: MOST } : {}) })), { name: 'The file' })
  const text = computed(() => (read.value ? textOf(read.value.data) : null))
  const whole = () => size.value <= MOST
  /** What the person changes, kept until it is saved. The stamp says which state of the file they began from. */
  const changed = draft(`file ${chat.profile} ${chat.id} ${path}`, { text: '', stamp: '', on: false })
  let again = false
  const save = act('Save the file', (/** @type {string} */ now) => WorkspaceService.Write({ scope: scopeOf(chat), path, text: now }), (a) => { changed.value = { text: '', stamp: '', on: false }; stat.reload(); again = true; return did(`Saved, ${bytes(a.size)}.`) })
  effect(() => { if (stat.value && again) { again = false; untrack(() => read.reload()) } })
  const looks = act('Look at the file again', () => WorkspaceService.Stat({ scope: scopeOf(chat), path }), (a) => ({ ...did(), subject: a.stamp }))
  async function store() {
    const { text: now, stamp } = changed.peek()
    // The agent may have changed the file meanwhile, and its change is not to be lost without a word.
    const there = await looks.run()
    if (there.tone === 'bad') { if (there.error?.code !== 'not_found' || !(await ask({ title: 'The file is gone', text: 'It was removed since you opened it. Saving writes it again.', yes: 'Save it' }))) return }
    else if (there.subject !== stamp && !(await ask({ title: 'The file changed since you opened it', text: 'Somebody or the agent wrote it meanwhile. Saving puts your text in place of theirs.', yes: 'Save mine', danger: true }))) return
    await save.run(now)
  }
  const naming = signal(false), name = signal(nameOf(path))
  const rename = act('Rename the file', () => WorkspaceService.Rename({ scope: scopeOf(chat), path, name: name.peek().trim() }), (a) => { go(a.path); return did() })
  const refer = act('Put it into the message', () => ReferencesService.Reference({ path, folder: false }), (a) => { if (!a.text) return failed('It cannot be referred to.'); chat.field.insert(a.text, { apart: true }); return did(`${a.text} is in the message.`) })
  return [h('div.row.apart', h('h3.whole', nameOf(path)), h('span.muted.num', () => (size.value >= 0 ? bytes(size.value) : ''))),
    h('div.row.acts', when(() => !changed.value.on && text.value !== null && whole(), () => button({ title: 'Change it', run: () => { changed.value = { text: text.peek() ?? '', stamp: stat.peek()?.stamp ?? '', on: true } } }, { small: true })),
      button({ title: 'Put it into the message', run: () => { refer.run() } }, { small: true, action: refer }), when(() => !!read.value && whole(), () => button({ title: 'Save it on this computer', run: () => { const r = read.peek(); if (r) saveFile(nameOf(path), [/** @type {BlobPart} */ (r.data)]) } }, { small: true, kind: 'ghost' })),
      when(() => home().renames, () => button({ title: 'Rename', run: () => { naming.value = !naming.peek() } }, { small: true, kind: 'ghost' })), when(() => text.value !== null, () => copyButton(() => text.value ?? ''))),
    outcome(refer), outcome(save), outcome(looks),
    when(() => naming.value, () => taking(form({ action: rename, submit: 'Rename it', cancel: () => { naming.value = false }, ready: () => !!name.value.trim() && name.value.trim() !== nameOf(path), run: () => { rename.run() } }, input({ label: 'New name', value: name, focus: true })))),
    choose(() => (changed.value.on ? 'change' : 'look'), (what) => (what === 'change'
      ? [taking(h('textarea.in.mono.filetext', { 'data-focus': true, 'aria-label': `Text of ${nameOf(path)}`, spellcheck: false, value: () => changed.value.text, oninput: (/** @type {any} */ e) => { changed.value = { ...changed.peek(), text: e.target.value } } })),
        h('div.row.acts', button({ title: 'Save', key: 'Ctrl+Enter', run: () => { store() } }, { kind: 'go', action: save }), button({ title: 'Do not change it', run: () => { changed.value = { text: '', stamp: '', on: false } } }, { kind: 'ghost' }))]
      : show(read, (now) => [() => (whole() ? null : said('', `The file has ${bytes(size.value)}. This is its beginning, ${bytes(MOST)} of it.`)), choose(() => text.value, (all) => {
        if (all === null) return empty('This is no text', 'It can be saved on this computer or put into the message.')
        const lines = all.split('\n'), color = highlighter(languageOfFile(path))
        return [h('pre.code.filecode', { tabindex: 0, 'aria-label': nameOf(path) }, lines.slice(0, LINES).map((l, i) => h('div', h('i', String(i + 1)), h('span', color(l))))), lines.length > LINES ? h('p.help', `${number(lines.length - LINES)} more lines. Change it or save it to see them.`) : null]
      })], { what: 'The file', idle: () => null }))),
  ]
}

/** @type {import('../part.js').Panel} */
export const folderPanel = {
  title: 'Folder', wide: true, about: 'files worktree directory edit cd',
  view: (chat) => h('div.pad.stack', when(() => !!chat.id, () => [place(chat), trees(chat), label('Files')]), browser(chat, chat.about)),
}
