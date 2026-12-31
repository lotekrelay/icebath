// Which message of the person the model still has, and with what text.
//
// Edit and Branch take a message by the ID the transcript shows. Whether a summary took it is told by Prompts alone, which lists what the model has,
// under IDs of its own after a summary. So the two are joined by the time the message was written.

import { SessionService } from '../gen/sessions.js'

/** @typedef {import('../gen/sessions.js').Prompt} Prompt */
/** @typedef {import('../gen/sessions.js').Message} Message */

/** The call that lists what promptOf looks in. @param {{ id: string, profile: string }} at */
export const prompts = ({ id, profile }) => SessionService.Prompts({ id, profile })

/**
 * The prompt a message of the person is, null when the model no longer has it: a summary took it, so it cannot be edited, and a branch from
 * before it is the way there.
 * @param {readonly Prompt[]} all @param {Message} m
 */
export function promptOf(all, m) {
  const at = m.time?.getTime()
  return all.find((p) => p.time && p.time.getTime() === at) ?? (m.time ? null : all.find((p) => p.id === m.id) ?? null)
}
