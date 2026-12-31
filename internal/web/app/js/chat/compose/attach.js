// What goes along with the next message: files of this computer, images from the clipboard, files on the server's computer and pages of a PDF.
// They go to the server one after another, and a conversation that has no session gets one first. The server keeps them until the message is
// sent, so the ones another window attached show here too.

import { each, h, when } from '../../core/dom.js'
import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { ReferencesService } from '../../gen/references.js'
import { act } from '../../link/act.js'
import { broken, did, failed, note as noted, partly, words, worked } from '../../link/outcome.js'
import { errorOf, form, input } from '../../ui/fields.js'
import { bytes } from '../../ui/format.js'
import { button, iconButton, outcome, st } from '../../ui/parts.js'
import { whereOf } from './where.js'
import { behind, looksLikePath, quoted } from './text.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/plugins_agent.js').Staged} Staged */
/** @typedef {import('../../gen/plugins_agent.js').AttachResponse} Attached */
/** Where something to attach comes from. text may start with paths, and stands in the field already.
 * @typedef {{ file?: File, path?: string, clipboard?: boolean, text?: string }} From */
/**
 * One thing on its way to the server.
 * @typedef {object} Job
 * @property {string} key
 * @property {string | null} at The session, null until the new conversation has one.
 * @property {string} profile
 * @property {string} name
 * @property {number} size
 * @property {From} from
 * @property {string} pages The pages of a PDF, such as 2-5.
 * @property {string[]} old The attachments the new ones take the place of.
 * @property {'waits' | 'goes' | 'failed'} state
 * @property {string} why
 */
/** An attachment as it shows: one image, one file, or the pages of one PDF. @typedef {{ key: string, all: Staged[], name: string, about: string, document: string }} Chip */

/** The most the server takes in one message, as AttachRequest.data has it. A larger file would only fill the memory of the browser. */
const LARGEST = 256 << 20

/** A small picture of an image file, null when this browser cannot draw it. @param {File} file @returns {Promise<ImageBitmap | null>} */
const thumbOf = (file) => (/^image\/(?!svg)/.test(file.type) ? createImageBitmap(file, { resizeHeight: 80, resizeQuality: 'medium' }).catch(() => null) : Promise.resolve(null))

