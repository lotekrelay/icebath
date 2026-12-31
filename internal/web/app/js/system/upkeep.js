// The store of conversations: what it is made of, and the work that keeps it in order. What changes something says first what it found.

import { h, when } from '../core/dom.js'
import { signal } from '../core/signal.js'
import { SessionService, Task, Tone } from '../gen/sessions.js'
import { task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, note as nothing, partly, worked } from '../link/outcome.js'
import { input, segments } from '../ui/fields.js'
import { bytes, number } from '../ui/format.js'
import { settingLink } from '../shell/nav.js'
import { browse, commandButtons } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, facts, meter, note, show, st } from '../ui/parts.js'
import { check, nothingYet, reveal, runView, said, terminalWay } from './common.js'
import { part } from './health.js'

/** @typedef {{ look?: boolean, force?: boolean, backup?: boolean, noVacuum?: boolean, allowPartial?: boolean, mode?: string, path?: string, output?: string, workDir?: string, report?: string, chunkSize?: number, gapSeconds?: number, why?: string }} Work */
/** @typedef {{ id: string, kind: string, name: string, about: string, why: string, yes: string, looks?: boolean, asks?: string, danger?: boolean, options?: string, check?: boolean, only?: boolean }} Job options is the label of its form. only leaves out running it without the form. */

/** @type {Job[]} */
const jobs = [
  { id: 'check', kind: Task.REPAIR, check: true, name: 'Check the database', about: 'Changes nothing', yes: 'Check it', why: 'Opens the database, reads its structure and its search index, and says whether anything is damaged.' },
  { id: 'compact', kind: Task.OPTIMIZE, name: 'Compact the database', about: 'Gives free space back to the disk', yes: 'Compact it', why: 'Merges the search index and rewrites the database file without the space that deleted conversations left in it. Run it after you deleted a lot. Conversations wait to be saved while it runs.' },
  { id: 'index', kind: Task.OPTIMIZE_STORAGE, name: 'Rebuild the search index', about: 'When the search misses messages', yes: 'Rebuild it', looks: true, asks: 'The search finds less until it is over.', options: 'With options', why: 'Builds the index that the search uses again, in a compact form, and then compacts the database. It goes on where an interrupted rebuild stopped, and does nothing while the index is in order.' },
  { id: 'empty', kind: Task.DELETE_EMPTY, name: 'Delete empty conversations', about: 'Ended without a message', yes: 'Delete them', looks: true, danger: true, asks: 'Archived and pinned conversations stay.', why: 'Deletes conversations that ended without a single message. Archived and pinned ones stay.' },
  { id: 'sweep', kind: Task.SWEEP_EMPTY, name: 'Sweep up abandoned ones', about: 'Opened, never used, a day old', yes: 'Sweep them up', looks: true, danger: true, asks: 'Conversations with messages stay.', why: 'Deletes what windows, schedules, boards and subagents opened more than a day ago and never wrote in.' },
  { id: 'orphans', kind: Task.ORPHANS, name: 'Reconnect lost chats', about: 'Conversations without their chat app', yes: 'Reconnect them', looks: true, asks: 'Each conversation gets the chat it was matched with.', options: 'With options', why: 'Finds conversations of chat apps that no longer know which chat they belong to, and gives each the chat of the conversation it continued.' },
  { id: 'titles', kind: Task.RETITLE_SKILLS, name: 'Retitle conversations', about: 'Titles that only name a skill', yes: 'Retitle them', looks: true, asks: 'Titles you chose yourself stay.', why: 'Conversations that opened with a skill can carry the name of the skill as their title. This titles them after what you asked for.' },
  { id: 'markers', kind: Task.BARE_MARKERS, name: 'Clear bare tool markers', about: 'Replies that show only a marker', yes: 'Clear them', looks: true, asks: 'The tool calls and their results stay.', options: 'With options', why: 'Some models saved the marker of a tool call as the text of a reply. This clears that text. The tool calls and their results stay.' },
  { id: 'repair', kind: Task.REPAIR, name: 'Repair the database', about: 'When it does not open cleanly', yes: 'Repair it', asks: 'The database is copied beside itself first. One that another version of icebath made is moved aside, and icebath starts a new one.', options: 'With options', why: 'Repairs the structure of the database and its search index, and keeps every conversation it can read. A database that is in order stays as it is.' },
  { id: 'rescue', kind: Task.RECOVER, name: 'Rescue a damaged database', about: 'When a repair failed', yes: 'Rescue it', options: 'Choose the files', only: true, why: 'Reads a damaged database without changing it and copies every conversation it can read into a new file, with a report. Use it when a repair failed.' },
  { id: 'journal', kind: Task.JOURNAL_MODE, name: 'Switch the journal mode', about: 'For disks that cannot share a log', yes: 'Switch it', asks: 'No other process may have the database open.', options: 'Choose the mode', only: true, why: 'SQLite writes changes to a log beside the database (wal), which is fast, or to a journal it deletes after each change (delete), which also works on network and shared disks.' },
]

