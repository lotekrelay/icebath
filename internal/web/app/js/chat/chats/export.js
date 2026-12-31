// The export of conversations: to a file on this computer in the formats the server writes, or to a place the server sends it to.

import { each, h, when } from '../../core/dom.js'
import { effect, signal, untrack } from '../../core/signal.js'
import { choice } from '../../core/store.js'
import { SessionService, Tone } from '../../gen/sessions.js'
import { task } from '../../link/act.js'
import { tell } from '../../link/desk.js'
import { actIn, press } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed, partly } from '../../link/outcome.js'
import { saveFile, sha256 } from '../../ui/download.js'
import { choices, form, input, toggle } from '../../ui/fields.js'
import { bytes } from '../../ui/format.js'
import { dialog } from '../../ui/overlay.js'
import { button, note, show, st } from '../../ui/parts.js'
import { changed } from './store.js'
import { count, named } from './words.js'

/** @typedef {import('../../gen/sessions.js').Session} Session */

/**
 * The formats of SaveRequest.format with the options that go with each, as the proto describes them. The server has no call that lists them.
 * @type {{ value: string, title: string, about: string, type: string, prompts?: boolean, lineage?: boolean, remove?: boolean, uploads?: boolean }[]}
 */
const FORMATS = [
  { value: 'md', title: 'Markdown', about: 'To read, and to keep as notes.', type: 'text/markdown', prompts: true, lineage: true, remove: true },
  { value: 'jsonl', title: 'JSON lines', about: 'Everything, for this or another icebath to import.', type: 'application/x-ndjson', prompts: true },
  { value: 'html', title: 'Web page', about: 'One page to open in a browser.', type: 'text/html' },
  { value: 'qmd', title: 'Markdown for qmd', about: 'Notes with the header the qmd search reads.', type: 'text/markdown', lineage: true, remove: true },
  { value: 'trace', title: 'Agent trace', about: 'For programs that show agent traces.', type: 'application/x-ndjson', uploads: true },
  { value: 'trajectory', title: 'Training trajectory', about: 'One line of training data.', type: 'application/x-ndjson', lineage: true, uploads: true },
]
/** The format this browser exported in last. */
const lastFormat = choice('export format', 'md')

/** @param {string} tone */
const markOf = (tone) => (tone === Tone.BAD ? 'fail' : tone === Tone.WARN ? 'warn' : 'done')

/**
 * @typedef {object} Files The files of an export while they arrive.
 * @property {Map<string, Uint8Array[]>} open The parts of the files that are not whole.
 * @property {{ name: string, parts: Uint8Array[], size: number, sha256: string }[]} whole
 * @property {{ text: string, tone: string }[]} lines
 * @property {number} got
 */

/** @param {Files | undefined} was @param {import('../../gen/sessions.js').SaveResponse} m @returns {Files} */
function gathered(was, m) {
  /** @type {Files} */
  const now = was ?? { open: new Map(), whole: [], lines: [], got: 0 }
  if (m.file && m.data.length) now.open.set(m.file, [...(now.open.get(m.file) ?? []), m.data])
  if (m.file && m.sha256) { now.whole.push({ name: m.file, parts: now.open.get(m.file) ?? [], size: m.size, sha256: m.sha256 }); now.open.delete(m.file) }
  if (m.line) now.lines.push({ text: m.line, tone: m.tone })
  return { ...now, got: now.got + m.data.length }
}

/** Hands a whole file to the browser, once what arrived is what the server sent. @param {Files['whole'][number]} f @param {string} type */
async function handed(f, type) {
  const file = new Blob(/** @type {BlobPart[]} */ (f.parts))
  if (file.size !== f.size) return `${f.name} arrived with ${bytes(file.size)} of ${bytes(f.size)}, so it was not saved.`
  const sum = await sha256(await file.arrayBuffer())
  // A page over plain HTTP from another computer cannot sum, and the size is what it can compare.
  if (sum && sum !== f.sha256) return `${f.name} was damaged on the way, so it was not saved.`
  saveFile(f.name, /** @type {BlobPart[]} */ (f.parts), type)
  return ''
}

