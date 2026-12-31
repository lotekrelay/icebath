// The places of the client, in the order of the top line. A place is one import and one entry here, and everything else about it is in its own folder.

import { automations } from './automations/place.js'
import { chat } from './chat/place.js'
import { messaging } from './messaging/place.js'
import { models } from './models/place.js'
import { safety } from './safety/place.js'
import { settings } from './settings/place.js'
import { system } from './system/place.js'
import { tasks } from './tasks/place.js'
import { toolbox } from './toolbox/place.js'

export const places = [chat, tasks, automations, messaging, toolbox, models, safety, system, settings]
