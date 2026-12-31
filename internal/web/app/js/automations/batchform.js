// The form of a new batch: what the server takes for one, with its own choices and what the settings give where nothing is said.

import { h, when } from '../core/dom.js'
import { draft } from '../core/store.js'
import { signal, untrack } from '../core/signal.js'
import { BatchService } from '../gen/plugins_batch.js'
import { WorkspaceService } from '../gen/plugins_workspace.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { follow, press } from '../link/here.js'
import { load } from '../link/load.js'
import { did, failed } from '../link/outcome.js'
import { area, errorOf, file, form, input, segments, select } from '../ui/fields.js'
import { number } from '../ui/format.js'
import { show } from '../ui/parts.js'
import { choicesOf, modelField, toolsets } from './fields.js'
import { followJob } from './jobs.js'
import { linesOf, readingDialog, secondsOf, switchLine, typedSeconds } from './parts.js'
import { terminalWay } from './way.js'

/** @param {{ dataset?: string, done: (name: string) => void }} o */
export function batchDialog({ dataset: given = '', done }) {
  readingDialog('New batch', (close) => {
    const source = load(() => BatchService.StartOptions({}), { name: 'The choices for a batch' })
    return show(source, (offered) => untrack(() => fields(offered, close, given, done)), { what: 'The choices for a batch' })
  }, { wide: true })
}