/** @type {Record<string, import('./common.js').Mark>} */
const tones = { [Tone.GOOD]: 'ok', [Tone.WARN]: 'warn', [Tone.BAD]: 'fail', [Tone.UNSPECIFIED]: '' }

/** @param {Job} j @param {Work} w */
function request(j, w) {
  const base = { task: /** @type {any} */ (j.kind), force: !!w.force, backup: w.backup !== false, noVacuum: !!w.noVacuum, path: w.path?.trim() ?? '' }
  switch (j.kind) {
    case Task.REPAIR: return { ...base, checkOnly: !!w.look }
    case Task.RECOVER: return { ...base, checkOnly: !!w.look, output: w.look ? '' : w.output?.trim() ?? '', allowPartial: !w.look && !!w.allowPartial, report: w.report?.trim() ?? '', workDir: w.workDir?.trim() ?? '', chunkSize: w.chunkSize ?? 0 }
    case Task.JOURNAL_MODE: return { ...base, mode: w.mode ?? '' }
    case Task.ORPHANS: return { ...base, dryRun: !!w.look, ...(w.gapSeconds === undefined ? {} : { gapSeconds: w.gapSeconds }) }
  }
  return { ...base, dryRun: !!w.look }
}

/** What a dry run says about how to go on is what the buttons do here. @param {string} line */
const withoutOrders = (line) => { const left = (line.match(/[^.]+(\.(?=\s|$)|$)/g) ?? [line]).filter((s) => !/^\s*(Run|Re-run) /.test(s)).join('').trim(); return left.replace(/^Dry run: w/, 'W') }

