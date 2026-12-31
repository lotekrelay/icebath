// Conversations as files: saved to this computer, sent to a place that takes them, or left in a folder of the server, and an export brought back.

import { each, h, when } from '../core/dom.js'
import { computed, signal } from '../core/signal.js'
import { FilterUse, SessionService, Tone } from '../gen/sessions.js'
import { parts, task } from '../link/act.js'
import { load } from '../link/load.js'
import { did, failed, note as nothing, worked } from '../link/outcome.js'
import { saveFile, sha256 } from '../ui/download.js'
import { choices, file, input, segments, toggle } from '../ui/fields.js'
import { bytes } from '../ui/format.js'
import { table } from '../ui/list.js'
import { button, empty, st } from '../ui/parts.js'
import { block, check, nothingYet, ofProfile, runView, said, sheet, terminalWay, thisBrowser } from './common.js'
import { conversationFilter } from './filter.js'
import { counted, sessionColumns } from './prune.js'
import { SignIn } from '../gen/webapp.js'
import { zip } from './zip.js'

/** @typedef {import('./common.js').Going} Going */
/** @typedef {import('../gen/sessions.js').Destination} Destination */
/** @typedef {{ parts: Uint8Array[], size: number }} Taken */
/** @template {any[]} A @template S @typedef {import('../link/act.js').Action<A, S>} Action */

/** The ways to write conversations down, with what each can be told. The server takes these and has no list of them. */
const formats = [
  { value: 'jsonl', title: 'To bring back later', about: 'JSON lines, the only format that can be restored', prompts: true },
  { value: 'md', title: 'Markdown', about: 'One readable file for each conversation', prompts: true, lineage: true },
  { value: 'html', title: 'Web pages', about: 'One page for each conversation' },
  { value: 'qmd', title: 'Quarto', about: 'Markdown with what Quarto needs', lineage: true },
  { value: 'trace', title: 'Trace', about: 'Each step of the agent', sends: true },
  { value: 'trajectory', title: 'Trajectory', about: 'Data to train a model with', lineage: true, sends: true },
]
/** @type {Record<string, import('./common.js').Mark>} */
const tones = { [Tone.GOOD]: 'ok', [Tone.WARN]: 'warn', [Tone.BAD]: 'fail', [Tone.UNSPECIFIED]: '' }

/** @param {Uint8Array[]} all */
export function joined(all) {
  const out = new Uint8Array(all.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of all) { out.set(p, at); at += p.length }
  return out
}

export const exportsPart = () => sheet(savePart(), restorePart())

