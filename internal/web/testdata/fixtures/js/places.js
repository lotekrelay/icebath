// The places of the tests: the real Settings and the real conversation, and one page of each kind in the others, so the shell is tested with all nine.
import { settings } from './settings/place.js'
import { chat } from './chat/place.js'
import { others } from './fixtures/others.js'

export const places = [settings, chat, ...others]