/** @param {import('../shell/registry.js').Visit} visit */
export function upkeepPart(visit) {
  const stats = load(() => SessionService.Stats({}), { name: 'The store of conversations', topics: ['sessions'] })
  /** What the last look of a piece of work found, which its question says. */
  let found = /** @type {{ lines: string[], unneeded: boolean }} */ ({ lines: [], unneeded: false })
  const last = signal(/** @type {{ id: string, work: Work, held: boolean } | null} */ (null))
  /** @type {import('../link/act.js').Action<[Job, Work], import('./common.js').Going>} */
  const run = task('Look after the store', (/** @type {Job} */ j, /** @type {Work} */ w) => { if (w.look) found = { lines: [], unneeded: false }; last.value = { id: j.id, work: w, held: false }; return SessionService.Maintain(request(j, w)) }, {
    progress: (going, m) => (m.done ? going : said({ ...(going ?? nothingYet()), status: m.line.endsWith('...') ? m.line : going?.status ?? '' }, m.line, tones[m.tone])),
    outcome: (m, j, w) => {
      const line = w.look ? withoutOrders(m.line) : m.line
      if (!m.done) { if (line && !line.endsWith('...')) found.lines.push(line); return null }
      last.value = { id: j.id, work: w, held: m.held }
      if (!w.look || j.check) stats.reload()
      if (m.failed) return failed(line || found.lines.at(-1) || '')
      if (m.unneeded) { found.unneeded = true; return nothing(line || 'There was nothing to do.') }
      const end = line || found.lines.at(-1) || 'It is done.'
      return run.progress.peek()?.lines.some((l) => l.tone === 'warn' || l.tone === 'fail') ? partly(end) : did(end)
    },
    confirm: (j, w) => (w.look ? null : w.force ? { title: `${j.name} anyway?`, text: `${w.why ?? ''}\n\nAnother process that writes to the store may have to wait until this is over.`.trim(), yes: `${j.yes} anyway`, danger: true }
      : j.asks ? { title: `${j.name}?`, text: w.backup === false ? 'No copy of the database is made first, so this cannot be undone if it goes wrong.' : j.asks, yes: j.yes, danger: j.danger || w.backup === false,
        body: () => (j.looks && found.lines.length ? h('ul.sys-plain', found.lines.slice(0, 6).map((l) => h('li', h('span', reveal(l)))), found.lines.length > 6 ? h('li.muted', `and ${number(found.lines.length - 6)} more lines`) : null) : null) } : null),
  })
  /** Runs it, and first looks when it can say what it would do. @param {Job} j @param {Work} [w] */
  const start = async (j, w = {}) => {
    if (j.looks && !w.force) {
      const out = await run.run(j, { ...w, look: true })
      if (!worked(out) || found.unneeded || out.error?.stopped) return
    }
    await run.run(j, w)
  }
  const of = (/** @type {Job} */ j) => last.value?.id === j.id
  const commands = (/** @type {Job} */ j) => [
    ...(j.looks ? [{ title: 'See what it would do', key: 'l', when: () => !run.pending.value, run: () => { run.run(j, { look: true }) } }] : []),
    ...(j.only ? [] : [{ title: j.yes, key: 'u', danger: j.danger, when: () => !run.pending.value, run: () => { start(j, j.check ? { look: true } : {}) } }]),
    ...(j.options ? [{ title: j.options, key: 'o', when: () => !run.pending.value, run: () => optionsDialog(j, (w) => { start(j, w) }) }] : []),
    ...(of(j) && last.value?.held ? [{ title: `${j.yes} anyway`, key: 'f', danger: true, when: () => !run.pending.value, run: () => { run.run(j, { ...last.peek()?.work, look: false, force: true, why: run.outcome.peek()?.said ?? '' }) } }] : []),
  ]
  return [
    h('div.sys-strip', show(stats, (s) => [facts([
      ['Conversations', () => number(s().sessions)], ['Messages', () => number(s().messages)], ['The file', () => bytes(s().bytes)], ['Free inside it', () => (s().freelistCount && s().pageSize ? bytes(/** @type {number} */ (s().freelistCount) * /** @type {number} */ (s().pageSize)) : 'nothing')],
      ['Its log', () => (s().walSizeBytes ? bytes(/** @type {number} */ (s().walSizeBytes)) : s().journalMode)], ['Health', st(() => (s().health?.status === 'ok' && s().health?.state !== 'corrupt' ? 'ok' : 'fail'), () => (s().health?.state === 'corrupt' ? 'damaged' : s().health?.status === 'ok' ? 'in order' : s().health?.detail || 'not in order'))]]),
    when(() => !!s().indexing, () => h('div.pad', h('div.row.apart', st('run', 'The search index is being built'), h('span.muted.num', () => `${s().indexing?.percent}%`)), meter(() => [(s().indexing?.percent ?? 0) / 100], 'The search index', { small: true }))),
    when(() => s().searchTeardownPending, () => note('', 'An older search index still takes space. Rebuilding the index removes it.'))], { what: 'The store of conversations' })),
    h('div.sys-fill', browse({
      label: 'Upkeep', items: () => jobs, key: (j) => j.id, chosen: visit.param('work'), focus: true, commands,
      row: (j) => [h('b', () => j().name), st(() => (!of(j()) ? '' : run.pending.value ? 'run' : run.outcome.value?.tone === 'bad' ? 'fail' : run.outcome.value?.tone === 'warn' ? 'warn' : 'done'), () => (!of(j()) ? '' : run.pending.value ? 'running' : run.outcome.value?.tone === 'bad' ? 'failed' : last.value?.work.look && !j().check ? 'looked' : 'done')), h('span.muted.sys-under', () => j().about)],
      detail: (j) => h('div.scroll', h('div.dh', h('h2', () => j().name), h('p.prose', () => j().why)), commandButtons(() => commands(j())), when(() => of(j()), () => runView(run, { label: j().name })), terminalWay([run]),
        when(() => j().kind === Task.REPAIR || j().kind === Task.RECOVER, () => part('Where it is', h('p.help', h('code', () => stats.value?.path ?? '')))),
        when(() => j().kind === Task.JOURNAL_MODE && !!settingLink('sessions.sqlite.journal_mode'), () => h('p.help.pad', 'The server opens the database with the mode of its settings, so change ', h('a', { href: settingLink('sessions.sqlite.journal_mode') }, 'the setting'), ' too.'))),
    })),
  ]
}

