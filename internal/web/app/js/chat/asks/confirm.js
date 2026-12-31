// A command this client performs itself asks for the person's word through the server (AgentService.Confirm): the question stands with the other
// requests of the conversation, and a person who told the server not to ask about such commands is not asked.

import { AgentService } from '../../gen/plugins_agent.js'
import { act } from '../../link/act.js'
import { did, note, worked } from '../../link/outcome.js'

/** @param {import('../chat.js').Chat} chat */
export function confirmation(chat) {
  let yes = false
  const action = act('Ask before it happens', (/** @type {string} */ command, /** @type {string} */ detail) => AgentService.Confirm({ sessionId: chat.id, profile: chat.profile, command, detail }), (a) => {
    yes = a.ok
    return a.ok ? did(a.note.trim()) : note(a.note.trim() || 'Nothing was changed.')
  })
  return {
    action,
    /** Resolves to whether to go on. The answer can come much later, so whoever asks notes the conversation first and goes on in that one. @param {string} command It is named like a slash command, without the slash. @param {string} detail What it removes or resets. */
    async ask(command, detail) { yes = false; const o = await action.run(command, detail); return worked(o) && yes },
  }
}
