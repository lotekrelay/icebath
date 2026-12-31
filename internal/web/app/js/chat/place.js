// The Chat place: the conversation, and everything about it.

import { chatPage } from './page.js'
import { lastShown } from './chat.js'
import { waiting } from '../link/queue.js'

/** The settings sections and keys the conversation owns. knobs/defaults.js shows them. */
export const SECTIONS = ['sessions', 'media', 'context', 'prompt_cache', 'references', 'tools.checkpoints', 'tools.terminal.line_shell', 'agent.busy_input_mode']

/** Opens a panel on the conversation that showed last. @param {string} panel @param {string} [about] */
const beside = (panel, about = '') => ({ item: lastShown.peek().id, more: { profile: lastShown.peek().profile, panel, about } })

/** @type {import('../shell/registry.js').Place} */
export const chat = {
  id: 'chat', title: 'Chat', letter: 'c',
  count: () => { const n = waiting.value.length; return n ? { n, need: true } : null },
  pages: [{
    id: 'chat', title: 'Chat', console: true, aliases: ['conversation', 'sessions', 'history', 'message', 'agent'],
    // model, usage and goals name a page of another place too. A command sent in the conversation opens the panel for them all the same.
    targets: ['talk', 'resume', 'search', 'reasoning', 'personality', 'agents', 'queue', 'rollback', 'history', 'context', 'processes', 'size', 'agent.aliases', 'agent.quick_commands', 'agent.personalities'],
    areas: SECTIONS,
    services: ['icebath.plugins.agent.v1.AgentService', 'icebath.sessions.v1.SessionService', 'icebath.plugins.checkpoints.v1.CheckpointService', 'icebath.plugins.workspace.v1.WorkspaceService',
      'icebath.references.v1.ReferencesService', 'icebath.slash.v1.SlashService', 'icebath.speech.v1.VoiceService'],
    open: (argument, target) => {
      switch (target.replace(/^\//, '').replace(/-(?=commands$)/, '_')) {
        case 'resume': case 'search': return beside('chats', argument)
        case 'agents': case 'queue': case 'context': case 'processes': return beside(target, argument)
        case 'history': return beside('history', argument && `message ${argument}`)
        case 'rollback': return beside('history', 'checkpoints')
        case 'size': return beside('context', 'prompt')
        case 'talk': return beside('voice', argument)
        case 'reasoning': case 'personality': return beside('settings', target)
        case 'agent.aliases': case 'agent.quick_commands': case 'agent.personalities': return beside('settings', 'shortcuts')
      }
      return { item: argument }
    },
    setting: (key) => ({ ...beside('defaults'), more: { ...beside('defaults').more, setting: key } }),
    view: chatPage,
  }],
}
