// Which conversation something is about. It is taken once when the person sets something off, and what comes back later is only put into the page
// while the page still shows that conversation.

import { untrack } from '../../core/signal.js'

/** @typedef {{ readonly id: string, readonly profile: string }} Spot */

/** The conversation the page shows now. @param {import('../chat.js').Chat} chat @returns {Spot} */
export const spotOf = (chat) => untrack(() => ({ id: chat.id, profile: chat.profile }))

/** Whether the page still shows it. @param {import('../chat.js').Chat} chat @param {Spot} at */
export const stands = (chat, at) => { const now = spotOf(chat); return now.id === at.id && now.profile === at.profile }
