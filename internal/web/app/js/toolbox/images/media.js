// Pictures and videos as media. Their bytes come through the client's own connection, and the page shows them from an address of its own (blob:),
// the only one beside the server's that the page may load from. Only types that a browser draws without running anything are shown: an SVG
// can hold a program, so it is offered as a file.

import { h } from '../../core/dom.js'
import { onCleanup, signal } from '../../core/signal.js'
import { GenerateService } from '../../gen/plugins_generate.js'
import { ToolService } from '../../gen/tools.js'
import { task } from '../../link/act.js'
import { did, failed } from '../../link/outcome.js'
import { saveFile } from '../../ui/download.js'
import { bytes } from '../../ui/format.js'
import { button, outcome, st } from '../../ui/parts.js'

const drawn = new Set(['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/avif', 'image/bmp'])
const played = new Set(['video/mp4', 'video/webm', 'video/ogg', 'video/quicktime', 'audio/mpeg', 'audio/ogg', 'audio/wav', 'audio/wave', 'audio/mp4', 'audio/webm'])

/** The bare type, such as image/png. @param {string} type */
const bare = (type) => type.split(';')[0].trim().toLowerCase()
/** @param {string} type */
export const kindOf = (type) => (drawn.has(bare(type)) ? 'image' : played.has(bare(type)) ? (bare(type).startsWith('audio/') ? 'audio' : 'video') : '')

/** What a data URL holds, null when it is none. The page may not load such an address, so its bytes are taken out of it. @param {string} url */
export function fromData(url) {
  const m = /^data:([^;,]*)(?:;[^,]*)?,/.exec(url)
  if (!m || !/;base64,/.test(m[0])) return null
  const raw = atob(url.slice(m[0].length))
  return { type: bare(m[1]), data: Uint8Array.from(raw, (c) => c.charCodeAt(0)) }
}

/** @typedef {{ type: string, data: Uint8Array }} File_ */

/** Draws a file. Its address goes when the part of the page does. @param {File_} file @param {string} alt */
export function media(file, alt) {
  const kind = kindOf(file.type)
  if (!kind) return h('p.help', `This is a file of the type ${file.type || 'nobody named'}, which the page does not show. It can be saved.`)
  const url = URL.createObjectURL(new Blob([/** @type {any} */ (file.data)], { type: bare(file.type) }))
  onCleanup(() => URL.revokeObjectURL(url))
  const broken = signal(false)
  const lost = () => { broken.value = true }
  return [kind === 'image' ? h('img', { src: url, alt, hidden: broken, onerror: lost }) : h(kind, { src: url, controls: true, 'aria-label': alt, hidden: broken, onerror: lost }),
    () => (broken.value ? h('p.help', st('fail', 'The browser could not draw this file.')) : null)]
}

/** @param {File_} file @param {string} name */
export const keep = (file, name) => saveFile(name, [/** @type {any} */ (file.data)], file.type)

/** @param {Uint8Array[]} parts */
function joined(parts) {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0))
  let at = 0
  for (const p of parts) { out.set(p, at); at += p.length }
  return out
}

/** Where a file of a conversation is. @typedef {{ session: string, message: number, path: string }} Where */

/**
 * A picture small enough for a list, turned upright and made a PNG by the server whatever the file is.
 * @param {Where} at @param {number} size
 */
export function small(at, size) {
  /** @type {Uint8Array[]} */
  const parts = []
  const file = signal(/** @type {File_ | null} */ (null))
  const read = task('Show the picture', () => { parts.length = 0; return GenerateService.Preview({ sessionId: at.session, path: at.path, width: size, height: size }) }, {
    progress: (/** @type {{ type: string } | undefined} */ seen, m) => { if (m.data.length) parts.push(m.data); return m.mimeType ? { type: m.mimeType } : seen },
    outcome: (m) => { if (m.expired) return failed(m.expired); if (!m.done) return null; file.value = { type: read.progress.peek()?.type ?? 'image/png', data: joined(parts) }; return did() },
  })
  return { read, file }
}

/** The whole file as it was saved. @param {Where} at */
export function whole(at) {
  /** @type {Uint8Array[]} */
  const parts = []
  const file = signal(/** @type {File_ | null} */ (null))
  const read = task('Read the file', () => { parts.length = 0; return ToolService.Saved({ sessionId: at.session, message: at.message, path: at.path }) }, {
    progress: (/** @type {{ got: number, size: number, type: string } | undefined} */ seen, m) => { if (m.data.length) parts.push(m.data); return { got: (seen?.got ?? 0) + m.data.length, size: m.size || seen?.size || 0, type: m.mimeType || seen?.type || '' } },
    outcome: (m) => { if (m.expired) return failed(m.expired); if (!m.done) return null; file.value = { type: m.mimeType || read.progress.peek()?.type || '', data: joined(parts) }; return did() },
  })
  /** How much of it came, with a way to stop. */
  const reading = () => [() => (read.pending.value ? h('div.row', st('run', `${bytes(read.progress.value?.got ?? 0)} of ${bytes(read.progress.value?.size ?? 0)}`), button({ title: 'Stop', run: () => read.stop() }, { small: true, kind: 'ghost' })) : null), outcome(read)]
  return { read, file, reading }
}