/** @param {() => import('../gen/plugins_batch.js').StartOptionsResponse} offered @param {() => void} close @param {string} given @param {(name: string) => void} done */
function fields(offered, close, given, done) {
  const kept = (/** @type {string} */ name, /** @type {any} */ value) => draft(`new batch ${name}`, value)
  const where = kept('where', 'path'), path = kept('path', ''), text = kept('text', ''), name = kept('name', ''), upload = signal(/** @type {File | null} */ (null))
  if (given) { where.value = 'path'; path.value = given }
  const distribution = kept('distribution', ''), restricted = kept('restricted', false), sets = kept('toolsets', /** @type {string[]} */ ([])), provider = kept('provider', ''), model = kept('model', ''), effort = kept('effort', ''), speed = kept('speed', '')
  const size = kept('size', ''), workers = kept('workers', ''), turns = kept('turns', ''), samples = kept('samples', ''), limit = kept('limit', ''), retries = kept('retries', ''), reasoning = kept('reasoning', ''), compress = kept('compress', ''), instructions = kept('instructions', ''), prefill = kept('prefill', ''), writable = kept('writable', '')
  const efforts = choicesOf({ picks: 'effort' }, 'The efforts'), speeds = choicesOf({ key: 'batch.speed' }, 'The speeds')
  const defaults = () => offered().defaults
  const usual = (/** @type {number | null | undefined} */ n) => (n ? number(n) : 'As the settings say')
  const whole = (/** @type {import('../core/signal.js').Signal<string>} */ s) => () => (/^\d*$/.test(s.value.trim()) ? '' : 'Give a whole number.')
  const length = () => (secondsOf(limit.value) === null ? 'Give a length of time, such as 90s or 10m.' : '')
  const threeWays = (/** @type {boolean | null | undefined} */ usually) => [{ value: '', title: usually === undefined || usually === null ? 'As the settings say' : `As the settings say (${usually ? 'yes' : 'no'})` }, { value: 'yes', title: 'Yes' }, { value: 'no', title: 'No' }]
  const said = (/** @type {string} */ v) => (v === '' ? null : v === 'yes')

  // Prompts from this computer are put into a file on the server's first.
  const folder = act('Find the folder', () => WorkspaceService.Where({ scope: {} }), (a) => ({ ...did(), subject: a.folder }))
  const write = act('Put the prompts on the server', (/** @type {string} */ to, /** @type {string} */ content) => WorkspaceService.Write({ scope: {}, path: to, text: content }), (a) => ({ ...did(), subject: a.path }))
  const save = act('Start the batch', (/** @type {string} */ dataset) => BatchService.Start({ options: {
    name: name.peek().trim(), dataset, batchSize: Number(size.peek()) || 0, workers: Number(workers.peek()) || 0, distribution: restricted.peek() ? '' : distribution.peek(), restricted: restricted.peek(), toolsets: restricted.peek() ? sets.peek() : [], maxTurns: Number(turns.peek()) || 0,
    provider: provider.peek(), model: model.peek(), effort: effort.peek(), speed: speed.peek(), instructions: instructions.peek(), prefill: prefill.peek().trim(), maxSamples: Number(samples.peek()) || 0, rowTimeout: secondsOf(limit.peek()) ?? 0, retries: retries.peek().trim() === '' ? null : Number(retries.peek()),
    requireReasoning: said(reasoning.peek()), compress: said(compress.peek()), writable: linesOf(writable.peek()),
  } }), (a) => (a.job ? { ...did(`${a.job.title || a.job.id} runs.`), subject: a.job.id } : failed('')))

  /** The file the batch runs on, or nothing when the prompts could not be put on the server. */
  const placed = async () => {
    if (where.peek() === 'path') return path.peek().trim()
    const picked = upload.peek()
    // Reading the file takes a moment. What comes after it still belongs to the press that sent the form, so it stays with that profile.
    const by = press()
    const read = where.peek() === 'file' ? (await picked?.text()) ?? '' : ''
    follow(by)
    const content = where.peek() === 'file' ? read : linesOf(text.peek()).map((prompt) => JSON.stringify({ prompt })).join('\n') + '\n'
    const at = await folder.run()
    if (at.tone === 'bad') return ''
    const called = (where.peek() === 'file' ? picked?.name : name.peek().trim() && `${name.peek().trim()}.jsonl`) || `prompts-${new Date().toISOString().slice(0, 16).replace(/[^0-9]/g, '')}.jsonl`
    const put = await write.run(`${String(at.subject).replace(/\/$/, '')}/${called}`, content)
    return put.tone === 'bad' ? '' : put.subject
  }
  const first = /** @type {any} */ ({
    pending: { get value() { return folder.pending.value || write.pending.value || save.pending.value }, peek: () => folder.pending.peek() || write.pending.peek() || save.pending.peek() },
    outcome: { get value() { return [folder, write].map((a) => a.outcome.value).find((o) => o?.tone === 'bad') ?? save.outcome.value }, peek: () => save.outcome.peek() }, clear() { folder.clear(); write.clear(); save.clear() },
  })
  return h('div.confirm', terminalWay([folder, write], 'You can also give the path of a file that is on the server already.'), form({
    action: first, submit: 'Start it', cancel: close,
    ready: () => (where.value === 'path' ? !!path.value.trim() : where.value === 'file' ? !!upload.value : linesOf(text.value).length > 0) && ![size, workers, turns, samples, retries].some((s) => whole(s)()) && !length(),
    run: async () => {
      first.clear()
      const dataset = await placed()
      if (!dataset) return
      const o = await save.run(dataset)
      if (o.tone === 'bad') {
        // The server names no field. A name that is taken is the only conflict there is, and the rest is about the file in most cases.
        if (o.error?.code === 'already_exists') save.outcome.value = { ...o, field: 'name' }
        else if (dataset && o.said.includes(dataset)) save.outcome.value = { ...o, field: where.peek() === 'path' ? 'path' : '' }
        return
      }
      close()
      for (const [s, v] of /** @type {[any, any][]} */ ([[path, ''], [text, ''], [name, '']])) s.value = v
      tell({ tone: 'good', said: o.said, detail: 'It goes on when you leave this page, and you are told how it ended.' })
      followJob('batches', o.subject)
      done(o.subject)
    },
  },
  h('div.f', h('div.flabel', 'The prompts'), segments({ label: 'The prompts', value: where, options: [{ value: 'path', title: 'A file on the server' }, { value: 'file', title: 'A file here' }, { value: 'text', title: 'I write them' }] })),
  () => (where.value === 'path' ? input({ label: 'File', value: path, focus: true, placeholder: '/home/me/prompts.jsonl', help: ['A file on the server\'s computer with one JSON object on each line, each with a ', h('code', 'prompt'), '.'], error: errorOf(save, 'path') })
    : where.value === 'file' ? file({ label: 'File', value: upload, accept: '.jsonl,.json,.txt', help: ['One JSON object on each line, each with a ', h('code', 'prompt'), '. It is copied to the folder the agent works in.'] })
      : area({ label: 'Prompts', value: text, rows: 6, focus: true, placeholder: 'One prompt on each line', help: () => `${linesOf(text.value).length} prompts. They are put into a file in the folder the agent works in.` })),
  input({ label: 'Name', value: name, placeholder: 'The name of the file', error: errorOf(save, 'name') }),
  switchLine('The same toolsets for every row', 'Off picks some for each row, by the shares of a mix.', () => restricted.value, (on) => { restricted.value = on }),
  when(() => restricted.value, () => toolsets({ value: sets, help: 'With none chosen the rows have no tools.' }), () => h('div.f', select({ label: 'Mix of toolsets', value: distribution, options: () => [{ value: '', title: `As the settings say${defaults()?.distribution ? ` (${defaults()?.distribution})` : ''}` }, ...offered().distributions.map((d) => ({ value: d.name, title: d.name, group: d.own ? 'Yours' : 'From icebath' }))] }),
    () => { const d = offered().distributions.find((x) => x.name === (distribution.value || defaults()?.distribution)); return d ? [h('p.help', d.description), h('p.shares', d.chances.map((c) => h('span', c.toolsets, h('b', ` ${c.percent}%`))))] : null })),
  modelField({ provider, model, unset: 'The main model' }),
  h('details', h('summary', 'How it runs'), h('div.inner', h('div.two', input({ label: 'At the same time', value: workers, inputmode: 'numeric', placeholder: usual(defaults()?.workers), error: whole(workers) }), input({ label: 'Rows in one go', value: size, inputmode: 'numeric', placeholder: usual(defaults()?.batchSize), error: whole(size) }),
    input({ label: 'Calls of the model for a row', value: turns, inputmode: 'numeric', placeholder: usual(defaults()?.maxTurns), error: whole(turns) }), input({ label: 'Only the first rows', value: samples, inputmode: 'numeric', placeholder: 'All', error: whole(samples) }),
    input({ label: 'Longest a row may take', value: limit, placeholder: defaults()?.rowTimeout ? typedSeconds(defaults()?.rowTimeout ?? 0) : 'No limit', error: length }), input({ label: 'More tries for a failed row', value: retries, inputmode: 'numeric', placeholder: String(defaults()?.retries ?? 0), error: whole(retries) }),
    select({ label: 'Reasoning effort', value: effort, options: () => [{ value: '', title: 'As the model does by itself' }, ...efforts.options()] }), select({ label: 'Speed', value: speed, options: () => [{ value: '', title: 'As the settings say' }, ...speeds.options()] })),
  area({ label: 'More instructions', value: instructions, rows: 2, help: 'For every row. They are left out of the trajectories.' }), input({ label: 'Messages before each prompt', value: prefill, placeholder: 'A JSON file on the server' }), area({ label: 'Folders the rows may change without asking', value: writable, rows: 2, help: 'One on each line, besides the folder of each row.' }))),
  h('details', h('summary', 'What is kept'), h('div.inner', h('div.f', h('div.flabel', 'Leave out rows without reasoning'), () => segments({ label: 'Leave out rows without reasoning', value: reasoning, options: threeWays(defaults()?.requireReasoning) })), h('div.f', h('div.flabel', 'Compress the trajectories at the end'), () => segments({ label: 'Compress the trajectories at the end', value: compress, options: threeWays(defaults()?.compress) }))))))
}