function savePart() {
  const which = signal('every'), session = signal(''), format = signal('jsonl'), prompts = signal(false), keys = signal(false), lineage = signal(true), place = signal('here'), folder = signal(''), keep = signal(false)
  const values = signal(/** @type {Record<string, string>} */ ({}))
  const filter = conversationFilter(FilterUse.EXPORT)
  const places = load(() => SessionService.Destinations({}), { name: 'The places a conversation can be sent to' })
  const mine = thisBrowser()
  const now = () => formats.find((f) => f.value === format.value) ?? formats[0]
  const takers = () => (places.value?.destinations ?? []).filter((d) => d.formats.includes(format.value))
  const target = () => takers().find((d) => d.name === place.value)
  const matches = ofProfile(/** @type {import('../gen/sessions.js').Session[] | null} */ (null))
  /** The files on their way, by name. @type {Map<string, Taken>} */
  let files = new Map()
  /** @type {{ name: string, parts: Uint8Array[] }[]} */
  let whole = []

  const request = (/** @type {'look' | 'here' | 'server' | 'send'} */ way) => ({
    format: format.peek(), session: which.peek() === 'one' ? session.peek().trim() : '', filter: which.peek() === 'some' ? filter.filter() : null, prompts: !!now().prompts && prompts.peek(), lineage: !!now().lineage && lineage.peek(),
    redact: !keys.peek(), raw: keys.peek(), dryRun: way === 'look', output: way === 'here' ? '-' : way === 'server' ? folder.peek().trim() : '',
    ...(way === 'send' ? { destination: place.peek(), values: Object.fromEntries(Object.entries(values.peek()).filter(([, v]) => v)), keep: keep.peek() } : {}),
  })
  /** @type {Action<['look' | 'here' | 'server' | 'send'], Going>} */
  const run = task('Export the conversations', (way) => { files = new Map(); whole = []; matches.value = null; return SessionService.Save(request(way)) }, {
    confirm: (way) => (way === 'send' ? { title: `Send this to ${target()?.title}?`, text: [target()?.about, keys.peek() ? 'Keys, tokens and passwords in it stay readable.' : 'Keys, tokens and passwords are masked. Everything else is sent as it was written.'].filter(Boolean).join('\n\n'), yes: 'Send it', danger: true } : null),
    progress: (going = nothingYet(), m) => (m.file && !m.size ? { ...going, status: `Receiving ${m.file}` } : m.line && !m.done ? said({ ...going, status: m.line }, m.line, tones[m.tone]) : going),
    outcome: (m, way) => {
      if (m.matches.length) matches.value = [...(matches.peek() ?? []), ...m.matches]
      if (m.data.length) { const f = files.get(m.file) ?? { parts: [], size: 0 }; f.parts.push(m.data); f.size += m.data.length; files.set(m.file, f) }
      if (m.file && m.sha256) {
        const f = files.get(m.file) ?? { parts: [], size: 0 }
        if (f.size !== m.size) throw new Error(`${m.file} did not arrive whole, so nothing was saved. Try again.`)
        whole.push({ name: m.file, parts: f.parts })
        sums.push(sha256(joined(f.parts)).then((sum) => { if (sum && sum !== m.sha256) throw new Error(`${m.file} arrived damaged.`) }))
      }
      if (!m.done) return null
      if (m.failed) return failed(m.line)
      if (way === 'look') { matches.value ??= []; return did() }
      return way === 'here' && !whole.length ? nothing(m.line || 'No conversation fits, so there is no file.') : did(way === 'here' ? counted(whole.length, `${whole[0].name} is saved.`, '% files arrived.') : m.line)
    },
  })
  /** @type {Promise<void>[]} */
  let sums = []
  const saving = signal('')
  const start = async (/** @type {'look' | 'here' | 'server' | 'send'} */ way) => {
    sums = []
    saving.value = ''
    const out = await run.run(way)
    if (!worked(out) || way !== 'here' || !whole.length) return
    // Nothing is saved before every file is known to be as the server sent it.
    try { await Promise.all(sums) } catch (error) { saving.value = `${error instanceof Error ? error.message : error} Nothing was saved. Try again.`; return }
    if (whole.length === 1) saveFile(whole[0].name, /** @type {any} */ (whole[0].parts))
    else saveFile(`icebath-conversations-${new Date().toISOString().slice(0, 10)}.zip`, /** @type {any} */ (zip(whole)), 'application/zip')
  }
  const ready = computed(() => (which.value === 'one' ? !!session.value.trim() : which.value === 'some' ? !!filter.filter() : true) && !(target()?.fields ?? []).some((f) => f.needed && !f.saved && !values.value[f.key]))
  const way = () => (place.value === 'here' ? 'here' : place.value === 'server' ? 'server' : 'send')
  const set = (/** @type {string} */ k, /** @type {string} */ v) => { values.value = { ...values.peek(), [k]: v } }

  return block('Export conversations', null, h('div.pad.sys-wide.sys-form',
    segments({ label: 'Which conversations', value: which, options: [{ value: 'every', title: 'All of this profile' }, { value: 'some', title: 'Those that fit a filter' }, { value: 'one', title: 'One' }], onpick: () => { matches.value = null } }),
    when(() => which.value === 'some', () => [filter.view(), when(() => !!filter.summary(), () => h('p.help', 'Conversations ', filter.summary, '.'))]),
    when(() => which.value === 'one', () => h('div.narrow', input({ label: 'Conversation', value: session, help: 'Its title, its ID, or the start of its ID.' }))),
    h('div', h('span.flabel', 'Format'), h('div.opts', { role: 'radiogroup', 'aria-label': 'Format', 'data-rows': '' }, formats.map((f) => h('button', { type: 'button', role: 'radio', 'data-row': '', tabindex: -1, 'aria-checked': () => String(format.value === f.value), onclick: () => { format.value = f.value; if (!['here', 'server'].includes(place.peek())) place.value = 'here' } }, h('b', f.title), h('span.help', f.about))))),
    h('div', when(() => !!now().prompts, () => check('Only what you wrote', 'Leaves the replies and the tools out.', prompts)), when(() => !!now().lineage, () => check('With its continuations', 'A conversation that went on after it was compacted is one file.', lineage)), check('Leave keys readable', 'Without it, API keys, tokens and passwords are masked.', keys)),
    h('div.narrow', h('span.flabel', 'Where to'), choices({ label: 'Where to', value: place, options: () => [{ value: 'here', title: 'This computer' }, ...(mine()?.signIn === SignIn.LINK ? [{ value: 'server', title: 'A folder of the server\'s computer' }] : []), ...takers().map((d) => ({ value: d.name, title: d.title, group: 'Send it to' }))] })),
    when(() => place.value === 'server', () => h('div.narrow', input({ label: 'Folder', value: folder, placeholder: 'The folder for exports of the profile' }))),
    when(() => !!target(), () => h('div.sys-form', h('p.help', () => target()?.about), each(() => target()?.fields ?? [], (f) => f.key, (f) => {
      const { key, title, secret } = f.peek(), value = { get value() { return values.value[key] ?? '' }, set value(v) { set(key, v) } }
      return f.peek().toggle ? h('div.row.apart.sys-check', h('div', h('b', title), h('div.help', f.peek().about)), toggle({ label: title, bare: true, on: () => value.value === 'true', run: (on) => { value.value = on ? 'true' : '' } }))
        : h('div.narrow', input({ label: title, value, type: secret ? 'password' : 'text', complete: secret ? 'new-password' : 'off', help: () => [f.value.about, f.value.saved ? 'A value is saved. Leave it empty to use that one.' : f.value.needed ? 'It is needed.' : ''].filter(Boolean).join(' ') }))
    }), when(() => !!target()?.fields.some((f) => f.keeps), () => check('Keep these for the next time', 'They are saved with the keys of the profile.', keep)))),
    h('div.row.acts', button({ title: 'Export', key: 's', run: () => { start(way()) } }, { kind: 'go', action: run, disabled: () => !ready.value, label: () => (place.value === 'here' ? 'Save to this computer' : place.value === 'server' ? 'Save on the server' : 'Send it') }), button({ title: 'See which ones', key: 'l', run: () => { start('look') } }, { action: run, disabled: () => !ready.value })),
    runView(run, { label: 'Exporting' }), when(() => !!saving.value, () => h('p.outcome.bad', { role: 'alert' }, st('fail', 'Failed', { bare: true }), h('span', saving))), terminalWay([run])),
  when(() => matches.value !== null, () => table({ label: 'What would be exported', items: () => matches.value ?? [], key: (s) => s.id, columns: sessionColumns, empty: () => empty('No conversation fits', 'There would be no file.') })))
}

