// Conversations that come from elsewhere: an export on this computer, and what other coding agents keep on the server's computer.

import { choose, each, h, when } from '../../core/dom.js'
import { signal, untrack } from '../../core/signal.js'
import { Role, SessionService, Tone } from '../../gen/sessions.js'
import { act, parts, task } from '../../link/act.js'
import { tell } from '../../link/desk.js'
import { actIn, press } from '../../link/here.js'
import { load } from '../../link/load.js'
import { did, failed } from '../../link/outcome.js'
import { sha256 } from '../../ui/download.js'
import { file, form, search } from '../../ui/fields.js'
import { ago, bytes, moment } from '../../ui/format.js'
import { growing, intoList } from '../../ui/list.js'
import { dialog } from '../../ui/overlay.js'
import { button, empty, outcome, show, skeleton, st } from '../../ui/parts.js'
import { changed } from './store.js'
import { standing } from './deeds.js'
import { reaching } from './reach.js'
import { count, oneLine } from './words.js'

/** @typedef {import('../../gen/sessions.js').Importable} Importable */
/** @typedef {import('../../gen/sessions.js').Importer} Importer */

/** Sends an export of this computer to the server, which imports the conversations it does not have. */
export function importing() {
  const chosen = signal(/** @type {File | null} */ (null))
  const upload = task('Send the export', (/** @type {File} */ _) => SessionService.Upload({}), {
    send: (f) => parts(f, (chunk) => ({ chunk })), progress: (_, m) => m, outcome: (m) => (m.upload ? did() : null),
  })
  const restore = task('Import the export', (/** @type {string} */ from) => SessionService.Restore({ upload: from }), {
    progress: (/** @type {{ text: string, tone: string }[] | undefined} */ was, m) => (m.line || m.status ? [...(was ?? []), { text: m.line || m.status, tone: m.tone }] : was),
    outcome: (m) => (!m.done ? null : m.failed ? failed(m.line || 'The import failed, and nothing was changed.') : did()),
  })
  const busy = () => upload.pending.value || restore.pending.value
  dialog('Import an export', (close) => h('div.confirm', form({
    action: restore, submit: 'Import it', cancel: close, ready: () => !!chosen.value && !upload.pending.value,
    run: async () => {
      const f = chosen.peek(), by = press()
      if (!f) return
      const sent = await upload.run(f)
      if (sent.tone === 'bad' || sent.error) return
      const got = upload.progress.peek()
      // The sum of a very large file would need it whole in memory, and the size tells a cut one.
      const sum = f.size < 512 << 20 ? await sha256(await f.arrayBuffer()) : ''
      if (got?.size !== f.size || (sum && got.sha256 && got.sha256 !== sum)) { upload.outcome.value = failed('The export was damaged on the way, so nothing was imported. Send it again.'); return }
      const { upload: from } = got
      const o = await actIn(by, () => restore.run(from))
      if (o.tone === 'bad' || o.error) return
      changed()
      const lines = restore.progress.peek() ?? []
      close()
      tell({ tone: lines.some((l) => l.tone === Tone.WARN) ? 'warn' : 'good', title: 'The export is imported', said: lines.at(-1)?.text ?? 'Every conversation of it is here.', detail: lines.slice(0, -1).map((l) => l.text).join('\n') })
    },
  }, file({ label: 'Export', value: chosen, accept: '.jsonl,.ndjson,application/x-ndjson', help: 'A file in JSON lines that an export of icebath made. Conversations that are here already stay as they are.' }),
  () => { const f = chosen.value; return f ? h('p.help', `${f.name}, ${bytes(f.size)}`) : null },
  () => (busy() ? h('div.row', h('span.help', st('run', upload.pending.value ? 'Sending the export' : 'Importing')), button({ title: 'Stop', run: () => { upload.stop(); restore.stop() } }, { small: true })) : null),
  () => (restore.pending.value || restore.outcome.value?.tone === 'bad' ? (restore.progress.value ?? []).slice(-6).map((l) => h('p.help', l.text)) : null), outcome(upload))))
}

/** How many conversations of another agent are read at a time. */
const PAGE = 100
/** How many messages of one show at a time. */
const MESSAGES = 40

