// The first moment after "Open in browser": it says how this browser got signed in, that this is the same server, profile and
// conversation, and whether the terminal is still there. It never holds the focus, so what the person types goes where it would without it.

import { WriteBar } from '../gen/sessions.js'
import { choose, h, when } from '../core/dom.js'
import { inject, signal } from '../core/signal.js'
import { useCommands } from '../core/keys.js'
import { ServerService } from '../gen/server.js'
import { SignIn, State, WebappService } from '../gen/webapp.js'
import { act } from '../link/act.js'
import { live } from '../link/live.js'
import { SHOWN, load } from '../link/load.js'
import { did } from '../link/outcome.js'
import { here } from '../link/here.js'
import { follow, ongoing, writing } from '../link/sessions.js'
import { icon } from '../ui/icons.js'
import { signOut } from '../link/server.js'
import { button, note, outcome, st } from '../ui/parts.js'

/** The launch this window came from, while its panel is open. @type {import('../core/signal.js').Signal<import('../link/host.js').Launch | null>} */
export const arrived = signal(/** @type {any} */ (null))
/** The launch this window came from, for as long as it lasts. @type {import('../core/signal.js').Signal<import('../link/host.js').Launch | null>} */
export const launched = signal(/** @type {any} */ (null))
/** Set once the person closed the line that says the terminal is gone. */
const dismissed = signal(false)

/** The state of the web client on the server. */
export const webapp = () => live(() => WebappService.Watch({}), { name: 'The web client' })

/** Keeps the web client on, or lets it close with its last browser. */
export const keepOn = () => act('Keep the web client on', (/** @type {boolean} */ on) => WebappService.Turn({ on }), (done) => did(done.note))

let resume = ''
/** Whether the page has to open something again, because the person signed in for it. It says so once. @param {string} name */
export function resumed(name) {
  if (!resume || resume !== name) return false
  resume = ''
  return true
}

/**
 * What a browser the terminal opened may not do, and the way to do it: the server lets it do what the terminal's connection may, and the password
 * allows the rest. It shows once one of the actions was refused for that.
 * @param {{ actions: import('../link/act.js').Action<any, any>[], back?: string }} o back names what the page opens again after the sign-in: it asks for it with
 *   resumed. What was typed has to be a draft for that.
 */
export function passwordWay({ actions, back = '' }) {
  const refused = () => actions.some((a) => a.outcome.value?.error?.code === 'permission_denied')
  return when(refused, () => {
    const state = webapp()
    const on = keepOn()
    const mine = () => state.value?.browsers.find((b) => b.current)
    const go = async () => {
      // A password signs in only while the web client is kept on.
      if (state.peek()?.state !== State.ON && (await on.run(true)).tone === 'bad') return
      resume = back
      signOut('Sign in with the server\'s password to go on with this.')
    }
    return when(() => mine()?.signIn === SignIn.LINK, () => h('div', note('warn', h('div.row.apart', h('span', 'A browser the terminal opened may not do this. One that signed in with the server\'s password may.'),
      button({ title: 'Sign in with the password', run: () => { go() } }, { small: true, action: on }))), outcome(on)))
  })
}

/**
 * Whether a terminal shows the conversation the window was opened from. The server tells who shows a conversation, and not who is attached to
 * it otherwise.
 * @param {string} session
 */
export function terminals(session) {
  const viewers = load(() => (session ? ServerService.Viewers({ sessionId: session, profile: here.profile.peek() }) : null), { every: 5000, name: 'Who shows this conversation' })
  return { viewers, attached: () => (viewers.value ? viewers.value.viewers.some((v) => v.kind === 'tui') : undefined) }
}

/** The panel over the page. */
export function arrival() {
  const shown = inject(SHOWN)
  return choose(() => ((shown?.value ?? true) ? launched.value : null), (from) => (from ? panel(from) : null))
}

/** Why this browser may not write in the conversation, in the order the server tells it apart. @type {Record<string, string>} */
const BARS = {
  [WriteBar.HELD]: 'Another window holds this conversation, so you follow it here and type there. It is free once that window closes, and a clone of it is yours at once.',
  [WriteBar.CLAIMED]: 'The window that held this conversation is gone, and the server keeps it a moment longer in case that window comes back. Then you can type here. A clone of it is yours at once.',
  [WriteBar.SERVER]: 'This conversation belongs to a chat app, a schedule or another conversation, so you follow it here. A clone of it is yours at once.',
  [WriteBar.PROCESS]: 'Another icebath process runs this conversation, so you follow it here. A clone of it is yours at once.',
}

