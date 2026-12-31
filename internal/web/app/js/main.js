// Where the client starts: it takes the launch out of the address, signs in with it, connects, and shows the window or the door.

import './core/rows.js'
import './core/theme.js'
import { choose, h, mount } from './core/dom.js'
import { arrive } from './core/focus.js'
import { go, replacing, startRouter } from './core/router.js'
import { effect, root, signal } from './core/signal.js'
import { here } from './link/here.js'
import { BASE, redeem, takeLaunch } from './link/host.js'
import { start } from './link/link.js'
import { spoken } from './link/server.js'
import { places } from './places.js'
import { arrived, launched } from './shell/arrival.js'
import { messageDraft, openChat, openTarget } from './shell/nav.js'
import { register, special } from './shell/registry.js'
import { shell } from './shell/shell.js'
import { door } from './shell/signin.js'
import { word } from './ui/icons.js'
import { note, st } from './ui/parts.js'

const why = signal('')
/**
 * A launch that could not sign this browser in: one from a terminal whose server is on another computer, which gets no ticket, or one whose
 * ticket was used already. It is kept in memory alone until the person signed in, and goes with the page.
 * @type {import('./link/host.js').Launch | null}
 */
let kept = null
/** Whether the person had to sign in on this page. */
let asked = false

async function begin() {
  // The ticket leaves the address and the history before anything else happens.
  const launch = takeLaunch()
  startRouter(BASE)
  register(places)
  if (launch?.ticket) {
    const entry = await redeem(launch.ticket)
    if (entry.ok) land({ ...launch, by: 'link' })
    else { why.value = entry.said; kept = launch }
  } else kept = launch
  root(() => effect(() => { document.documentElement.lang = here.language.value || spoken.value?.id || 'en' }))
  start({ features: ['action.open', ...(special.widgets ? ['widgets'] : [])], version: document.querySelector('meta[name=icebath-version]')?.getAttribute('content') ?? '', profile: launch?.profile })
  mount(document.body, () => choose(() => (here.phase.value === 'out' ? 'door' : here.epoch.value ? 'window' : 'wait'), (now) => {
    if (now === 'door') { asked = true; queueMicrotask(() => arrive(() => document.body)); return door(why) }
    if (now === 'window' && kept) {
      const launch = { ...kept, by: /** @type {'password' | 'before'} */ (asked ? 'password' : 'before') }
      kept = null
      land(launch)
    }
    return now === 'window' ? shell() : waiting()
  }))
}

/** Opens what a launch asks for, once this browser is signed in. @param {import('./link/host.js').Launch} launch */
function land(launch) {
  launched.value = launch
  arrived.value = launch
  // The page of a launch is where the history begins, so Esc never leads back to the launch.
  replacing(() => toPage(launch))
}

/** Goes to what the terminal showed, with what was typed there. @param {import('./link/host.js').Launch} launch */
function toPage(launch) {
  const { to, arg, session, draft, more } = launch
  if ((!to && (session || draft)) || (special.console && to === special.console.id)) return void openChat({ session, text: draft || undefined })
  // What was typed waits in the conversation it was typed for.
  if (draft) messageDraft(session).value = draft
  if (to && openTarget(to, arg) && Object.keys(more).length) {
    const at = new URL(location.href)
    for (const [k, v] of Object.entries(more)) at.searchParams.set(k, v)
    go(at.href)
  }
}

/** What shows until the server answered. */
const waiting = () => h('div.waitroom', { role: 'status' }, h('div.word', word()), () => (here.why.value ? note('warn', here.why.value, ' It is tried again by itself.') : st('run', 'Connecting to the server')))

begin()
