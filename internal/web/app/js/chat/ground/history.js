// The person's messages, to read from or go back to one, and the checkpoints: what changed in the files since one was saved, and bringing it back. What
// a restore would do is told from the server's own difference before it happens, and what it did from the server's answer.

import { choose, each, h, when } from '../../core/dom.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { ConfigService } from '../../gen/config.js'
import { CheckpointService } from '../../gen/plugins_checkpoints.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { WorkspaceService } from '../../gen/plugins_workspace.js'
import { SessionService } from '../../gen/sessions.js'
import { DiffLineKind, ToolViewKind } from '../../gen/tools.js'
import { act } from '../../link/act.js'
import { ask } from '../../link/desk.js'
import { load } from '../../link/load.js'
import { did, note, partly } from '../../link/outcome.js'
import { search, tabs } from '../../ui/fields.js'
import { ago, bytes, moment, number, when as clockTime } from '../../ui/format.js'
import { button, copyButton, empty, kv, label, note as said, outcome, show, st } from '../../ui/parts.js'
import { block } from '../part.js'
import { promptOf } from '../ids.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../core/dom.js').Child} Child */
/** @typedef {import('../../gen/plugins_checkpoints.js').Checkpoint} Checkpoint */
/** @typedef {{ path: string, lines: import('../../gen/tools.js').DiffLine[], added: number, removed: number, fresh: boolean, gone: boolean }} Change A file that differs. fresh: it did not exist then. gone: it exists no more. */

const ENABLED = 'tools.checkpoints.enabled'
/** How many lines of a difference are drawn at a time. */
const MOST = 2000
/** What is true of every restore, and said before it. */
const KEPT = 'The files as they are now are saved as a new checkpoint first, so you can undo this. Files too large for a checkpoint, unreadable ones and repositories inside the project were never saved, so they stay as they are.'

/** Whether the panel was opened for the list of checkpoints, also as /rollback says it. @param {string} about */
const SAVED = (about) => /^(checkpoints|list|ls)$/i.test(about.trim())
/** @param {number} n @param {string} one @param {string} [many] */
const count = (n, one, many = `${one}s`) => `${number(n)} ${n === 1 ? one : many}`
/** @param {string[]} all @param {number} [most] */
const listing = (all, most = 6) => (all.length <= most ? all.join(', ') : `${all.slice(0, most).join(', ')} and ${number(all.length - most)} more`)

/** The path in a "diff --git a/x b/x" line. Git quotes a name with special characters, and both names are the same, since a checkpoint follows no renames. @param {string} line */
function pathOf(line) {
  const names = line.slice('diff --git '.length)
  const quoted = /^"((?:[^"\\]|\\.)*)"/.exec(names)
  if (!quoted) return names.slice(0, Math.floor(names.length / 2)).replace(/^a\//, '')
  // Bytes above ASCII are written as octal escapes.
  const raw = quoted[1].replace(/\\([0-7]{3})|\\(.)/g, (_, octal, one) => (octal ? String.fromCharCode(parseInt(octal, 8)) : /** @type {Record<string, string>} */ ({ n: '\n', t: '\t', r: '\r' })[one] ?? one))
  let text = raw
  try { text = new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(raw, (c) => c.charCodeAt(0))) } catch { /* It was no UTF-8, so it shows as it is. */ }
  return text.replace(/^a\//, '')
}

/** A difference by its files. The server says of each line whether it is a header, which the text of a file cannot pass for. @param {import('../../gen/plugins_checkpoints.js').DiffResponse} d @returns {Change[]} */
export function changesOf(d) {
  const lines = d.lines.length ? d.lines : d.diff.replace(/\n$/, '').split('\n').filter(Boolean).map((text) => ({ kind: DiffLineKind.HEADER, text }))
  /** @type {Change[]} */
  const all = []
  for (const line of lines) {
    const header = line.kind === DiffLineKind.HEADER
    if (header && line.text.startsWith('diff --git ')) all.push({ path: pathOf(line.text), lines: [], added: 0, removed: 0, fresh: false, gone: false })
    const now = all.at(-1)
    if (!now) continue
    if (line.kind === DiffLineKind.ADDED) now.added++
    if (line.kind === DiffLineKind.REMOVED) now.removed++
    if (header && line.text.startsWith('new file mode')) now.fresh = true
    if (header && line.text.startsWith('deleted file mode')) now.gone = true
    if (!header) now.lines.push(line)
  }
  return all
}