/** A reference without its quotes. @param {string} reference */
const bare = (reference) => reference.replace(/[`"']/g, '')

/** @param {Chat} chat @param {import('./edit.js').Editor} edit */
export function attachments(chat, edit) {
  const jobs = signal(/** @type {Job[]} */ ([]))
  /** What the server answered and its stream has not told yet, by session. @type {import('../../core/signal.js').Signal<{ at: string, staged: Staged }[]>} */
  const fresh = signal(/** @type {any[]} */ ([]))
  /** The small pictures, by the attachment or the job they belong to. @type {import('../../core/signal.js').Signal<ReadonlyMap<string, ImageBitmap>>} */
  const thumbs = signal(/** @type {ReadonlyMap<string, ImageBitmap>} */ (new Map()))
  /** Where each PDF attached from here came from, to take other pages of it. @type {import('../../core/signal.js').Signal<ReadonlyMap<string, From>>} */
  const documents = signal(/** @type {ReadonlyMap<string, From>} */ (new Map()))
  /** What was said about attachments that went in part, or could not be read here. */
  const said = signal('')
  onCleanup(() => { for (const t of thumbs.peek().values()) t.close() })
  /** @template V @param {import('../../core/signal.js').Signal<ReadonlyMap<string, V>>} s @param {string} key @param {V} v */
  const put = (s, key, v) => s.update((m) => new Map(m).set(key, v))

  effect(() => { chat.now.attached.value; untrack(() => { fresh.value = fresh.peek().filter((f) => f.at !== chat.id) }) })
  /** What the next message carries. @type {{ readonly value: Staged[] }} */
  const staged = computed(() => {
    const all = chat.now.attached.value, late = fresh.value.filter((f) => f.at === chat.id && !all.some((s) => s.id === f.staged.id))
    return late.length ? [...all, ...late.map((f) => f.staged)] : /** @type {Staged[]} */ (all)
  })
  /** What is on its way for this conversation, in this profile. */
  const here = (/** @type {Job} */ j) => j.profile === chat.profile && (j.at === null ? '' : chat.became(j.at)) === chat.id
  const mine = computed(() => jobs.value.filter(here))
  const busy = () => mine.value.some((j) => j.state !== 'failed')

  /** @param {string} key @param {Partial<Job>} part */
  const change = (key, part) => jobs.update((all) => all.map((j) => (j.key === key ? { ...j, ...part } : j)))
  /** @param {string} key */
  const drop = (key) => jobs.update((all) => all.filter((j) => j.key !== key))

  /** @type {Attached | null} */
  let answer = null
  const attach = act('Attach', (/** @type {Job} */ j, /** @type {{ data?: Uint8Array, path?: string, clipboard?: boolean, name?: string }} */ what) => AgentService.Attach({ sessionId: j.at ?? '', profile: j.profile, pages: j.pages, ...what }), (a, j) => {
    answer = a
    if (a.staged.length) fresh.update((all) => [...all, ...a.staged.map((one) => ({ at: j.at ?? '', staged: one }))])
    return a.note ? noted(a.note) : did()
  })
  /** @type {import('../../gen/plugins_agent.js').DetectDropResponse | null} */
  let found = null
  const detects = act('Attach the files', (/** @type {Job} */ j) => AgentService.DetectDrop({ sessionId: j.at ?? '', profile: j.profile, text: j.from.text }), (a, j) => {
    found = a
    const got = a.files.flatMap((f) => (f.staged ? [{ at: j.at ?? '', staged: f.staged }] : []))
    if (got.length) fresh.update((all) => [...all, ...got])
    // What was refused is told by dropped, beside what was taken.
    return a.refused.length && !a.files.length ? noted('') : did()
  })
  let written = ''
  const refers = act('Write the reference', (/** @type {string} */ path, /** @type {boolean} */ folder) => ReferencesService.Reference({ path, folder }), (a) => { written = a.text; return did() })
  const detach = act('Take the attachment off', (/** @type {{ at: string, profile: string, id?: string, all?: boolean }} */ d) => AgentService.Detach({ sessionId: d.at, profile: d.profile, id: d.id, all: d.all }), () => did())
  // Each of these is told beside the file it concerns.
  for (const a of [attach, detects, refers]) effect(() => { a.outcome.value })

  /** Sends one thing. @param {Job} j @returns {Promise<import('../../link/outcome.js').Outcome>} */
  async function give(j) {
    const { file, path, clipboard } = j.from
    if (clipboard) return attach.run(j, { clipboard: true })
    if (path) return attach.run(j, { path })
    if (!file) return dropped(j)
    if (file.size > LARGEST) return failed(`A browser can send files up to ${bytes(LARGEST)}.`, { next: 'Copy it to the server\'s computer and attach it there by its path.' })
    thumbOf(file).then((t) => { if (t) put(thumbs, j.key, t) })
    let data
    try { data = new Uint8Array(await file.arrayBuffer()) } catch { return failed('The browser could not read this file.', { next: 'It may have been moved or changed since you picked it.' }) }
    if (!data.length) return failed('This file is empty.')
    const out = await attach.run(j, { data, name: file.name })
    const picture = thumbs.peek().get(j.key), one = answer?.staged[0]
    if (worked(out) && picture && one && answer?.staged.length === 1) put(thumbs, one.id, picture)
    return out
  }

  /**
   * Has the server find the paths a text starts with. It takes the images at once. The other files are attached when the text is nothing but
   * paths, so a sentence that starts with a path stays a sentence.
   * @param {Job} j
   */
  async function dropped(j) {
    const out = await detects.run(j), text = j.from.text ?? ''
    if (!worked(out) || !found?.matched) return out
    const { files, refused, text: rest_ } = found, rest = behind(text, rest_)
    /** @type {string[]} */
    const notes = []
    let taken = false, words_ = rest
    for (const f of files) {
      if (f.staged) { taken = true; continue }
      if (rest) return did()
      const one = await attach.run(j, { path: quoted(f.path) })
      if (!worked(one)) { notes.push(words(one)); continue }
      taken = true
      put(documents, f.name, { path: quoted(f.path) })
      if (one.said) notes.push(one.said)
    }
    for (const r of refused) {
      // A folder is not attached, and the message can refer to it.
      if (!rest && worked(await refers.run(r.path, true)) && written && await isFolder(j, written)) { words_ = `${words_} ${written} `.trimStart(); taken = true } else if (!rest || taken) notes.push(`${r.path} was not attached. ${r.reason}`)
    }
    if (taken && untrack(() => here(j))) edit.swap(text, words_)
    return !notes.length ? did() : taken ? partly(notes.join('\n')) : failed(notes.join('\n'))
  }

  const looks = act('Look at the path', (/** @type {Job} */ j, /** @type {string} */ reference) => ReferencesService.Complete({ profile: j.profile, sessionId: j.at ?? '', word: reference.replace(/[/`"']+$/, '') }),
    (a, _, reference) => (a.offers.some((o) => bare(o.text) === bare(reference)) ? did() : failed('')))
  effect(() => { looks.outcome.value })
  /** Whether a reference to a folder leads to one: the server then completes its name to it. @param {Job} j @param {string} reference */
  const isFolder = async (j, reference) => worked(await looks.run(j, reference))

  let going = false
  async function pump() {
    if (going) return
    going = true
    try {
      for (let j; (j = jobs.peek().find((x) => x.state === 'waits' && x.at !== null));) {
        const { key } = j
        change(key, { state: 'goes' })
        answer = found = null
        const out = await give(j).catch(broken)
        if (!jobs.peek().some((x) => x.key === key)) continue
        if (!worked(out)) { change(key, { state: 'failed', why: words(out) }); continue }
        const document = /** @type {Attached | null} */ (answer)?.staged[0]?.document
        if (document) put(documents, document, j.from)
        for (const id of j.old) await detach.run({ at: j.at ?? '', profile: j.profile, id })
        if (out.said) said.value = words(out)
        drop(key)
      }
    } finally { going = false }
  }

  // A conversation that could not be started takes nothing.
  effect(() => {
    const o = chat.begins.outcome.value
    if (o && !worked(o)) untrack(() => jobs.update((all) => all.map((j) => (j.at === null ? { ...j, state: 'failed', why: words(o) } : j))))
  })

  /** @param {{ name: string, size?: number, from: From, pages?: string, old?: string[] }[]} things @param {import('./where.js').Where} [to] Where they were given. */
  function add(things, to = whereOf(chat)) {
    if (!things.length) return
    said.value = ''
    detach.clear()
    const at = to.id || null
    jobs.update((all) => [...all, ...things.map((t) => ({ key: crypto.randomUUID(), at, profile: to.profile, name: t.name, size: t.size ?? 0, from: t.from, pages: t.pages ?? '', old: t.old ?? [], state: /** @type {const} */ ('waits'), why: '' }))])
    begun(to.profile)
  }
  /** Sends what waits, in a session that is started first when there is none. */
  async function begun(profile = untrack(() => chat.profile)) {
    const waits = (/** @type {Job} */ j) => j.at === null && j.state === 'waits' && j.profile === profile
    if (!jobs.peek().some(waits)) return void pump()
    // The window went on before the conversation began, so nothing begins one in the profile it is in now.
    if (untrack(() => chat.profile === profile && !chat.id)) await chat.begin((id) => { jobs.update((all) => all.map((j) => (waits(j) ? { ...j, at: id } : j))); pump() })
    if (!chat.begins.pending.peek()) jobs.update((all) => all.map((j) => (waits(j) ? { ...j, state: 'failed', why: 'This window went somewhere else before the file was sent.' } : j)))
  }
  /** Tries a file again. @param {Job} j */
  function again(j) { change(j.key, { state: 'waits', why: '' }); begun() }
  /** Gives up a file that goes up or failed. @param {Job} j */
  function giveUp(j) { drop(j.key); if (j.state === 'goes') attach.stop() }

  /** @param {Iterable<File>} files @param {import('./where.js').Where} [to] */
  const addFiles = (files, to) => add([...files].map((file) => ({ name: file.name || 'image.png', size: file.size, from: { file } })), to)
  /** Has the server look for paths at the start of a text that stands in the field. @param {string} text */
  const addText = (text) => add([{ name: text.trim().split('\n')[0].slice(0, 80), from: { text } }])
  /** A folder has no bytes to send. @param {string} name */
  const refuseFolder = (name) => jobs.update((all) => [...all, { key: crypto.randomUUID(), at: chat.id || null, profile: chat.profile, name, size: 0, from: {}, pages: '', old: [], state: 'failed',
    why: 'This is a folder, and a browser does not say where it is. When it is on the server\'s computer, refer to it by its path.' }])

  /** The image on the clipboard of this browser. */
  async function clipboard() {
    const to = whereOf(chat)
    said.value = ''
    if (!navigator.clipboard?.read) { said.value = isSecureContext ? 'This browser gives a page no images from the clipboard. Paste it into the message field instead.' : 'A browser gives a page over plain HTTP no clipboard. Pasting an image into the message field works all the same.'; return }
    try {
      for (const item of await navigator.clipboard.read()) {
        const type = item.types.find((t) => t.startsWith('image/'))
        if (!type) continue
        const blob = await item.getType(type)
        return addFiles([new File([blob], `clipboard.${type.slice(6).replace(/\W.*$/, '')}`, { type })], to)
      }
      said.value = 'There is no image on the clipboard.'
    } catch (error) {
      said.value = error instanceof DOMException && error.name === 'NotAllowedError' ? 'The browser did not let this page read the clipboard. Allow it beside the address, or paste the image into the message field.' : 'The browser could not read the clipboard. Paste the image into the message field instead.'
    }
  }

  /** @type {{ readonly value: Chip[] }} */
  const chips = computed(() => {
    /** @type {Map<string, Chip>} */
    const all = new Map()
    for (const s of staged.value) {
      const key = s.document ? `document ${s.document}` : s.id, has = all.get(key)
      all.set(key, { key, all: [...(has?.all ?? []), s], name: s.document || s.name, document: s.document, about: '' })
    }
    return [...all.values()].map((c) => {
      const [first] = c.all, last = c.all[c.all.length - 1]
      const size = bytes(c.all.reduce((n, s) => n + s.size, 0))
      return { ...c, about: c.document ? `${first.page === last.page ? `page ${first.page}` : `pages ${first.page} to ${last.page}`}, ${size}` : first.width ? `${first.width} × ${first.height}, ${size}` : size }
    })
  })

  /** @param {Chip} c */
  async function off(c) {
    const from = whereOf(chat)
    said.value = ''
    for (const s of c.all) {
      if (!worked(await detach.run({ at: from.id, profile: from.profile, id: s.id }))) break
      fresh.update((all) => all.filter((f) => f.staged.id !== s.id))
      if (s.reference && from.shows()) edit.swap(s.reference, '')
    }
  }
  async function allOff() {
    const from = whereOf(chat), was = untrack(() => staged.value)
    if (!worked(await detach.run({ at: from.id, profile: from.profile, all: true }))) return
    fresh.update((all) => all.filter((f) => f.at !== from.id))
    for (const s of was) if (s.reference && from.shows()) edit.swap(s.reference, '')
  }

  /** The PDF whose pages are being chosen. */
  const choosing = signal(''), range = signal('')
  /** @param {Chip} c */
  function pagesOf(c) {
    const from = documents.value.get(c.document)
    if (!from) return
    add([{ name: c.name, size: from.file?.size, from, pages: range.value.trim(), old: c.all.map((s) => s.id) }])
    choosing.value = ''
    edit.focus()
  }

  /** @param {string} key */
  const picture = (key) => () => {
    const t = thumbs.value.get(key)
    return t ? h('canvas', { width: t.width, height: t.height, 'aria-hidden': 'true', ref: (/** @type {HTMLCanvasElement} */ c) => c.getContext('2d')?.drawImage(t, 0, 0) }) : null
  }

  const gives = (/** @type {Job} */ j) => `${j.state === 'failed' ? 'Dismiss' : 'Give up'} ${j.name}`
  const view = () => [
    when(() => chips.value.length + mine.value.length > 0, () => h('div.clips', { role: 'group', 'aria-label': 'Attachments' },
      each(chips, (c) => c.key, (c) => h('div.clip1', { title: () => c.value.all.map((s) => s.path || s.name).join('\n') },
        picture(c.peek().all[0].id), h('b', () => c.value.name), h('span', () => c.value.about),
        () => (c.value.all[0].reference ? h('button.link', { type: 'button', 'aria-label': `Put ${c.value.name} in the text`, title: 'Puts the reference to the file at the caret', onclick: () => { edit.focus(); edit.insert(`${c.peek().all[0].reference} `) } }, 'Put in the text') : null),
        when(() => !!c.value.document && documents.value.has(c.value.document), () => when(() => choosing.value === c.value.key,
          () => h('input.in', { 'aria-label': `Pages of ${c.peek().name}`, placeholder: 'Such as 2-5', value: range, ref: (/** @type {any} */ x) => queueMicrotask(() => x.focus()), oninput: (/** @type {any} */ e) => { range.value = e.target.value },
            onkeydown: (/** @type {KeyboardEvent} */ e) => {
              if (e.key === 'Enter') { e.preventDefault(); pagesOf(c.peek()) }
              if (e.key === 'Escape') { e.preventDefault(); choosing.value = ''; edit.focus() }
            } }),
          () => h('button.link', { type: 'button', 'aria-label': `Pages of ${c.peek().name}`, onclick: () => { range.value = ''; choosing.value = c.peek().key } }, 'Pages'))),
        iconButton('close', `Take off ${c.peek().name}`, () => { off(c.peek()); edit.focus() }))),
      each(mine, (j) => j.key, (j) => h('div.clip1', { class: { bad: () => j.value.state === 'failed' }, role: () => (j.value.state === 'failed' ? 'alert' : null) },
        picture(j.peek().key), h('b', { title: j.peek().name }, j.peek().name),
        () => (j.value.state === 'failed' ? st('fail', 'Failed', { bare: true }) : j.value.state === 'goes' ? st('run', j.value.size ? `sending ${bytes(j.value.size)}` : 'attaching') : h('span', 'waits')),
        () => (j.value.state === 'failed' ? [h('p', j.value.why), Object.keys(j.value.from).length ? h('button.link', { type: 'button', 'aria-label': `Try ${j.value.name} again`, onclick: () => again(j.peek()) }, 'Try again') : null] : null),
        iconButton('close', '', () => { giveUp(j.peek()); edit.focus() }, { 'aria-label': () => gives(j.value), title: () => gives(j.value) }))),
      when(() => chips.value.length > 1, () => h('button.link', { type: 'button', onclick: () => { allOff(); edit.focus() } }, 'Take all off')))),
    when(() => !!said.value, () => h('p.outcome.warn', { role: 'status' }, st('warn', 'Note', { bare: true }), h('span.grow', () => said.value), iconButton('close', 'Dismiss the note', () => { said.value = ''; edit.focus() }))),
    outcome(detach),
  ]

  /** What the browser gets when files are dropped on the conversation or pasted. Text alone is none of this. @param {DataTransfer} data */
  function takeFiles(data) {
    const files = [], items = [...data.items].filter((i) => i.kind === 'file')
    for (const item of items) {
      const entry = item.webkitGetAsEntry?.()
      const file = item.getAsFile()
      if (entry?.isDirectory) refuseFolder(entry.name)
      else if (file) files.push(file)
    }
    addFiles(items.length ? files : data.files)
  }

  // ---- a file on the server's computer ----

  const path = signal('')
  const byPath = act('Attach the file', (/** @type {string} */ at, /** @type {string} */ profile, /** @type {string} */ written_) => AgentService.Attach({ sessionId: at, profile, path: written_ }), (a, at, profile, written_) => {
    fresh.update((all) => [...all, ...a.staged.map((one) => ({ at, staged: one }))])
    const document = a.staged[0]?.document
    if (document) put(documents, document, { path: written_ })
    if (a.note && untrack(() => chat.id === chat.became(at))) said.value = a.note
    return did()
  })
  /** A path with a space in it is one path, unless the person wrote it for a shell. */
  const asTyped = () => { const p = path.peek().trim(); return /^['"]|\\ /.test(p) ? p : quoted(p) }
  /** @param {() => void} close */
  const pathForm = (close) => h('div.tray', { role: 'group', 'aria-label': 'A file on the server\'s computer', onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Escape') { e.preventDefault(); close() } } },
    form({ action: byPath, submit: 'Attach it', cancel: close, ready: () => !!path.value.trim(), run: () => { const from = whereOf(chat), typed = asTyped(); chat.begin(async (id) => { if (worked(await byPath.run(id, from.profile, typed)) && from.shows()) { path.value = ''; close() } }) } },
      input({ label: 'A file on the server\'s computer, by its path', value: path, mono: true, focus: true, placeholder: '~/notes/plan.md', error: () => errorOf(byPath, 'path')() })),
    h('div.row', h('span.help', 'Or leave it where it is, and the agent reads it from there:'), button({ title: 'Refer to the file', run: () => refer(false, close) }, { small: true, kind: 'ghost', disabled: () => !path.value.trim() }),
      button({ title: 'Refer to the folder', run: () => refer(true, close) }, { small: true, kind: 'ghost', disabled: () => !path.value.trim() })), outcome(refers))
  /** @param {boolean} folder @param {() => void} close */
  async function refer(folder, close) {
    const from = whereOf(chat)
    if (!worked(await refers.run(path.peek().trim(), folder)) || !from.shows()) return
    path.value = ''
    close()
    edit.focus()
    edit.insert(`${written} `)
  }

  return {
    staged, busy, add, addFiles, addText, takeFiles, clipboard, view, pathForm, allOff,
    /** The image on the clipboard of the server's computer. */
    theirs: () => add([{ name: 'The server\'s clipboard', from: { clipboard: true } }]),
    /** How many files failed for this conversation. */
    failed: () => mine.value.filter((j) => j.state === 'failed').length,
    /** How many show. */
    count: () => chips.value.length,
    /** Takes the last one off. */
    last: () => { const c = chips.value.at(-1); if (c) off(c) },
    /** Forgets what failed, once the message went without it. */
    clear: () => { said.value = ''; detach.clear(); jobs.update((all) => all.filter((j) => j.state !== 'failed' || !here(j))) },
    looks: looksLikePath,
  }
}
