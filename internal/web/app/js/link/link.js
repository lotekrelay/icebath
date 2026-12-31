// The only way pages reach the server. See README.md for what each of these is for.

import { keepWaiting } from './queue.js'
import { startReports } from './presence.js'
import { answerOwn } from './own.js'
import { attend, connect } from './server.js'

export { load, SHOWN } from './load.js'
export { live, listed, signals } from './live.js'
export { act, task, pipe, parts } from './act.js'
export { did, note, partly, failed, asks, worked, words } from './outcome.js'
export { onChange } from './changes.js'
export { Refusal, Detail } from './refusal.js'
export { unpack } from './schema.js'
export { here } from './here.js'
export { connect, enter, moveTo, ownLanguage, profiles, readProfiles, relearn, renamedTo, signOut, spoken } from './server.js'
export { ask, tell, dismiss, want, asked, notices, wanted } from './desk.js'
export { waiting } from './queue.js'
export { follow, show, ongoing, writing } from './sessions.js'
export { lastInput } from './presence.js'

/**
 * Starts the link: the connection and everything that lasts as long as the window.
 * @param {{ features: string[], version: string, profile?: string }} options features are the client features the pages bring.
 */
export function start(options) {
  attend()
  startReports()
  keepWaiting()
  answerOwn(options.version)
  connect(options)
}