/** The lines of one file's change. @param {import('../../gen/tools.js').DiffLine[]} lines @param {string} name */
export function patch(lines, name) {
  let a = 0, b = 0
  const most = signal(MOST)
  /** @type {Node[]} */
  const drawn = []
  // A line is drawn once, and more of them come when the person asks.
  const draw = (/** @type {import('../../gen/tools.js').DiffLine} */ l) => {
    switch (l.kind) {
      case DiffLineKind.HUNK: { const at = /@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@ ?(.*)/.exec(l.text); a = Number(at?.[1] ?? 1); b = Number(at?.[2] ?? 1); return h('div.hunk', at?.[3] || `Line ${b}`) }
      case DiffLineKind.ADDED: return h('div.a', h('i'), h('i', b++), h('b', '+'), h('span', l.text.slice(1) || ' '))
      case DiffLineKind.REMOVED: return h('div.d', h('i', a++), h('i'), h('b', '−'), h('span', l.text.slice(1) || ' '))
      case DiffLineKind.CONTEXT: return h('div', h('i', a++), h('i', b++), h('b', ' '), h('span', l.text.slice(1) || ' '))
    }
    return h('div.hunk', l.text)
  }
  const shown = () => { while (drawn.length < Math.min(most.value, lines.length)) drawn.push(/** @type {Node} */ (draw(lines[drawn.length]))); return [...drawn] }
  return [h('div.diff', { tabindex: 0, 'aria-label': name }, shown), () => (most.value < lines.length ? h('div.row', button({ title: `Show more of the ${number(lines.length)} lines`, run: () => { most.value += MOST } }, { small: true, kind: 'ghost' })) : null)]
}

/** The files the agent changed in this conversation, from what its edits said. @param {Chat} chat */
const edited = (chat) => computed(() => {
  /** @type {Map<string, { path: string, added: number, removed: number }>} */
  const all = new Map()
  for (const e of chat.now.entries.value) for (const m of e.results) {
    if (!m || m.failed || m.result?.kind !== ToolViewKind.DIFF) continue
    let path = ''
    for (const l of m.result.diff) {
      if (l.kind === DiffLineKind.HEADER) {
        const at = /^(?:\+\+\+|---) (?:[ab]\/)?(.+?)\t?$/.exec(l.text)
        if (at && at[1] !== '/dev/null') path = at[1]
      }
      if (!path) continue
      const one = all.get(path) ?? { path, added: 0, removed: 0 }
      if (l.kind === DiffLineKind.ADDED) one.added++
      if (l.kind === DiffLineKind.REMOVED) one.removed++
      all.set(path, one)
    }
  }
  return [...all.values()]
})

/** The files changed, in the column on the right. @param {Chat} chat @returns {Child} */
export function filesBlock(chat) {
  const files = edited(chat)
  const visit = load(() => { void chat.now.busy.value; return chat.id && files.value.length ? AgentService.Visit({ sessionId: chat.id, profile: chat.profile }) : null }, { name: 'The changed files' })
  effect(() => { visit.states.value })
  const total = (/** @type {'added' | 'removed'} */ k) => files.value.reduce((n, f) => n + f[k], 0)
  return when(() => files.value.length > 0, () => block('Files changed', [h('span.up', () => `+${number(visit.value?.linesAdded || total('added'))}`), h('span.down', () => `−${number(visit.value?.linesRemoved || total('removed'))}`)],
    each(() => files.value.slice(0, 8), (f) => f.path, (f) => h('button.file', { type: 'button', title: () => f.value.path, onclick: () => chat.show('folder', f.peek().path) }, h('span.clip.grow.tail', () => h('bdi', f.value.path)), h('span.up', () => `+${f.value.added}`), h('span.down', () => `−${f.value.removed}`))),
    () => (files.value.length > 8 ? h('p.help', `and ${number(files.value.length - 8)} more`) : null),
    h('div.row.acts', button({ title: 'Review changes', run: () => chat.show('history', 'checkpoints') }, { small: true }))))
}

