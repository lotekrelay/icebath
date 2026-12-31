// What the parts of the Tools page share.

import { ToolService } from '../../gen/tools.js'
import { act } from '../../link/act.js'
import { did, failed, partly } from '../../link/outcome.js'

/** @typedef {import('../../gen/tools.js').ListResponse} Listing */
/** @typedef {import('../../link/load.js').Source<Listing>} Source */

/** Turns tools on or off by their names, or by the name of a toolset. A word the server did not know is said. _at names the part of the page that asked. @param {Source} list */
export const turning = (list) => act('Turn tools on or off', (/** @type {string[]} */ words, /** @type {boolean} */ on, /** @type {string} */ _at) => ToolService.Turn({ words, on }), (a) => {
  list.reload()
  const unknown = a.unknown.length ? `The server knows no tool called ${a.unknown.join(', ')}.` : ''
  return !unknown ? did(a.said) : a.turned.length ? partly(a.said, { detail: unknown }) : failed(a.said || unknown)
})