function restorePart() {
  /** @type {import('../core/signal.js').Signal<File | null>} */
  const picked = signal(/** @type {any} */ (null))
  const from = signal('here'), path = signal(''), mine = thisBrowser()
  let sent = ''
  /** @type {Action<[File], Going>} */
  const upload = task('Send the export', (_) => SessionService.Upload({}), {
    send: (f) => parts(f, (chunk) => { count.value += chunk.length; return { chunk } }, 1 << 20),
    outcome: (m, f) => { if (m.size !== f.size) return failed('The file did not arrive whole.', { next: 'Send it again.' }); sent = m.upload; return did() },
  })
  const count = signal(0)
  /** @type {Action<[{ path?: string, upload?: string }], Going>} */
  const restore = task('Bring the conversations back', (o) => SessionService.Restore(o), {
    progress: (going = nothingYet(), m) => (m.done ? going : said({ ...going, status: m.status || going.status }, m.line, tones[m.tone])),
    outcome: (m) => (!m.done ? null : m.failed ? failed(m.line) : did(m.line || 'The conversations are back.')),
  })
  const start = async () => {
    if (from.peek() === 'server') { await restore.run({ path: path.peek().trim() }); return }
    const f = picked.peek()
    if (!f) return
    count.value = 0
    restore.clear()
    if (worked(await upload.run(f)) && sent) await restore.run({ upload: sent })
  }
  return block('Bring an export back', null, h('div.pad.stack',
    h('p.help', 'An export in JSON lines. Conversations that are here already stay as they are.'),
    when(() => mine()?.signIn === SignIn.LINK, () => segments({ label: 'Where the export is', value: from, options: [{ value: 'here', title: 'On this computer' }, { value: 'server', title: 'On the server\'s computer' }] })),
    when(() => from.value === 'here', () => file({ label: 'The export', value: picked, accept: '.jsonl,.json,.ndjson' }), () => input({ label: 'Path of the export', value: path })),
    h('div.row', button({ title: 'Bring them back', run: () => { start() } }, { action: restore, disabled: () => upload.pending.value || (from.value === 'here' ? !picked.value : !path.value.trim()) }), when(() => upload.pending.value, () => st('run', () => `Sending, ${bytes(count.value)} of ${bytes(picked.value?.size ?? 0)}`))),
    when(() => upload.outcome.value?.tone === 'bad', () => runView(upload, { label: 'Sending' })), runView(restore, { label: 'Bringing them back' }), terminalWay([upload, restore])))
}