/** @typedef {{ all: import('../../gen/sessions.js').TimelineEntry[], prompts: import('../../gen/sessions.js').Prompt[] }} Said */

/** The person's messages with the ones the model can still go back to. @param {Chat} chat */
const messages = (chat) => load(async (call) => {
  void [chat.now.entries.value.length, chat.now.busy.value]
  const { id, profile } = chat
  let all = /** @type {import('../../gen/sessions.js').TimelineEntry[]} */ ([])
  if (!id) return { all, prompts: /** @type {import('../../gen/sessions.js').Prompt[]} */ ([]) }
  for (let after = 0, more = true; more;) {
    const page = await call(SessionService.Timeline({ id, profile, after }))
    all = [...all, ...page.entries.filter((e) => !e.summary)]
    more = page.more && page.next > after
    after = page.next
  }
  return { all, prompts: (await call(SessionService.Prompts({ id, profile, limit: all.length + 1 }))).prompts }
}, { name: 'Your messages' })

/** @param {Chat} chat */
function yours(chat) {
  const source = messages(chat), query = signal('')
  /** Goes back to a message: its text comes into the field, and nothing goes before the person sends it. @param {import('../../gen/sessions.js').Prompt} p @param {number} later */
  async function back(p, later) {
    const goes = later ? `the message, its reply and everything after it leave the conversation, ${count(later, 'later message')} of yours included` : 'the message and its reply leave the conversation'
    const yes = await ask({ title: `Go back to the message of ${moment(p.time)}?`, yes: 'Go back',
      text: `Its text returns to the message field for you to change. Once you send it, ${goes}.\n\nNothing goes before you send. Files the agent changed stay as they are. The checkpoints can bring them back.${p.media ? '\n\nThe images that went with the message do not come back. Attach them again.' : ''}` })
    if (yes) { chat.hide(); chat.write(p.text, { edits: p.id }) }
  }
  return h('div.pad.stack', show(source, (/** @type {() => Said} */ now) => {
    const rows = computed(() => { const words = query.value.toLowerCase(); return now().all.map((e, i) => ({ e, later: now().all.length - 1 - i })).filter(({ e }) => e.preview.toLowerCase().includes(words)).reverse() })
    // /rewind N and /history N name a message of the person by its number in this session, from the oldest.
    const asked = computed(() => Number(/^message (\d+)$/.exec(chat.about.value)?.[1] ?? 0))
    const meant = computed(() => (asked.value ? now().all.filter((e) => e.sessionId === chat.id)[asked.value - 1]?.message ?? -1 : 0))
    effect(() => { const id = meant.value; if (id > 0) requestAnimationFrame(() => { const el = document.querySelector(`.said-line[data-message="${id}"]`); el?.scrollIntoView({ block: 'center' }); /** @type {HTMLElement | null | undefined} */ (el?.querySelector('button'))?.focus({ preventScroll: true }) }) })
    return [() => (meant.value < 0 ? said('warn', `There is no message ${asked.value} of yours in this conversation.`) : null), when(() => now().all.length > 8, () => search({ value: query, label: 'Find a message of yours' })),
      h('div.said-list', { 'data-focus': true }, each(() => rows.value, (r) => r.e.message, (r) => {
        const e = () => r.value.e
        const prompt = () => promptOf(now().prompts, /** @type {any} */ ({ id: e().message, time: e().time }))
        const why = () => (!prompt() ? 'It was summarized, so the conversation cannot go back to it. Branch from it to go on from there.' : chat.busy() ? 'A reply runs. Stop it first.' : chat.mine() !== true ? 'Another window writes in this conversation.' : '')
        return h('section.said-line', { data: { message: () => String(e().message) }, class: { meant: () => meant.value === e().message } }, h('div.row.apart', h('span.muted.num', { title: () => moment(e().time) }, () => clockTime(e().time)), () => (prompt() ? null : st('off', 'summarized'))), h('p.prose', () => prompt()?.text.slice(0, 600) || e().preview),
          h('div.row.acts', button({ title: 'Show it', run: () => { chat.hide(); queueMicrotask(() => chat.open({ id: chat.id, profile: chat.profile, message: e().message })) } }, { small: true }),
            button({ title: 'Go back to it', run: () => { const p = untrack(prompt); if (p) back(p, r.peek().later) } }, { small: true, disabled: () => !!why() }),
            button({ title: 'Branch before it', run: () => { chat.branches.run({ before: e().message, draft: untrack(prompt)?.text ?? e().preview }) } }, { small: true, kind: 'ghost', action: chat.branches }), copyButton(() => prompt()?.text ?? e().preview)),
          () => (why() ? h('p.help', why()) : null))
      }, () => (query.value ? h('p.help', 'None of your messages has that.') : empty('No messages of yours yet', 'What you send shows here, and you can go back to any of it.')))), outcome(chat.branches)]
  }, { what: 'Your messages' }))
}