/** @param {import('../link/host.js').Launch} from */
function panel(from) {
  const { attached: seen } = terminals(from.session)
  if (from.session) follow(from.profile, from.session)
  const holder = () => writing(from.session, from.profile).holder
  // The window that opened this browser holds the conversation, or shows it while this one holds it. A window that vanished keeps the
  // conversation for its grace period, and the server says when that is over.
  const attached = () => (!from.session ? undefined : holder() === 'launcher' || holder() === 'other' ? true : seen())
  const state = webapp()
  const keep = keepOn()
  /** This browser holds the conversation although the terminal is there: it was back first after the server started again. */
  const took = () => !!from.session && !!attached() && holder() === 'here'
  /** The terminal is on another computer than the server, so it could not sign this browser in. */
  const away = !from.ticket
  const name = from.terminal ? `Terminal on ${from.terminal}` : 'Terminal'
  const temporary = () => state.value?.state === State.SESSION
  const keepButton = (/** @type {'' | 'ghost'} */ kind) => () => (temporary() ? button({ title: 'Keep the web client on', run: () => keep.run(true) }, { kind, small: kind === '', action: keep }) : null)
  useCommands(() => (arrived.value ? [{ title: 'Carry on', key: 'Escape', hidden: true, run: () => { arrived.value = null } }] : []))
  return choose(() => (arrived.value ? 'open' : took() && !dismissed.value ? 'took' : attached() === false && !dismissed.value ? 'gone' : ''), (now) => {
    if (now === 'took') {
      return h('section.arrive', note('', h('div.gone', h('div.grow', h('strong', 'This browser holds the conversation now.'), h('br'),
        'It was back first after the server started again. The terminal that opened this page sees everything and cannot write in it until this browser is closed. It can clone the conversation and go on in the clone.'),
      h('div.gone-acts', button({ title: 'Dismiss', run: () => { dismissed.value = true } }, { kind: 'ghost', small: true })))))
    }
    if (now === 'open') {
      const session = () => ongoing.value?.sessions.find((s) => s.sessionId === from.session)
      return h('section.arrive', { 'aria-label': 'Opened from the terminal' }, h('div.hand.brackets',
        h('section', h('h2', h('span', icon('term'), name), () => (attached() === undefined && from.session ? null : attached() === false ? st('off', 'closed') : st('on', from.session ? 'still attached' : 'opened this page'))),
          h('div.mini', { hidden: () => !from.session && !from.draft }, () => {
            const s = session()
            return [
              s ? [h('u', '●'), ' ', h('b', s.title || s.preview || 'This conversation'), '\n'] : from.session ? [h('u', '●'), ' ', h('b', 'This conversation'), '\n'] : null,
              s?.waiting ? ['  ', h('b', 'waits for you'), '\n'] : s?.activity ? [h('u', '┃'), ` ${s.activity}\n`] : null,
              from.draft ? [h('u', '>'), ` ${from.draft.split('\n')[0]}\n`] : null,
              s?.model ? ['  ', h('b', s.model), s.providerTitle ? ` · ${s.providerTitle}` : ''] : null,
            ]
          }),
          from.session || from.draft ? null : h('p.help', 'It stays as it is. What you change here shows there too.'),
          away ? h('p.help', 'It is on another computer than the server.') : null),
        h('i.cut'),
        h('section', h('h2', h('span', icon('web'), 'This browser'), st('ok', 'signed in')),
          h('p.prose', `${from.by === 'link' ? 'Your terminal signed you in.' : from.by === 'password' ? 'You signed in with the server\'s password.' : 'This browser was signed in already.'} This is the same ${from.session ? 'conversation, on the same server' : 'server and profile'}`, () => (from.draft ? (writing(from.session, from.profile).can === false ? ', and what you were typing is kept below.' : ', and what you were typing is in the box below.') : '.')),
          h('p.help', () => (from.session ? (writing(from.session, from.profile).can === false ? BARS[writing(from.session, from.profile).bar] ?? 'You follow this conversation here. A clone of it is yours at once.'
              : took() ? 'This browser holds the conversation now, because it was back first after the server started again. The terminal sees everything and cannot write in it until this browser is closed. It can clone it.' : writing(from.session, from.profile).can ? 'Type in either window. Both show everything.' : 'Both windows show everything.') : `You are in the profile ${here.profile.value}.`)),
          h('div.row.acts', button({ title: 'Carry on', key: 'Escape', run: () => { arrived.value = null } }, { kind: 'go', register: false, label: 'Carry on' }), keepButton('ghost')))))
    }
    if (now === 'gone') {
      return h('section.arrive', note('warn', h('div.gone', h('div.grow', h('strong', 'The terminal that opened this page has closed.'), h('br'),
        'Nothing stopped, and you are still signed in here. To go on in a terminal, run ', h('code', 'icebath'), directory(from.session), '.'),
      h('div.gone-acts', keepButton(''), button({ title: 'Dismiss', run: () => { dismissed.value = true } }, { kind: 'ghost', small: true })))),
      () => (temporary() ? h('p.help.after', 'The web client was opened for one visit. It closes when this browser leaves, unless you keep it on.') : null))
    }
    return null
  })
}

/** The folder of the conversation, where the person finds it again. @param {string} session */
function directory(session) {
  return () => {
    const folder = ongoing.value?.sessions.find((s) => s.sessionId === session)?.directory
    return folder ? [' in ', h('code', folder)] : null
  }
}