/** Shows what other coding agents on the server's computer keep, and takes a conversation over. @param {{ open: (to: { id: string, profile: string }) => void, shows: () => string }} o */
export function adopting({ open, shows }) {
  dialog('Take over a conversation', (close) => {
    const programs = load(() => SessionService.Importers({}), { name: 'The other agents' })
    const from = signal('')
    // The first agent that keeps any is the one the person most likely comes for. A folder that cannot be read says why under its own name.
    const filled = load(async (call) => {
      const all = programs.value?.importers ?? []
      const got = await Promise.allSettled(all.map((i) => call(SessionService.Importable({ importer: i.name, limit: 1 }))))
      return new Set(all.filter((_, n) => { const g = got[n]; return g.status === 'rejected' || g.value.sessions.length > 0 || g.value.nextOffset > 0 }).map((i) => i.name))
    }, { name: 'What the other agents keep' })
    return h('div.adopt', show(programs, (now) => {
      const present = () => now().importers.find((i) => i.name === from.value) ?? now().importers.find((i) => filled.value?.has(i.name)) ?? now().importers[0]
      return when(() => now().importers.length > 0, () => [
        h('div.tabs', { role: 'tablist', 'aria-label': 'Agents', 'data-rows': 'x' }, each(() => now().importers, (i) => i.name, (i) => h('button', {
          type: 'button', role: 'tab', 'data-row': '', tabindex: -1, 'aria-selected': () => String(present()?.name === i.value.name), onclick: () => { from.value = i.peek().name },
        }, () => i.value.title, () => (filled.value && !filled.value.has(i.value.name) ? h('span', 'none') : null)))),
        choose(() => (filled.value || filled.error || from.value ? present()?.name : ''), (name) => { if (!name) return skeleton(); const p = untrack(present); return p ? foreign(p, open, shows, close) : null }),
      ], () => empty('No other agent', 'The server knows no other coding agent whose conversations it can read.'))
    }, { what: 'The other agents' }))
  }, { wide: true })
}