/** @param {Change} f */
const fateOf = (f) => (f.fresh ? `${f.path} did not exist then, so it is deleted.` : f.gone ? `${f.path} was deleted since then, so it comes back.` : `${f.path} goes back to how it was then.`)
/** @param {Change[]} all */
function fatesOf(all) {
  const back = all.filter((f) => !f.fresh).map((f) => f.path), gone = all.filter((f) => f.fresh).map((f) => f.path)
  return [back.length ? `Back to how they were: ${listing(back)}.` : '', gone.length ? `Deleted, because they did not exist then: ${listing(gone)}.` : ''].filter(Boolean).join('\n')
}

/** What a restore did and what it left alone. @param {import('../../gen/plugins_checkpoints.js').RestoreResponse} r */
function restoredBy(r) {
  /** @type {[string, string[]][]} */
  const parts = [['Deleted', r.deleted], ['Kept with your changes', r.keptEdits], ['Left alone, too large or unreadable', r.keptOversize], ['Could not be deleted', r.failedDeletes], ['Left alone, behind a link or a mount', r.linked]]
  const detail = parts.filter(([, files]) => files.length).map(([what, files]) => `${what}: ${listing(files)}.`)
  if (!r.safety) return note('Nothing was restored. The files already are as they were, or they have to stay as they are.', { detail })
  detail.push(`Checkpoint ${r.safety} holds the files as they were before this.`)
  const back = r.restored.filter((f) => !r.deleted.includes(f))
  const files = back.length ? back : r.file && !r.deleted.length ? [r.file] : []
  const words = files.length ? `Restored ${listing(files)} to checkpoint ${r.restoredTo}.` : `Restored checkpoint ${r.restoredTo}.`
  return r.failedDeletes.length || r.keptEdits.length ? partly(words, { detail }) : did(words, { detail })
}

/** @param {Chat} chat */
const saved = (chat) => load(() => { void [chat.now.busy.value, chat.now.state.value?.directory]; return chat.id ? CheckpointService.List({ sessionId: chat.id, profile: chat.profile }) : null }, { name: 'The checkpoints' })

/** Why a folder gets no checkpoints, empty when it does. The server leaves the home folder and the root out and does not say so in its answer.
 * @param {string} directory @param {string} home */
const tooBroad = (directory, home) => (directory && (directory === home || directory === '/') ? `${directory === '/' ? 'The root of the computer' : 'Your home folder'} is too large for checkpoints. A conversation that works in a folder of a project gets them.` : '')

