// What the store of the conversations has to say once, such as that it set a damaged file aside.

import { effect, untrack } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { act } from '../../link/act.js'
import { tell } from '../../link/desk.js'
import { here } from '../../link/here.js'
import { did } from '../../link/outcome.js'

/** Asks for the notices after each hello and for each profile. The server gives each one to a window once. */
export function notices() {
  const read = act('Read the notices of the conversations', () => SessionService.Notices({}), (a) => {
    for (const said of a.notices) tell({ tone: 'warn', title: 'From the server', said })
    return did()
  })
  effect(() => { if (here.epoch.value && here.profile.value) untrack(() => { read.run() }) })
}
