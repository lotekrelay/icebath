// Batches: the agent over a file of prompts, a run for each, and the training data that comes of it.

import { h, when } from '../core/dom.js'
import { computed, effect, signal, untrack } from '../core/signal.js'
import { address } from '../core/router.js'
import { Batch, BatchService } from '../gen/plugins_batch.js'
import { SessionService } from '../gen/sessions.js'
import { act, task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { unpack } from '../link/schema.js'
import { settingsForm } from '../settingsform/form.js'
import { layout, pageHead } from '../shell/layout.js'
import { saveFile } from '../ui/download.js'
import { segments, tabs } from '../ui/fields.js'
import { bytes, money, number, span } from '../ui/format.js'
import { browse, commandButtons, table } from '../ui/list.js'
import { button, code, empty, facts, kv, outcome, show, st } from '../ui/parts.js'
import { batchDialog } from './batchform.js'
import { factRows, jobActions, jobProgress, jobsOf, progressWords, running } from './jobs.js'
import { away, markOf, openMade, time, toConversation, views, wordOf } from './parts.js'
import { compressDialog, training, uploadDialog } from './training.js'

/** @typedef {import('./jobs.js').Job} Job */
/** @typedef {import('../gen/plugins_batch.js').Row} Row */

/** The whole batch a job carries. @param {Job} job */
const batchOf = (job) => unpack(job.record, Batch)

/** @param {import('../shell/registry.js').Visit} visit */
export function batchesPage(visit) {
  const source = jobsOf('batches', 'The batches')
  const add = (/** @type {string} */ dataset = '') => batchDialog({ dataset, done: (name) => openMade(visit, name) })
  const asked = visit.param('new')
  effect(() => { if (asked.value && source.value) untrack(() => { asked.value = ''; queueMicrotask(add) }) })
  return layout({
    head: pageHead({ title: 'Batches', about: 'The agent over a file of prompts', actions: button({ title: 'New batch', key: 'n', run: () => add() }, { kind: 'go' }) }),
    main: views('Batches', visit, () => [
      { value: 'batches', title: 'Batches', count: () => source.value?.jobs.filter(running).length || null, view: () => list(source, visit, add) },
      { value: 'data', title: 'Training data', view: training },
      { value: 'settings', title: 'Settings', view: () => settingsForm({ visit }) },
    ]),
  })
}

/** @param {import('../link/load.js').Source<import('../gen/runner.js').JobsResponse>} source @param {import('../shell/registry.js').Visit} visit @param {() => void} add */
function list(source, visit, add) {
  const work = jobActions('batches')
  return show(source, (now) => browse({
    label: 'Batches', items: () => now().jobs, key: (j) => j.id, chosen: visit.item, focus: true, need: (j) => j.state === 'failed', commands: work.commands,
    row: (j) => [h('b.clip', () => j().title || j().id), st(() => markOf(j().state), () => wordOf(j().state)), h('span.muted.clip', () => progressWords(j()) || j().phase), h('span.muted', away(() => j().started))],
    detail: (j) => detail(j, work, visit),
    empty: () => empty('No batch yet', 'A batch gives the agent one prompt after the other from a file and keeps what it did with each, to measure it or to train a model on it.', button({ title: 'New batch', run: add }, { kind: 'go' })),
  }), { what: 'The batches' })
}

/** @param {() => Job} j @param {ReturnType<typeof jobActions>} work @param {import('../shell/registry.js').Visit} visit */
function detail(j, work, visit) {
  const name = untrack(j).id, part = visit.param('part', 'rows')
  const batch = () => batchOf(j())
  // The rows, the statistics and the log are read again each time a row began or ended.
  const moved = computed(() => { const b = batch(); return [j().state, j().done, b?.running, b?.failed, b?.discarded, b?.batchesDone, b?.compressed].join(' ') })
  const one = load(() => { moved.value; return BatchService.Get({ name }) }, { name: `The batch ${name}` })
  return [
    h('div.dh', h('div.row.apart', h('h2', () => j().title || name, ' ', st(() => markOf(j().state), () => wordOf(j().state))), commandButtons(() => work.commands(j()))), h('p.help', () => batch()?.options?.dataset ?? '')),
    outcome(work.stop), outcome(work.resume), outcome(work.remove),
    h('div.jobpart', jobProgress(j)),
    facts([['Done', () => number(batch()?.done ?? 0)], ['Failed', () => number(batch()?.failed ?? 0)], ['Left out', () => number(batch()?.discarded ?? 0)], ['Running', () => number(batch()?.running ?? 0)], ['Cost', () => money(batch()?.usage?.cost ?? 0)], ['Started', time(() => j().started)], ['Ended', () => (j().ended ? h('span', time(() => j().ended)) : 'Not yet')]]),
    h('div.innertabs', tabs({ label: 'About the batch', value: part, options: () => [
      { value: 'rows', title: 'Rows', count: () => (batch()?.total ? number(batch()?.total ?? 0) : null), view: () => rows(name, moved) },
      { value: 'data', title: 'Trajectories', view: () => results(name, batch) },
      { value: 'numbers', title: 'Numbers', view: () => numbers(one) },
      { value: 'log', title: 'Log', view: () => show(one, (now) => h('div.pad', () => (now().log.length ? code(now().log.join('\n'), { label: 'Log', class: 'answer' }) : h('p.help', 'The log is empty.'))), { what: 'The log' }) },
      { value: 'options', title: 'Options', view: () => h('div.pad', kv(() => [...factRows(j(), ['completed', 'discarded', 'failed', 'running', 'skipped']), ['Instructions', batch()?.options?.instructions ?? ''], ['Rows need reasoning', batch()?.options?.requireReasoning ? 'Yes' : 'No'], ['Tries for a failed row', String(1 + (batch()?.options?.retries ?? 0))], ['Longest row', batch()?.options?.rowTimeout ? span((batch()?.options?.rowTimeout ?? 0) * 1000) : 'No limit'], ['May change without asking', batch()?.options?.writable.join(', ') ?? '']])) },
    ] })),
  ]
}

const PAGE = 200
const rowStates = ['running', 'done', 'discarded', 'failed', 'stopped']

/** @param {string} name @param {{ value: string }} moved */
function rows(name, moved) {
  const which = signal(''), offset = signal(0)
  effect(() => { which.value; untrack(() => { offset.value = 0 }) })
  const list = load(() => { moved.value; return BatchService.Rows({ name, state: which.value, offset: offset.value, limit: PAGE }) }, { name: 'The rows', every: 5000 })
  const total = () => list.value?.total ?? 0
  const go = (/** @type {Row} */ r) => { if (r.session) toConversation(r.session) }
  return h('div', h('div.set-h.flat', segments({ label: 'Which rows', value: which, options: [{ value: '', title: 'All' }, ...rowStates.map((s) => ({ value: s, title: s[0].toUpperCase() + s.slice(1) }))] }), h('span.grow'), h('span.muted.num.count', () => (total() ? `${number(offset.value + 1)} to ${number(Math.min(total(), offset.value + PAGE))} of ${number(total())}` : '')),
    when(() => total() > PAGE, () => h('div.row', button({ title: 'Earlier rows', run: () => { offset.update((n) => Math.max(0, n - PAGE)) } }, { small: true, disabled: () => offset.value === 0 }), button({ title: 'Later rows', run: () => { offset.update((n) => n + PAGE) } }, { small: true, disabled: () => offset.value + PAGE >= total() })))),
  show(list, (now) => table({
    label: 'Rows', items: () => now().rows, key: (r) => String(r.index), open: go,
    columns: [
      { title: 'Row', right: true, width: '64px', cell: (r) => () => String(r().index + 1) }, { title: 'State', width: '130px', cell: (r) => st(() => markOf(r().state), () => wordOf(r().state)) },
      { title: 'Prompt', class: 'desc', cell: (r) => () => [r().prompt, r().error ? h('div.rowerror', r().error) : null] }, { title: 'Tools', right: true, wide: true, cell: (r) => () => (r().toolCalls ? number(r().toolCalls) : '') },
      { title: 'Tries', right: true, wide: true, cell: (r) => () => String(r().attempts || '') }, { title: 'Took', right: true, wide: true, cell: (r) => () => (r().started && r().ended ? span(/** @type {Date} */ (r().ended).getTime() - /** @type {Date} */ (r().started).getTime()) : '') },
      { title: 'Cost', right: true, wide: true, cell: (r) => () => (r().usage?.cost ? money(r().usage?.cost ?? 0) : '') }, { title: 'Run', right: true, cell: (r) => () => (r().run ? h('a', { href: address('runs', r().run), tabindex: -1 }, 'Show') : '') },
    ],
    empty: () => h('p.help.none', which.peek() ? `No row is ${which.peek()}.` : 'No row has begun yet.'),
  }), { what: 'The rows' }))
}

/** What the batch made, and the ways to take it elsewhere. @param {string} name @param {() => Batch | null} batch */
function results(name, batch) {
  const all = act('Find the rows', () => BatchService.Rows({ name, state: 'done', limit: 100_000 }), (a) => { sessions = a.rows.map((r) => r.session).filter(Boolean); return sessions.length ? did() : failed('No row is done yet.') })
  /** @type {string[]} */
  let sessions = []
  const save = savingRows(() => sessions)
  return h('div.pad.stackish',
    kv(() => [['Folder', batch()?.folder ?? ''], ['Trajectories', batch()?.trajectories || 'They are put together once the batch ended'], ['Compressed', batch()?.compressed ?? ''], ['Compression', batch()?.compression ?? '']]),
    outcome(all), outcome(save), () => (save.pending.value ? h('p.help', st('run', `${bytes(save.progress.value?.size ?? 0)} read`)) : null),
    h('div.row.acts', button({ title: 'Save them to this computer', run: async () => { if ((await all.run()).tone !== 'bad') save.run(name) } }, { action: save }),
      when(() => !!batch()?.trajectories, () => [button({ title: 'Compress', run: () => compressDialog(batch()?.trajectories ?? '') }), button({ title: 'Upload', run: () => uploadDialog(batch()?.compressed || batch()?.trajectories || '') })])),
    h('p.help', 'Saving gives each row that is done as a trajectory. The files on the server stay where they are.'))
}

/** The conversations of some rows as trajectories on the person's computer. The server ends each file with its size. @param {() => string[]} sessions */
function savingRows(sessions) {
  /** @type {{ name: string, chunks: Uint8Array[] }[]} */
  let files = []
  let size = 0
  return task('Save the trajectories', (/** @type {string} */ _) => { files = []; size = 0; return SessionService.Save({ format: 'trajectory', output: '-', filter: { ids: sessions(), includeHidden: true, includeChildren: true, includeArchived: true } }) }, {
    progress: (/** @type {{ size: number } | undefined} */ _, m) => { if (m.data.length) { if (files.at(-1)?.name !== m.file) files.push({ name: m.file, chunks: [] }); files.at(-1)?.chunks.push(m.data); size += m.data.length } return { size } },
    outcome: (m, name) => {
      if (!m.done) return null
      if (m.failed) return failed(m.line)
      if (!files.length) return failed(m.line || 'The server gave no file.')
      saveFile(files.length === 1 ? files[0].name : `${name}.jsonl`, files.flatMap((f) => /** @type {BlobPart[]} */ (f.chunks)), 'application/x-ndjson')
      return did(`${number(sessions().length)} ${sessions().length === 1 ? 'trajectory is' : 'trajectories are'} saved.`, { detail: m.line })
    },
  })
}

/** @param {import('../link/load.js').Source<import('../gen/plugins_batch.js').GetResponse>} one */
const numbers = (one) => show(one, (now) => () => {
  const s = now().statistics
  if (!s) return h('p.help.pad', 'There are no numbers before the first row is done.')
  return h('div', h('div.pad', kv([['Answers', number(s.assistantTurns)], ['With reasoning', number(s.withReasoning)], ['Without', number(s.withoutReasoning)], ['Left out for that', number(s.discarded)], ['Took', span(s.durationSeconds * 1000)],
    ['Tokens', s.usage ? `${number(s.usage.input)} in, ${number(s.usage.output)} out, ${number(s.usage.cacheRead)} from the cache, ${number(s.usage.reasoning)} of reasoning` : ''], ['Calls of the model', s.usage ? number(s.usage.apiCalls) : ''], ['Cost', s.usage ? money(s.usage.cost) : '']])),
  s.tools.length ? table({ label: 'Tools', items: () => now().statistics?.tools ?? [], key: (t) => t.name, columns: [{ title: 'Tool', class: 'name', cell: (t) => () => t().name }, { title: 'Calls', right: true, cell: (t) => () => number(t().count) }, { title: 'Worked', right: true, cell: (t) => () => `${number(Math.round(t().successRate))}%` }, { title: 'Failed', right: true, cell: (t) => () => number(t().failure) }] }) : h('p.help.pad', 'No tool was used.'))
}, { what: 'The numbers' })