/** @param {Importer} importer @param {(to: { id: string, profile: string }) => void} open @param {() => string} shows @param {() => void} close */
function foreign(importer, open, shows, close) {
  const pages = signal(1), query = signal(''), reading = signal(/** @type {Importable | null} */ (null))
  const listed = load(async (call) => {
    const most = pages.value
    /** @type {Importable[]} */
    const sessions = []
    let offset = 0, unreadable = 0, folder = '', host = ''
    for (let n = 0; n < most; n++) {
      const got = await call(SessionService.Importable({ importer: importer.name, limit: PAGE, offset }))
      sessions.push(...got.sessions)
      unreadable += got.unreadable; folder = got.folder; host = got.host; offset = got.nextOffset
      if (!offset) break
    }
    return { sessions, unreadable, folder, host, more: offset > 0 }
  }, { name: `The conversations of ${importer.title}` })
  const adopt = act('Take the conversation over', (/** @type {Importable} */ s, /** @type {() => boolean} */ _) => SessionService.Adopt({ handle: s.handle, importer: importer.name }), (a, _, still) => {
    if (!a.sessionId) return failed(`More than one agent could have written this conversation: ${a.choices.map((c) => c.title).join(', ')}. Choose it under the one it belongs to.`)
    changed([a.sessionId])
    close()
    if (!still()) return did(`The conversation from ${a.title || importer.title} is in the list of conversations of the profile ${a.profile}.`)
    open({ id: a.sessionId, profile: a.profile })
    return did(a.before ? 'It was taken over before, so this is that conversation.' : `The conversation from ${a.title || importer.title} is yours to go on with. The original stays as it is.`)
  })
  return choose(() => reading.value, (one) => (one ? preview(one) : list()))

  function list() {
    /** @type {HTMLElement} */
    let rows
    return show(listed, (now) => {
      const found = () => { const w = query.value.toLowerCase().split(/\s+/).filter(Boolean); return now().sessions.filter((/** @type {Importable} */ s) => { const t = `${s.title} ${s.excerpt} ${s.directory}`.toLowerCase(); return w.every((x) => t.includes(x)) }) }
      const { some, end, more } = growing(found)
      const files = () => { const n = now().unreadable; return n ? h('p.help.pad', st('warn', n === 1 ? 'One file there holds no messages or cannot be read.' : `${count(n, 'file')} there hold no messages or cannot be read.`)) : null }
      return when(() => now().sessions.length > 0, () => [
        h('div.pad.adopt-top', search({ value: query, label: `Find a conversation of ${importer.title}`, focus: true, ondown: () => intoList(rows) }), h('p.help', () => `${now().folder} on ${now().host || 'the server'}`)),
        h('div.crows', { ref: (/** @type {any} */ x) => { rows = x }, 'data-rows': '', onfocusin: reaching(more), role: 'list', 'aria-label': `Conversations of ${importer.title}` },
          each(some, (s) => s.handle, (s) => h('button.crow', { type: 'button', 'data-row': '', tabindex: -1, onclick: () => { reading.value = s.peek() } },
            h('b.clip', () => oneLine(s.value.title) || 'Untitled conversation'), h('span.muted', { title: () => moment(s.value.modified) }, () => ago(s.value.modified)),
            h('span.muted.clip', () => s.value.directory), h('span.muted', () => count(s.value.messages, 'message'))), () => h('p.help.pad', 'None of them has these words.')), end),
        () => (now().more ? h('div.pad', button({ title: 'Show earlier ones', run: () => { pages.value++ } }, { small: true })) : null), files,
      ], () => [empty(`Nothing from ${importer.title}`, `It keeps no conversation in ${now().folder}${now().host ? ` on ${now().host}` : ''}.`, button({ title: 'Look again', run: () => listed.reload() })), files])
    }, { what: `The conversations of ${importer.title}` })
  }

  /** What is in a conversation, the newest part first. @param {Importable} one */
  function preview(one) {
    const offset = signal(-MESSAGES)
    const got = load(() => SessionService.Preview({ handle: one.handle, importer: importer.name, offset: offset.value, limit: MESSAGES }), { name: 'The conversation' })
    const imported = () => got.value?.imported ?? ''
    return h('div.adopt-one', { onkeydown: (/** @type {KeyboardEvent} */ e) => { if (e.key === 'Escape' && !e.defaultPrevented) { e.preventDefault(); e.stopPropagation(); reading.value = null } } },
      h('div.pad', h('h3', oneLine(one.title) || 'Untitled conversation'), h('p.help', [one.directory, count(one.messages, 'message'), moment(one.modified)].filter(Boolean).join(' · '))),
      show(got, (now) => [
        h('div.said-list', { tabindex: 0, 'aria-label': 'Messages', role: 'region' }, each(() => now().messages, (_, i) => `${now().offset + i}`, (m) => h('div.said-one', h('span.muted', () => (m.value.role === Role.USER ? 'Person' : importer.title)), h('p.pre', () => m.value.text)))),
        h('div.row.pad', h('span.help.grow', () => { const n = now(); return n.total ? `Messages ${n.offset + 1} to ${n.offset + n.messages.length} of ${n.total}${n.imported ? '. It is in icebath already.' : ''}` : 'Nothing was said in it.' }),
          () => (now().offset > 0 ? button({ title: 'Earlier', run: () => { offset.value = Math.max(0, now().offset - MESSAGES) } }, { small: true }) : null),
          () => { const n = now(), next = n.offset + n.messages.length; return next < n.total ? button({ title: 'Later', run: () => { offset.value = next } }, { small: true }) : null })], { what: 'The conversation' }),
      outcome(adopt),
      h('div.row.acts.pad',
        // One button that stays, so the focus stays on it while the server says whether the conversation is here already.
        button({ title: 'Take it over', run: () => { const id = imported(); if (!id) return void adopt.run(one, standing(shows)); close(); open({ id, profile: '' }) } }, { kind: 'go', action: adopt, focus: true, label: () => (imported() ? 'Open it' : 'Take it over') }),
        button({ title: 'Back to the list', run: () => { reading.value = null } }, { kind: 'ghost' })))
  }
}
