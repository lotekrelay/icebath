// The conversation and the profile something was set off in. What takes several calls keeps to them from its start to its end, however often the
// person goes somewhere else meanwhile.

import { untrack } from '../../core/signal.js'

/** @typedef {ReturnType<typeof whereOf>} Where */

/** @param {import('../chat.js').Chat} chat */
export function whereOf(chat) {
  const { id, profile } = untrack(() => ({ id: chat.id, profile: chat.profile }))
  return {
    id, profile,
    /** Whether the page still shows it, under the session it goes on in by now. Only then may an answer write into the field. */
    shows: () => untrack(() => chat.profile === profile && chat.id === chat.became(id)),
  }
}
