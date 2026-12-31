// Training data: the trajectory files of the profile, what makes new ones, and compressing and uploading them.

import { h, when } from '../core/dom.js'
import { draft } from '../core/store.js'
import { signal, untrack } from '../core/signal.js'
import { SessionService } from '../gen/sessions.js'
import { TrajectoriesService } from '../gen/trajectories.js'
import { act } from '../link/act.js'
import { tell } from '../link/desk.js'
import { load } from '../link/load.js'
import { did, failed, note as said } from '../link/outcome.js'
import { form, input, select } from '../ui/fields.js'
import { bytes, number, span } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, empty, inline, kv, outcome, show } from '../ui/parts.js'
import { followJob, jobActions, jobProgress, jobsOf, running } from './jobs.js'
import { away, readingDialog, switchLine } from './parts.js'

/** @typedef {import('../gen/trajectories.js').File} File_ */
/** @typedef {import('./jobs.js').Job} Job */

const OWNER = 'trajectories'

export function training() {
  const jobs = jobsOf(OWNER, 'The compressions')
  // A compression that ended made a file, and so did a batch.
  const list = load(() => { jobs.value?.jobs.filter(running).length; return TrajectoriesService.Files({}) }, { name: 'The trajectory files', every: 20_000 })
  const keep = act('Keep conversations as training data', (/** @type {boolean} */ on) => TrajectoriesService.Save({ on }), (a) => { list.reload(); return did(a.message) })
  const work = jobActions(OWNER)
  return h('div.scroll',
    show(jobs, (now) => when(() => now().jobs.length > 0, () => h('section.part', h('div.label', 'Compressions'), outcome(work.stop), outcome(work.resume), outcome(work.remove),
      () => now().jobs.map((j) => h('div.line.compression', h('div.row.apart', h('b.clip', j.title || j.id), h('div.row', button({ title: 'Details', run: () => compression(j) }, { small: true, kind: 'ghost' }), work.commands(j).filter((c) => c.when?.() !== false).map((c) => button({ title: c.title, run: c.run }, { small: true, kind: c.danger ? 'no' : '' })))), jobProgress(() => j))))), { what: 'The compressions', loading: () => null }),
    show(list, (now) => [
      h('div.pad.stack', switchLine('Keep every conversation', ['Each reply that ends is added to a file in ', h('code', () => now().folder), '.'], () => now().saving, (on) => { keep.run(on) }, () => keep.pending.value), outcome(keep)),
      table({
        label: 'Trajectory files', items: () => now().files, key: (f) => f.path,
        columns: [
          { title: 'File', class: 'name', cell: (f) => h('span', { title: f().path }, () => f().title) }, { title: 'From', cell: (f) => () => ({ turns: 'conversations', failed: 'replies that failed', batch: 'a batch', compressed: 'a compression' })[f().kind] ?? f().kind }, { title: 'Trajectories', right: true, cell: (f) => () => number(f().lines) }, { title: 'Size', right: true, wide: true, cell: (f) => () => bytes(f().size) }, { title: 'Changed', right: true, wide: true, cell: (f) => away(() => f().modified) },
          { title: '', right: true, cell: (f) => [button({ title: 'Compress', run: () => compressDialog(f().path) }, { small: true, kind: 'ghost' }), button({ title: 'Upload', run: () => uploadDialog(f().path) }, { small: true, kind: 'ghost' })] },
        ],
        commands: (f) => [{ title: 'Compress', key: 'c', run: () => compressDialog(f.path) }, { title: 'Upload', key: 'u', run: () => uploadDialog(f.path) }],
        empty: () => empty('No trajectory is kept yet', 'A trajectory is a whole conversation as a model is trained on it. Keep your conversations with the switch above, or run a batch.'),
      }),
    ], { what: 'The trajectory files' }))
}

/** Everything about a compression, with what it saved once it is done. @param {Job} job */
function compression(job) {
  dialog(job.title || job.id, (close) => {
    const one = load(() => TrajectoriesService.Job({ id: job.id }), { name: 'The compression', every: 3000 })
    return h('div.confirm', show(one, (now) => kv(() => {
      const j = now().job, m = j?.metrics, o = j?.options
      return j ? [['State', j.state], ['Why', j.reason], ['From', o?.input ?? ''], ['To', j.output], ['Tokenizer', o?.tokenizer ?? ''], ['Aims at', o?.target ? `${number(o.target)} tokens` : ''], ['Trajectories', `${number(j.done)} of ${number(j.total)}`], ['Made shorter', number(j.compressed)], ['Short enough already', number(j.skipped)], ['Failed', j.failed ? number(j.failed) : ''], ['Ran out of time', j.timeouts ? number(j.timeouts) : ''], ['Summaries asked for', number(j.summaries)],
        ['Tokens', m ? `${number(m.tokensBefore)} before, ${number(m.tokensAfter)} after` : ''], ['Saved', m ? `${number(m.tokensSaved)} tokens` : ''], ['Still too long', m?.overLimit ? number(m.overLimit) : ''], ['Took', m ? span(m.durationSeconds * 1000) : ''], ['Numbers are in', j.metricsFile]] : []
    }), { what: 'The compression' }), h('div.row.acts', button({ title: 'Close', run: close }, { kind: 'ghost' })))
  }, { wide: true })
}

/** @param {string} path */
export function compressDialog(path) {
  readingDialog('Compress trajectories', (close) => {
    const list = load(() => TrajectoriesService.Files({}), { name: 'What the settings say' })
    return show(list, (now) => untrack(() => compressing(path, now().defaults, close)), { what: 'What the settings say' })
  }, { wide: true })
}

