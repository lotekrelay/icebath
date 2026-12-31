// Who may message the agent in chat apps, as the server has it: one copy for the pages of this place and for the number beside them.

import { root } from '../core/signal.js'
import { AccessService } from '../gen/gateway_access.js'
import { load } from '../link/load.js'

/** @typedef {import('../link/load.js').Source<import('../gen/gateway_access.js').ListResponse>} Source */

/** @type {Source | null} */
let one = null
/** Who has access. The server says when somebody asks, and requests run out by themselves, so it is read again now and then. @returns {Source} */
export const access = () => (one ??= root(() => load(() => AccessService.List({}), { name: 'Who has access', topics: ['pairing', 'platforms'], every: 30_000 })))
/** How many people wait for a decision. */
export const asking = () => { const n = access().value?.pending.length ?? 0; return n ? { n, need: true } : null }

/**
 * What approving a person lets them do, for the question before it. AccessService has no words for it yet. Once it does, they are shown here.
 * @param {string} app The name of the chat app. @param {string} id The person's ID there.
 */
export const grants = (app, id) => `They can message the agent in ${app}, and it answers them, until you remove them. The name is what the chat app gives, so check the ID if you are not sure: ${id}.`