/** @param {Chat} chat */
function checkpoints(chat) {
  const source = saved(chat)
  const home = load(() => (chat.id ? WorkspaceService.Where({ scope: { profile: chat.profile, sessionId: chat.id, folder: '' } }) : null), { name: 'The home folder' })
  effect(() => { home.states.value })
  const on = act('Turn checkpoints on', (/** @type {string} */ profile) => ConfigService.Set({ key: ENABLED, value: 'true', profile }), (a) => { source.reload(); return did(a.note) })
  return h('div.pad.stack', show(source, (now) => choose(() => (!now().enabled ? 'off' : now().checkpoints.length ? 'some' : 'none'), (what) => {
    if (what === 'off') return [empty('Checkpoints are off', `With checkpoints, the server saves the files of the project before the agent changes them, and you can bring any of it back. This turns them on for the profile ${now().profile}.`, button({ title: 'Turn them on', run: () => { on.run(now().profile) } }, { kind: 'go', action: on, focus: true })), outcome(on)]
    if (what === 'none') return [choose(() => now().refusal || tooBroad(now().directory, home.value?.home ?? '') || `The server saves one before the agent changes files in ${now().directory}.`, (why) => empty('No checkpoints yet', why)), storageButton(chat)]
    return [() => (now().refusal ? said('warn', now().refusal) : null), h('p.help', 'The files of ', h('code', () => now().directory), ' as they were before each change of the agent.'),
      h('div.points', { 'data-rows': '', 'data-focus': true }, each(() => now().checkpoints, (c) => c.hash, (c) => h('button.point', { type: 'button', 'data-row': '', tabindex: -1, onclick: () => chat.show('history', `checkpoint ${c.peek().hash}`) },
        h('span.num.muted', { title: () => moment(c.value.when) }, () => clockTime(c.value.when)), h('span.reason', () => c.value.reason), () => (c.value.files ? h('span.num', h('span.muted', `${count(c.value.files, 'file')} `), h('span.up', `+${c.value.insertions}`), ' ', h('span.down', `−${c.value.deletions}`)) : h('span'))))), storageButton(chat)]
  }), { what: 'The checkpoints', idle: () => empty('No checkpoints yet', 'The conversation has not started.') }))
}
/** @param {Chat} chat */
const storageButton = (chat) => h('div.row', button({ title: 'Room they take', run: () => chat.show('history', 'storage') }, { small: true, kind: 'ghost' }))

/** The checkpoint an argument of /rollback names: "diff 2", "2" or "1a2b3c4d docs/a.md". @param {string} argument @param {Checkpoint[]} all */
function named(argument, all) {
  const [first = '', ...rest] = argument.split(/\s+/).filter((w) => w && !w.startsWith('--'))
  const [ref, file] = first.toLowerCase() === 'diff' ? [rest[0] ?? '', ''] : [first, rest.join(' ')]
  const n = /^[1-9]\d*$/.test(ref) ? Number(ref) : 0
  const found = all.find((c) => ref && c.hash.startsWith(ref.toLowerCase())) ?? (n && n <= all.length ? all[n - 1] : !ref ? all.at(-1) : undefined)
  return { found, file, ref }
}

/** What changed since one checkpoint, file by file, and bringing it back. @param {Chat} chat @param {string} argument */
function point(chat, argument) {
  const list = saved(chat)
  return show(list, (now) => {
    // A restore saves a checkpoint and gives the others new numbers, so it stays on the one it was opened for.
    const { found, file, ref } = untrack(() => named(argument, now().checkpoints))
    if (!found) return h('div.pad.stack', said('warn', ref ? `There is no checkpoint ${ref} of this project.` : 'This project has no checkpoints yet.'), h('div.row', button({ title: 'The checkpoints there are', run: () => { chat.about.value = 'checkpoints' } })))
    return since(chat, found, file, () => list.reload())
  }, { what: 'The checkpoints' })
}