/** What a piece of work can be told. @param {Job} j @param {(w: Work) => void} go */
function optionsDialog(j, go) {
  const backup = signal(true), vacuum = signal(true), partial = signal(false), mode = signal('wal'), path = signal(''), output = signal(''), folder = signal(''), report = signal(''), rows = signal('1000'), gap = signal('900')
  const whole = (/** @type {string} */ v) => /^\d+$/.test(v)
  dialog(j.name, (close) => {
    const copy = check('Copy the database first', 'The copy stays beside the database.', backup)
    const file = input({ label: 'Database file', value: path, help: 'On the server\'s computer. Leave it empty for the store of this server.' })
    /** @type {() => Work} */
    let work = () => ({})
    /** @type {any[]} */
    let fields = []
    let ready = () => true
    switch (j.kind) {
      case Task.OPTIMIZE_STORAGE: fields = [check('Compact the database afterwards', 'Without it the file stays as large as it is, and the rebuild needs less free disk space.', vacuum)]; work = () => ({ noVacuum: !vacuum.peek() }); break
      case Task.ORPHANS: fields = [input({ label: 'Seconds between the two conversations', value: gap, inputmode: 'numeric', focus: true, help: 'How far apart a conversation and the one it continued may be. 0 takes only an exact match.' })]; ready = () => whole(gap.value); work = () => ({ gapSeconds: Number(gap.peek()) }); break
      case Task.BARE_MARKERS: fields = [copy]; work = () => ({ backup: backup.peek() }); break
      case Task.REPAIR: fields = [file, copy]; work = () => ({ path: path.peek(), backup: backup.peek() }); break
      case Task.RECOVER:
        fields = [input({ label: 'Damaged database', value: path, focus: true, help: 'It is only read.' }), input({ label: 'New database', value: output, help: 'A file that does not exist. Leave it empty to only check what is readable.' }), check('Take what is readable although some is not', '', partial),
          input({ label: 'Report', value: report, help: 'Leave it empty to write it beside the new database.' }), input({ label: 'Folder to work in', value: folder, help: 'It needs room for a copy of the damaged database.' }), input({ label: 'Rows at a time', value: rows, inputmode: 'numeric' })]
        ready = () => !!path.value.trim() && whole(rows.value) && Number(rows.value) > 0
        work = () => ({ path: path.peek(), output: output.peek(), look: !output.peek().trim(), allowPartial: partial.peek(), report: report.peek(), workDir: folder.peek(), chunkSize: Number(rows.peek()) })
        break
      case Task.JOURNAL_MODE: fields = [segments({ label: 'Journal mode', value: mode, options: [{ value: 'wal', title: 'A log beside it (wal)' }, { value: 'delete', title: 'A journal for each change (delete)' }] }), file]; work = () => ({ mode: mode.peek(), path: path.peek() }); break
    }
    return h('form.confirm.form', { onsubmit: (/** @type {Event} */ e) => { e.preventDefault(); if (ready()) { close(); go(work()) } } }, h('p.help', j.why), fields,
      h('div.row.acts', button({ title: j.yes, run: () => {} }, { type: 'submit', kind: j.danger ? 'no' : 'go', disabled: () => !ready(), label: () => (j.kind === Task.RECOVER && !output.value.trim() ? 'Check what is readable' : j.yes) }),
        j.kind === Task.REPAIR ? button({ title: 'Only check it', run: () => { close(); go({ ...work(), look: true }) } }) : null, button({ title: 'Cancel', run: close }, { kind: 'ghost' })))
  })
}