/**
 * Asks how to export conversations, and exports them.
 * @param {readonly Session[]} all One or several of one profile.
 * @param {{ upload?: boolean }} [o] upload opens it on a format that can be sent somewhere.
 */
export function exporting(all, { upload } = {}) {
  const [one] = all
  const { profile } = one
  const several = all.length > 1
  const format = signal(upload ? FORMATS.find((f) => f.uploads)?.value ?? '' : lastFormat.peek()), place = signal('')
  const mask = signal(true), prompts = signal(false), lineage = signal(false), keep = signal(false), remove = signal(false)
  const values = signal(/** @type {Record<string, string>} */ ({}))
  const now = () => FORMATS.find((f) => f.value === format.value) ?? FORMATS[0]
  const places = load(() => SessionService.Destinations({ profile }), { name: 'The places a conversation can be sent to' })
  const fitting = () => (several ? [] : (places.value?.destinations ?? []).filter((d) => d.formats.includes(format.value)))
  const to = () => fitting().find((d) => d.name === place.value)

  const save = task(several ? 'Export the conversations' : 'Export the conversation', () => {
    const f = now(), d = to()
    const given = Object.fromEntries(Object.entries(values.value).filter(([k, v]) => v && d?.fields.some((x) => x.key === k)))
    return SessionService.Save({
      format: f.value, profile, ...(several ? { filter: { ids: all.map((s) => s.id), includeArchived: true, includePinned: true, includeChildren: true, includeHidden: true, includeEmpty: true } } : { session: one.id }),
      prompts: !!f.prompts && prompts.value, lineage: !!f.lineage && lineage.value, redact: mask.value, raw: !!f.uploads && !mask.value,
      ...(d ? { destination: d.name, values: given, keep: keep.value && Object.keys(given).length > 0 } : { output: '-' }),
    })
  }, {
    progress: gathered,
    outcome: (m) => (!m.done ? null : m.failed ? failed(m.line) : did()),
  })
  effect(() => { format.value; place.value; untrack(() => { save.clear() }) })
  const erase = task('Delete the exported conversation', (/** @type {string} */ as) => SessionService.Save({ format: as, session: one.id, profile, lineage: true, force: true, deleteAfter: true }), {
    progress: (/** @type {string[] | undefined} */ was, m) => (m.line ? [...(was ?? []), m.line] : was), outcome: (m) => (!m.done ? null : m.failed ? failed(m.line) : did()),
    confirm: () => ({ title: `Delete “${named(one)}” too?`, yes: 'Delete it', danger: true, text: 'The file is with your browser. The server writes one more copy into the exports folder of the profile, checks it, and then deletes the conversation with everything it continued in.' }),
  })
  const line = (/** @type {import('../../core/signal.js').Signal<boolean>} */ s, /** @type {string} */ title, /** @type {string} */ about) =>
    h('div.row.apart.switchline', h('div', h('b', title), h('div.help', about)), toggle({ label: title, bare: true, on: () => s.value, run: (on) => { s.value = on } }))

  dialog(several ? `Export ${count(all.length, 'conversation')}` : `Export “${named(one)}”`, (close) => h('div.confirm', form({
    action: save, submit: 'Export it', cancel: close,
    ready: () => { const d = to(); return !d || d.fields.every((f) => !f.needed || f.saved || !!values.value[f.key]?.trim()) },
    run: async () => {
      const f = now(), d = to(), by = press(), erases = remove.peek() && !!f.remove && !several
      const o = await save.run()
      const got = save.progress.peek()
      const said = got?.lines.map((l) => l.text) ?? []
      if (o.tone === 'bad' || o.error) return
      if (!d) {
        lastFormat.value = f.value
        const wrong = []
        for (const file of got?.whole ?? []) { const bad = await handed(file, f.type); if (bad) wrong.push(bad) }
        const files = got?.whole ?? []
        if (!files.length || wrong.length) { save.outcome.value = failed(wrong.join('\n') || 'The server made no file.', { detail: said }); return }
        if (erases) { const e = await actIn(by, () => erase.run(f.value)); if (e.tone === 'bad' || e.error) { save.outcome.value = partly('The file is saved. The conversation is still there.', { detail: e.said }); return } changed([one.id]) }
        close()
        tell({ tone: got?.lines.some((l) => l.tone === Tone.WARN) ? 'warn' : 'good', said: files.length === 1 ? `Your browser saved ${files[0].name}, ${bytes(files[0].size)}.` : `Your browser saved ${count(files.length, 'file')}.`, detail: said.join('\n') })
      } else { close(); tell({ tone: 'good', said: `Sent to ${d.title}.`, detail: said.join('\n') }) }
    },
  },
  h('div.f', h('div.flabel', { id: 'export-format' }, 'Format'), h('div.kinds', { role: 'radiogroup', 'aria-labelledby': 'export-format', 'data-rows': '' }, FORMATS.map((f) => h('button.kind', {
    type: 'button', role: 'radio', 'data-row': '', tabindex: () => (format.value === f.value ? 0 : -1), 'data-focus': () => format.value === f.value, 'aria-checked': () => String(format.value === f.value),
    onclick: () => { format.value = f.value }, onfocus: () => { format.value = f.value },
  }, h('b', f.title), h('span.help', f.about))))),
  when(() => !!now().uploads && !several, () => h('div.f', h('div.flabel', 'Where to'),
    show(places, () => choices({ value: place, label: 'Where to', options: () => [{ value: '', title: 'A file on this computer' }, ...fitting().map((d) => ({ value: d.name, title: d.title }))] }), { what: 'The places' }),
    () => { const d = to(); return d?.about ? h('p.help', d.about) : null })),
  each(() => to()?.fields ?? [], (f) => `${place.peek()} ${f.key}`, (f) => {
    const { key, title, about, secret, toggle: flips, needed, saved } = f.peek()
    const value = { get value() { return values.value[key] ?? '' }, set value(v) { values.value = { ...values.value, [key]: v } } }
    if (flips) return h('div.row.apart.switchline', h('div', h('b', title), h('div.help', about)), toggle({ label: title, bare: true, on: () => value.value === 'true', run: (on) => { value.value = on ? 'true' : '' } }))
    return input({ label: needed && !saved ? `${title} (needed)` : title, value, help: about, type: secret ? 'password' : 'text', complete: secret ? 'new-password' : 'off', placeholder: saved ? 'Saved. Leave it empty to use what is saved.' : '' })
  }),
  h('div.switches', line(mask, 'Mask keys, tokens and passwords', 'Secrets the server recognizes are replaced before the file is made.'),
    when(() => !!now().prompts, () => line(prompts, 'Only what you wrote', 'The replies and the tools are left out.')),
    when(() => !!now().lineage, () => line(lineage, 'With the parts a summary replaced', 'Everything the conversation continued from goes along.')),
    when(() => !!to()?.fields.some((f) => f.keeps), () => line(keep, 'Keep these values for the next time', 'They go into the keys file of the profile.')),
    when(() => !!now().remove && !several, () => line(remove, 'Delete the conversation afterwards', 'Only once the file is whole and checked. It asks before it does.'))),
  when(() => !mask.value, () => note('warn', 'Secrets stay in the file as they are. Whoever gets the file can use them.')),
  () => (save.pending.value ? h('div.row', h('span.help', st('run', to() ? 'Sending' : `Received ${bytes(save.progress.value?.got ?? 0)}`)), button({ title: 'Stop', run: () => save.stop() }, { small: true })) : null),
  () => { const all = save.progress.value?.lines ?? []; return save.outcome.value?.tone === 'bad' || save.pending.value ? all.slice(-5).map((l) => h('p.help', st(/** @type {any} */ (markOf(l.tone)), l.text))) : null })))
}
