// The window's connection: it opens the socket, says hello, holds the profile, and does all of it again when the server went away and came
// back. Everything else follows here.epoch.

import { choice, draft } from '../core/store.js'
import { batch, effect, onCleanup, root, signal, untrack } from '../core/signal.js'
import { ListResponse, ProfileService } from '../gen/profile.js'
import { LanguageService } from '../gen/languages.js'
import { ServerService } from '../gen/server.js'
import { open, send } from './call.js'
import { closeQuestions, tell } from './desk.js'
import { here, moved, named } from './here.js'
import { CLIENT, Closed, Socket, known, renewed, signOut as endSession } from './host.js'
import { Refusal, refused } from './refusal.js'
import { unpack } from './schema.js'

/** The kinds of request this client answers. The first two are its own checks and its own part of the status report. */
const ANSWERS = ['doctor', 'status', 'approval', 'browser_code', 'clarify', 'secret', 'sudo']
/** How long the server may stay silent on an open socket before the window asks whether it is there. */
const QUIET = 120_000
const PING_WAIT = 15_000

/** The language the person chose for this browser, empty to follow the profile. */
export const ownLanguage = choice('language', '')
/** The profile of this tab, kept when the page is loaded again. */
const lastProfile = draft('profile', '')

/** What List of the profiles answered last. @type {import('../core/signal.js').Signal<import('../gen/profile.js').ListResponse | null>} */
export const profiles = signal(/** @type {any} */ (null))
/** The language the window speaks, with its direction. @type {import('../core/signal.js').Signal<import('../gen/languages.js').PickResponse | null>} */
export const spoken = signal(/** @type {any} */ (null))

let features = /** @type {string[]} */ ([])
let version = ''
let pausing = 0
let attempt = 0
/** @type {ReturnType<typeof setTimeout> | undefined} */
let again

/**
 * Connects the window. It keeps trying until the server answers or this browser turns out to be signed out.
 * @param {{ features: string[], version: string, profile?: string }} options
 */
export function connect(options) {
  features = options.features
  version = options.version
  named(options.profile || lastProfile.peek())
  here.doubt = look
  root(() => {
    // A profile a launch names is kept only once this browser is signed in.
    effect(() => { if (here.epoch.value) lastProfile.value = here.profile.value })
    let first = true
    effect(() => {
      ownLanguage.value
      if (first) { first = false; return }
      untrack(() => { if (here.phase.peek() === 'on') speak() })
    })
  })
  setInterval(watch, 5000)
  addEventListener('online', () => retry(0))
  document.addEventListener('visibilitychange', () => { if (!document.hidden && here.phase.peek() === 'lost') retry(0) })
  join()
}

/** Tries to connect after a pause, in place of a try that waits already. @param {number} pause */
function retry(pause) {
  if (here.phase.peek() === 'on' || here.phase.peek() === 'out') return
  clearTimeout(again)
  again = setTimeout(join, pause)
}

/** @param {string} why */
function fall(why) {
  batch(() => {
    if (here.epoch.peek() > 0) here.phase.value = 'lost'
    here.why.value = why
  })
  // The pause starts at half a second and doubles up to five, half of it at random so that windows do not all ask at once.
  pausing = Math.min(pausing ? pausing * 2 : 500, 5000)
  retry(pausing / 2 + Math.random() * pausing / 2)
}

/** @param {string} [why] */
function leave(why = '') {
  clearTimeout(again)
  attempt++
  here.socket?.close()
  here.socket = null
  batch(() => { here.phase.value = 'out'; here.why.value = why })
}

/** Ends this browser's session and goes to the sign-in page. The page that shows stays in the address. @param {string} [why] What the sign-in page says about it. */
export async function signOut(why = '') {
  await endSession()
  leave(why)
}

/** Connects after a sign-in. */
export function enter() {
  pausing = 0
  here.phase.value = 'joining'
  join()
}

async function join() {
  if (!known()) return leave()
  const mine = ++attempt
  here.socket?.close()
  here.socket = null
  const socket = new Socket((code, why) => {
    if (here.socket !== socket) return
    here.socket = null
    if (code === Closed.SIGNED_OUT) return renewed(socket.key) ? fall('This browser signed in again in another tab.') : leave(why)
    fall(code === Closed.STOPPING ? 'The server is restarting.' : 'The connection to the server was lost.')
  })
  const opened = await socket.ready
  if (mine !== attempt) return socket.close()
  try {
    // A socket that is refused does not say why, so a plain call tells a server that is gone from one that does not know this browser.
    if (!opened) {
      await send(ServerService.Ping({}), { bare: true, wait: PING_WAIT })
      return fall('The server answers, but it did not take the connection of this window.')
    }
    const answer = await hello()
    if (mine !== attempt) return socket.close()
    here.socket = socket
    const listed = answer.parts.map((part) => unpack(part, ListResponse)).find(Boolean) ?? null
    await speak()
    if (mine !== attempt || socket.over) return
    pausing = 0
    batch(() => {
      here.hello.value = answer
      if (listed) {
        profiles.value = listed
        if (!here.profile.peek()) named(listed.active)
      }
      here.run.value = String(answer.health?.since?.getTime() ?? '')
      here.why.value = ''
      here.phase.value = 'on'
      here.epoch.value++
    })
  } catch (error) {
    if (mine !== attempt) return
    const r = refused(error)
    socket.close()
    if (r.code === 'unauthenticated') return renewed(socket.key) ? fall(r.message) : leave(r.message)
    fall(r.message)
  }
}