/** @param {Chat} chat @param {Checkpoint} c @param {string} file @param {() => void} again */
function since(chat, c, file, again) {
  const source = load(() => { void chat.now.busy.value; return CheckpointService.Diff({ sessionId: chat.id, profile: chat.profile, checkpoint: c.hash }) }, { name: 'What changed since the checkpoint' })
  const open = signal(file)
  /** What the last restore did, for undoing it. */
  const last = signal(/** @type {{ safety: string, file: string } | null} */ (null))
  const restore = act('Restore files', (/** @type {{ to: string, file: string, all: boolean, title: string, text: string }} */ r) => CheckpointService.Restore({ sessionId: chat.id, profile: chat.profile, checkpoint: r.to, file: r.file, all: r.all }), (a) => {
    last.value = a.safety ? { safety: a.safety, file: a.file } : last.peek()
    source.reload()
    again()
    return restoredBy(a)
  }, { confirm: (r) => ({ title: r.title, text: `${r.text}\n\n${KEPT}`, yes: 'Restore', danger: true }) })
  const busy = () => chat.busy()
  return h('div.pad.stack', h('div', h('h3', c.reason), h('p.help', `${moment(c.when)}, checkpoint `, h('code', c.short), '. What changed since then:')), outcome(restore),
    () => (last.value ? h('div.row', button({ title: 'Undo the restore', run: () => { const l = last.peek(); if (l) restore.run({ to: l.safety, file: l.file, all: !l.file, title: 'Undo the restore?', text: 'The files go back to how they were right before it.' }) } }, { action: restore, disabled: busy })) : null),
    show(source, (now) => {
      const all = computed(() => changesOf(now()))
      return [
        when(() => all.value.length > 0, () => [
          h('div.row.acts', button({ title: 'Restore everything', run: () => { restore.run({ to: c.hash, file: '', all: false, title: 'Restore the project?', text: `${fatesOf(untrack(() => all.value))}\n\nFiles that you changed yourself stay as they are.` }) } }, { action: restore, disabled: busy }),
            button({ title: 'Also what I changed', run: () => { restore.run({ to: c.hash, file: '', all: true, title: 'Restore the project and your own changes?', text: `${fatesOf(untrack(() => all.value))}\n\nThis includes files that you changed yourself.` }) } }, { kind: 'no', action: restore, disabled: busy })),
          () => (busy() ? h('p.help', 'A reply runs and may change the same files. Stop it first.') : null)]),
        h('div.changes', { 'data-focus': true }, each(() => all.value, (f) => f.path, (f) => h('section.change',
          h('button.file', { type: 'button', 'aria-expanded': () => String(open.value === f.value.path), onclick: () => { open.value = open.peek() === f.peek().path ? '' : f.peek().path } }, h('span.grow.whole', () => f.value.path), () => (f.value.fresh ? h('span.tag', 'new') : f.value.gone ? h('span.tag', 'deleted') : null), h('span.up', () => `+${f.value.added}`), h('span.down', () => `−${f.value.removed}`)),
          when(() => open.value === f.value.path, () => [() => (f.value.added + f.value.removed ? patch(f.value.lines, `Changes of ${f.value.path}`) : h('p.help', 'This file has no lines to compare. It is binary, empty, or only its permissions changed.')),
            h('div.row.acts', button({ title: 'Restore this file', run: () => { const one = f.peek(); restore.run({ to: c.hash, file: one.path, all: false, title: `Restore ${one.path.split('/').pop()}?`, text: `${fateOf(one)} Every change since then goes, yours included.` }) } }, { small: true, kind: 'no', action: restore, disabled: busy }))])), () => empty('Nothing changed', 'The files are as they were at this checkpoint.'))),
      ]
    }, { what: 'What changed since the checkpoint' }))
}

