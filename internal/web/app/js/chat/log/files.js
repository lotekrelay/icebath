// The files of a conversation read from the server part by part: what a result saved (ToolService.Saved), and a file of the folder the
// conversation works in (WorkspaceService.Stream).

import { ToolService } from '../../gen/tools.js'
import { WorkspaceService } from '../../gen/plugins_workspace.js'
import { task } from '../../link/act.js'
import { did, failed } from '../../link/outcome.js'

/** How far a file was read. parts holds its bytes in order. @typedef {{ parts: Uint8Array[], got: number, size: number, type: string }} Got */

/** @param {Got | undefined} shown @param {Uint8Array} data @param {number} size @param {string} type @returns {Got} */
function more(shown, data, size, type) {
  const parts = shown?.parts ?? []
  if (data.length) parts.push(data)
  return { parts, got: (shown?.got ?? 0) + data.length, size: Math.max(shown?.size ?? 0, size), type: type || shown?.type || '' }
}

/** Reads a file a stored result saved. Run it with the ID of the message and the path as the result names it. @param {import('./spot.js').Spot} at The conversation it belongs to. */
export const savedFile = (at) => task('Read the saved file', (/** @type {number} */ message, /** @type {string} */ path) => ToolService.Saved({ profile: at.profile, sessionId: at.id, message, path }), {
  progress: (/** @type {Got | undefined} */ shown, m) => more(shown, m.data, m.size, m.mimeType),
  outcome: (m) => (m.expired ? failed(m.expired) : m.done ? did() : null),
})

/** Reads a file where the commands of the conversation run. @param {import('./spot.js').Spot} at */
export function folderFile(at) {
  let size = 0, got = 0
  return task('Read the file', (/** @type {string} */ path) => { size = got = 0; return WorkspaceService.Stream({ scope: { profile: at.profile, sessionId: at.id }, path }) }, {
    progress: (/** @type {Got | undefined} */ shown, m) => more(shown, m.chunk, m.size, ''),
    // Only the first message has the size. The file is whole once that much came.
    outcome: (m) => { size = m.size || size; got += m.chunk.length; return got >= size ? did() : null },
  })
}

/** The types a browser shows, by the end of a file's name. @type {Record<string, string>} */
const types = { png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', avif: 'image/avif', bmp: 'image/bmp', svg: 'image/svg+xml', ico: 'image/x-icon', mp4: 'video/mp4', m4v: 'video/mp4', mov: 'video/quicktime', webm: 'video/webm', mp3: 'audio/mpeg', wav: 'audio/wav', ogg: 'audio/ogg', opus: 'audio/ogg', m4a: 'audio/mp4', flac: 'audio/flac' }
/** The type of a medium: what is known of it, else what its name says. @param {string} known @param {string} path */
export const typeOf = (known, path) => (known && !known.endsWith('/*') && known !== 'application/octet-stream' && !known.startsWith('text/') ? known : types[path.split('.').at(-1)?.toLowerCase() ?? ''] || known)
