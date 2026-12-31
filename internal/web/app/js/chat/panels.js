// Every panel of a conversation, by the name it has in the address (?panel=history).

import { chatsPanel, recapPanel } from './chats/panels.js'
import { linesPanel } from './compose/lines.js'
import { queuePanel } from './compose/queue.js'
import { agentsPanel } from './agents/agents.js'
import { goalPanel } from './agents/goal.js'
import { contextPanel } from './ground/context.js'
import { folderPanel } from './ground/folder.js'
import { historyPanel } from './ground/history.js'
import { processesPanel } from './ground/processes.js'
import { usagePanel } from './ground/usage.js'
import { defaultsPanel } from './knobs/defaults.js'
import { settingsPanel } from './knobs/settings.js'
import { readerPanel } from './log/reader.js'
import { voicePanel } from './speak/panel.js'

/** @type {Record<string, import('./part.js').Panel>} */
export const panels = {
  chats: chatsPanel, recap: recapPanel, queue: queuePanel, lines: linesPanel, agents: agentsPanel, goal: goalPanel, context: contextPanel, usage: usagePanel, history: historyPanel,
  processes: processesPanel, folder: folderPanel, settings: settingsPanel, defaults: defaultsPanel, voice: voicePanel, reader: readerPanel,
}