/** How much room the checkpoints of the profile take, and clearing out. @param {Chat} chat */
function storage(chat) {
  const status = load(() => CheckpointService.Status({ profile: chat.profile }), { name: 'The checkpoint store' })
  const confirmed = signal(/** @type {string[]} */ ([]))
  const trial = load(() => CheckpointService.Prune({ profile: chat.profile, confirmed: confirmed.value, dryRun: true }), { name: 'What clearing out would delete' })
  const again = () => { confirmed.value = []; status.reload(); trial.reload() }
  /** @param {import('../../gen/plugins_checkpoints.js').PruneResponse} p */
  const goes = (p) => [p.deleted.length ? `Every checkpoint of these goes:\n${p.deleted.map((d) => d.workdir).join('\n')}` : '', p.over ? `The store is ${bytes(p.over)} over its limit, so the oldest checkpoints of the other projects go until it fits.` : ''].filter(Boolean).join('\n')
  const prune = act('Clear out checkpoints', (/** @type {string} */ _text) => CheckpointService.Prune({ profile: chat.profile, confirmed: confirmed.peek() }), (a) => {
    again()
    const words = `Freed ${bytes(a.freed)}. ${count(a.deleted.length, 'project')} cleared out.`, detail = a.deleted.map((d) => d.workdir)
    return a.errors ? partly(words, { detail, next: `${count(a.errors, 'deletion')} failed. The log of the server says why.` }) : did(words, { detail })
  }, { confirm: (text) => ({ title: 'Clear out old checkpoints?', text, yes: 'Clear out', danger: true }) })
  const clear = act('Delete every checkpoint', (/** @type {string} */ _size) => CheckpointService.Clear({ profile: chat.profile }), (a) => { again(); return did(`Freed ${bytes(a.freed)}.`) }, {
    confirm: (size) => ({ title: 'Delete every checkpoint?', text: `All ${size} of checkpoints of this profile go, for every project. No file can be restored from them afterwards, and this cannot be undone.`, yes: 'Delete all', danger: true }) })
  return h('div.pad.stack', show(status, (now) => [
    () => (now().footprint ? said('warn', now().footprint) : null),
    kv(() => [['Takes', now().exists ? bytes(now().totalBytes) : 'Nothing is stored yet'], ['Folder', h('code', now().base)], ['Profile', now().profile]]),
    when(() => now().projects.length > 0, () => [label('Projects'), h('div', each(() => now().projects, (p) => p.hash, (p) => h('div.line', h('code.whole', () => p.value.workdir), h('div.row', () => (p.value.exists ? null : st('warn', 'its folder is gone')), h('span.muted', () => `${count(p.value.commits, 'checkpoint')}, the last ${ago(p.value.touched)}`)))))]),
    label('Clearing out'), show(trial, (t) => [
      h('p.help', () => `It deletes the checkpoints of projects ${t().retentionDays ? `with none saved for ${count(t().retentionDays, 'day')}` : 'of no age'}${t().maxSizeMb ? `, and the oldest of the rest until all take at most ${bytes(t().maxSizeMb * 1048576)}` : ''}. The newest checkpoint of each project that is left stays.`),
      h('p.pre', () => goes(t()) || 'Nothing goes right now.'),
      when(() => t().missing.length + confirmed.value.length > 0, () => [h('p.help', 'A folder also looks gone while its drive, network share or VPN is disconnected. Tick only those that are gone for good.'),
        h('div.opts', each(() => [...t().missing, ...t().deleted.filter((d) => confirmed.value.includes(d.hash))].sort((a, b) => a.workdir.localeCompare(b.workdir)), (p) => p.hash, (p) => h('button', { type: 'button', role: 'checkbox', 'aria-checked': () => String(confirmed.value.includes(p.value.hash)),
          onclick: () => confirmed.update((all) => (all.includes(p.peek().hash) ? all.filter((x) => x !== p.peek().hash) : [...all, p.peek().hash])) }, h('span', () => count(p.value.commits, 'checkpoint')), h('span.whole', () => p.value.workdir))))]),
      h('div.row.acts', button({ title: 'Clear out old ones', run: () => { prune.run(goes(untrack(t))) } }, { action: prune, disabled: () => trial.busy || !goes(t()) }), button({ title: 'Delete all', run: () => { clear.run(bytes(untrack(now).totalBytes)) } }, { kind: 'no', action: clear, disabled: () => !now().exists })), outcome(prune), outcome(clear),
    ], { what: 'What clearing out would delete' })], { what: 'The checkpoint store' }))
}

/** @type {import('../part.js').Panel} */
export const historyPanel = {
  title: 'History', wide: true, key: 'Alt+H', about: 'rewind undo checkpoints restore rollback messages',
  view(chat) {
    const tab = { get value() { return SAVED(chat.about.value) ? 'checkpoints' : 'messages' }, set value(v) { chat.about.value = v === 'messages' ? '' : v } }
    return choose(() => { const about = chat.about.value; return !about || about === 'messages' || about.startsWith('message ') || SAVED(about) ? 'list' : about }, (about) => {
      if (about === 'storage') return storage(chat)
      if (about !== 'list') return point(chat, about.replace(/^checkpoint /, ''))
      return tabs({ label: 'History', value: tab, options: () => [{ value: 'messages', title: 'Your messages', view: () => yours(chat) }, { value: 'checkpoints', title: 'Checkpoints', view: () => checkpoints(chat) }] })
    })
  },
}