/** Says hello with everything the client is and answers. */
async function hello() {
  const declare = {
    serverRequests: true, handledRequests: ANSWERS, clientFeatures: features,
    client: { ...CLIENT, version: version.replace(/[^!-~]/g, '').slice(0, 64) },
  }
  try {
    return await send(ServerService.Hello({ declare }))
  } catch (error) {
    const r = refused(error)
    if (r.code === 'not_found' && here.profile.peek()) {
      await rehome()
      return send(ServerService.Hello({ declare }))
    }
    // A label the server refuses never costs the window its requests.
    if (r.code === 'invalid_argument') return send(ServerService.Hello({ declare: { ...declare, client: null } }))
    throw r
  }
}

/** Finds where the window's profile went: the profile that had its name before, else the default one. */
async function rehome() {
  const listed = await send(ProfileService.List({}), { bare: true })
  const name = here.profile.peek()
  const renamed = listed.profiles.find((p) => p.previousNames.includes(name))
  batch(() => { profiles.value = listed; if (renamed) named(renamed.name); else leaveFor(listed.defaultProfile) })
}

/** Asks which language the window speaks: the person's own choice, the profile's, the browser's, English. */
async function speak() {
  try {
    const picked = await send(LanguageService.Pick({ own: ownLanguage.peek(), computer: [...navigator.languages] }))
    batch(() => { spoken.value = picked; here.language.value = picked.id })
  } catch (error) {
    // The window works without a language of its own: the server writes in the profile's.
    if (refused(error).code === 'unauthenticated') throw error
  }
}

/** Asks for the language again, such as after the profile's language changed. */
export const relearn = () => speak()

/** Looks whether the server is still there. The socket closes when it is not, which starts the search for it. */
async function look() {
  const { socket } = here
  if (!socket || looking) return
  looking = true
  try {
    await send(ServerService.Ping({}), { bare: true, wait: PING_WAIT })
  } catch (error) {
    const r = refused(error)
    if (r.code === 'unauthenticated') leave(r.message)
    else if (here.socket === socket) socket.close()
  } finally { looking = false }
}
let looking = false

let ticked = Date.now()
/** Asks a silent server whether it is there, and looks at once when the computer slept. */
function watch() {
  const slept = Date.now() - ticked > 15_000
  ticked = Date.now()
  if (!here.socket) { if (slept) retry(0); return }
  if (slept || performance.now() - here.socket.heardAt > QUIET) {
    here.socket.heardAt = performance.now()
    look()
  }
}

/** Moves the window to another profile. The server says whether it may. @param {string} name */
export function moveTo(name) {
  const from = here.profile.peek()
  if (!name || name === from) return
  // The questions first: the dialogs close with the move, and a question that was closed that way would say nothing.
  closeQuestions(from, name)
  moved(name)
}

/** The window's own profile has another name now. What was typed and asked in it stays. @param {string} name */
export function renamedTo(name) { if (name) named(name) }

/** The window's profile is gone, so it goes on in another one and says so. @param {string} name */
function leaveFor(name) {
  const from = here.profile.peek()
  if (!name || name === from) return
  moveTo(name)
  tell({ tone: 'warn', said: `The profile ${from} is gone. This window works in ${name} now.` })
}

/** Reads the profiles again. */
export async function readProfiles() {
  profiles.value = await send(ProfileService.List({}))
}

/** Holds the window on its profile, so the server keeps the window and says when the profile is renamed or deleted. */
export function attend() {
  let pause = 1000
  root(() => effect(() => {
    const profile = here.profile.value
    if (!here.epoch.value || here.phase.value !== 'on' || !profile) return
    let ended = false
    /** @type {ReturnType<typeof setTimeout>} */
    let timer
    /** @type {{ cancel: () => void } | null} */
    let hold = null
    const begin = () => {
      const began = Date.now()
      try {
        hold = open(ProfileService.Attend({ profile }), {
          message: (change) => {
            pause = 1000
            if (change.renamed) renamedTo(change.renamed)
            else if (change.deleted) leaveFor(change.fallback)
            readProfiles().catch(() => {})
          },
          end: async (error) => {
            hold = null
            if (ended || error?.lost || error?.code === 'unimplemented') return
            if (error?.code === 'not_found') { await rehome().catch(() => {}); if (here.profile.peek() !== profile) return }
            if (Date.now() - began > pause) pause = 1000
            timer = setTimeout(() => { if (!ended) begin() }, pause)
            pause = Math.min(pause * 2, 30_000)
          },
        })
      } catch (error) {
        if (!(error instanceof Refusal)) throw error
      }
    }
    untrack(begin)
    onCleanup(() => { ended = true; clearTimeout(timer); hold?.cancel() })
  }))
}