/** @param {string} path @param {import('../gen/trajectories.js').CompressOptions | null} d What the settings say. @param {() => void} close */
function compressing(path, d, close) {
  const from = signal(path), to = signal(''), tokenizer = draft('compress tokenizer', ''), target = signal(''), summary = signal(''), sample = signal(''), seed = signal(''), model = signal(''), dry = signal(false)
  const whole = (/** @type {import('../core/signal.js').Signal<string>} */ s) => () => (/^\d*$/.test(s.value.trim()) ? '' : 'Give a whole number.')
  const go = act('Compress it', () => TrajectoriesService.Compress({ options: { input: from.peek().trim(), output: to.peek().trim(), tokenizer: tokenizer.peek().trim(), target: Number(target.peek()) || 0, summary: Number(summary.peek()) || 0, sample: Number(sample.peek()) || 0, seed: Number(seed.peek()) || 0, model: model.peek().trim(), dry: dry.peek() } }), (a) => (a.job ? { ...did(`${a.job.title || a.job.id} runs.`), subject: a.job.id } : failed('')))
  return h('div.confirm', form({ action: go, submit: 'Start it', cancel: close, ready: () => !!from.value.trim() && ![target, summary, seed].some((s) => whole(s)()), run: async () => {
    const o = await go.run()
    if (o.tone === 'bad') return
    close()
    tell({ tone: 'good', said: o.said, detail: 'It goes on when you leave this page, and you are told how it ended.' })
    followJob(OWNER, o.subject)
  } }, h('p.help', 'A model writes the middle of each long trajectory shorter until the whole fits, so a smaller model can learn from it.'),
  input({ label: 'From', value: from, help: 'A file, or a folder with several.' }), input({ label: 'Tokenizer', value: tokenizer, focus: true, placeholder: d?.tokenizer || 'owner/model on Hugging Face, or a folder', help: 'Of the model you train. It is what counts the tokens.' }),
  h('div.two', input({ label: 'Tokens at most', value: target, inputmode: 'numeric', placeholder: d?.target ? number(d.target) : '', error: whole(target) }), input({ label: 'Tokens for a summary', value: summary, inputmode: 'numeric', placeholder: d?.summary ? number(d.summary) : '', error: whole(summary) })),
  switchLine('Only count', 'It says what would be saved and writes nothing.', () => dry.value, (on) => { dry.value = on }),
  h('details', h('summary', 'More choices'), h('div.inner', input({ label: 'To', value: to, placeholder: 'Beside the file it comes from' }), input({ label: 'Model for the summaries', value: model, placeholder: 'As the settings say', help: 'As provider:model.' }), h('div.two', input({ label: 'Only some, in percent', value: sample, inputmode: 'decimal', placeholder: 'All' }), input({ label: 'Seed for picking them', value: seed, inputmode: 'numeric', placeholder: String(d?.seed ?? ''), error: whole(seed) }))))))
}

/** Sends a file to a place outside, which the server lists with what it asks for. @param {string} path */
export function uploadDialog(path) {
  readingDialog('Upload trajectories', (close) => {
    const places = load(() => SessionService.Destinations({}), { name: 'The places to upload to' })
    const chosen = signal(''), keep = signal(false)
    /** @type {Record<string, import('../core/signal.js').Signal<string>>} */
    const values = {}
    const takes = () => (places.value?.destinations ?? []).filter((d) => d.formats.includes('trajectory'))
    const one = () => takes().find((d) => d.name === chosen.value) ?? takes()[0]
    const send = act('Upload it', () => TrajectoriesService.Upload({ path, destination: one()?.name ?? '', keep: keep.peek(), values: Object.fromEntries((one()?.fields ?? []).map((f) => [f.key, values[f.key]?.peek() ?? '']).filter(([, v]) => v)) }), (a) => (a.sent ? did(a.message) : said(a.message)))
    return h('div.confirm', show(places, () => () => {
      const to = one()
      if (!to) return h('p.help', 'This server knows no place that takes trajectories.')
      return untrack(() => form({ action: send, submit: 'Upload it', cancel: close, ready: () => to.fields.every((f) => !f.needed || f.saved || !!values[f.key]?.value.trim()), run: async () => { const o = await send.run(); if (o.tone !== 'bad') { close(); tell({ tone: o.tone, said: o.said }) } } },
        h('p.help', h('code', path), ' leaves this computer. Keys and passwords in it are masked first. Look through it when it holds anything that is not yours to share.'),
        takes().length > 1 ? select({ label: 'Where', value: chosen, options: () => takes().map((d) => ({ value: d.name, title: d.title })) }) : h('p', h('b', to.title), h('span.help', ` ${to.about}`)),
        to.fields.map((f) => { const v = (values[f.key] ??= signal('')); return f.toggle ? switchLine(f.title, f.about, () => v.value === 'true', (on) => { v.value = on ? 'true' : '' }) : input({ label: f.title, value: v, focus: f === to.fields.find((x) => !x.toggle), type: f.secret ? 'password' : 'text', complete: f.secret ? 'new-password' : 'off', placeholder: f.saved ? 'Kept already. Type to use another' : '', help: inline(f.about) }) }),
        to.fields.some((f) => f.keeps) ? switchLine('Keep what I typed for the next time', 'In the keys file of the profile.', () => keep.value, (on) => { keep.value = on }) : null))
    }, { what: 'The places to upload to' }))
  }, { wide: true })
}
