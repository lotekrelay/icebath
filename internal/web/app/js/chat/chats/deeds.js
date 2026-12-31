// What is done with a conversation, from its row in the list and from its head: one set of actions for both.

import { effect, onCleanup, root, untrack } from '../../core/signal.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { Refusal, SessionService, WriteBar } from '../../gen/sessions.js'
import { Action, act } from '../../link/act.js'
import { requestId, send as request } from '../../link/call.js'
import { ask, tell } from '../../link/desk.js'
import { here, press } from '../../link/here.js'
import { SURFACE } from '../../link/host.js'
import { broken, did, failed, note as noted } from '../../link/outcome.js'
import { refused } from '../../link/refusal.js'
import { ongoing, writing } from '../../link/sessions.js'
import { when as clockOf } from '../../ui/format.js'
import { copy } from '../../ui/parts.js'
import { changed } from './store.js'
import { named } from './words.js'

/** @typedef {import('../../gen/sessions.js').Session} Session */
/** @typedef {import('../../link/outcome.js').Outcome} Outcome */
/** @typedef {{ id: string, profile: string }} At */
/** @typedef {import('../../link/here.js').Press} Press */

/** The reasons of a refused change that mean the conversation changed since this window read it. */
const CONFLICTS = ['revision_conflict', 'stale_generation']
/** The reasons of a refused delete that clearBlockers settles. */
const BLOCKS = ['session_busy', 'unknown_execution']
/** How often a change goes again. A conversation in which a reply runs changes all the time. */
const MOST = 5

/** @param {unknown} error */
const reasonOf = (error) => refused(error).detail(Refusal)?.reason ?? ''

/** An action made of several calls, told once. perform gets the press it belongs to first. @template {any[]} A @param {string} name @param {(by: Press, ...args: A) => Promise<Outcome>} perform @returns {Action<A, any>} */
export function whole(name, perform) {
  const a = new Action(name, (/** @type {A} */ args, by) => perform(by, ...args))
  onCleanup(() => { a.gone = true })
  return a
}
/** Sends one call of an action with several: to the profile the person saw when they pressed, and under an ID of its own unless it says none. @template O @param {Press} by @param {import('../../link/schema.js').Unary<any, O>} call @returns {Promise<O>} */
export const step = (by, call) => request(call.takes('requestId') && call.request.requestId === undefined ? call.with({ requestId: requestId() }) : call, { at: by.at })

/**
 * Whether the page still shows what it showed when something was pressed. What takes the person to another conversation asks it after a wait:
 * who went somewhere meanwhile stays there.
 * @param {() => string} shows What the page shows, such as the conversation and its profile. @param {Press} [by] @returns {() => boolean}
 */
export function standing(shows, by = press()) {
  const was = untrack(shows)
  return () => by.at === here.at && untrack(shows) === was
}
/** What a pane shows, for standing. @param {import('../chat.js').Chat} chat */
export const shownIn = (chat) => `${chat.profile} ${chat.id}`

/**
 * A change that carries the conversation as this window read it. When it changed meanwhile it is read again and the change goes once more.
 * @template {any[]} A
 * @template O
 * @param {(s: Session, fences: { expectedRevision: number, expectedGeneration: number }, ...args: A) => import('../../link/schema.js').Unary<any, O>} describe
 * @returns {(by: Press, s: Session, ...args: A) => Promise<O>}
 */
function fenced(describe) {
  return async (by, s, ...args) => {
    const again = async () => {
      const { session } = await step(by, SessionService.Resolve({ ref: s.id, profile: s.profile }))
      if (session?.id !== s.id) throw new Error('The conversation is gone.')
      return session
    }
    // What only runs, and what a search found, comes without its fences.
    let at = s.runtimeRevision ? s : await again()
    for (let n = 1; ; n++) {
      try {
        return await step(by, describe(at, { expectedRevision: at.runtimeRevision, expectedGeneration: at.runtimeGeneration }, ...args))
      } catch (error) {
        if (n === MOST || !CONFLICTS.includes(reasonOf(error))) throw error
      }
      at = await again()
    }
  }
}

/** The panes that want to hear that conversations were deleted. @type {Set<(ids: string[]) => void>} */
const losing = new Set()
/** Calls f with the conversations that were deleted here, until the component ends. @param {(ids: string[]) => void} f */
export function onGone(f) { losing.add(f); onCleanup(() => losing.delete(f)) }

/** Why a delete was refused, with the name of the conversation that blocks it in place of its ID. @param {unknown} error @param {Session} s */
function plainly(error, s) {
  const r = refused(error), id = r.detail(Refusal)?.sessionId
  if (!id) return r.message
  const other = ongoing.peek()?.sessions.find((x) => x.sessionId === id)
  const name = id === s.id ? `“${named(s)}”` : other?.title ? `“${other.title}”, which goes with it,` : `A conversation under “${named(s)}”`
  return r.message.replaceAll(`Session ${id}`, name)
}

/** Whom the server runs a conversation for that no window writes in, by its surface. @type {Record<string, string>} */
const RUNS = { cron: 'a schedule', subagent: 'the conversation that started it' }
/** @typedef {{ id: string, profile: string, owner?: import('../../gen/sessions.js').Owner | null }} Whose */
/** Why this window may not write in a conversation, as the server says it, and until when a claim on it holds. @param {Whose} s */
function barOf(s) {
  const { bar, until } = writing(s.id, s.profile)
  if (bar === WriteBar.CLAIMED && until && until.getTime() <= Date.now()) return { bar: WriteBar.UNSPECIFIED, until: null }
  // The store alone knows of one that another process runs.
  return { bar: bar === WriteBar.UNSPECIFIED && s.owner?.process && !s.owner.here ? WriteBar.PROCESS : bar, until }
}
/** Why a conversation is not changed here, in a sentence, and empty when it may be. @param {Whose} s */
export function barred(s) {
  const { bar, until } = barOf(s)
  switch (bar) {
    case WriteBar.HELD: return 'Another window holds this conversation, so it is changed there. A branch of it is yours at once.'
    case WriteBar.CLAIMED: return `The window that held this conversation lost its connection. The server keeps it for that window${until ? ` until ${clockOf(until)}` : ''}, and then it is free. A branch of it is yours at once.`
    case WriteBar.PROCESS: return `Another icebath process${s.owner?.host ? ` on ${s.owner.host}` : ''} runs this conversation, so it is changed there. A branch of it is yours at once.`
    case WriteBar.SERVER: {
      const live = ongoing.value?.sessions.find((x) => x.sessionId === s.id)
      const by = !live ? '' : live.subagentId || live.relation === 'subagent' ? RUNS.subagent : RUNS[live.surface] ?? live.surface
      return `The server runs this conversation${by ? ` for ${by}` : ''}, so no window writes in it. A branch of it is yours at once.`
    }
  }
  return ''
}
/** The same in two words, for a row. @param {Whose} s */
export function barWord(s) {
  const { bar, until } = barOf(s)
  return bar === WriteBar.UNSPECIFIED ? '' : bar === WriteBar.CLAIMED && until ? `free at ${clockOf(until)}` : 'read only'
}
/** Why a conversation is not ended, renewed or deleted here, empty when it is. @param {Whose} s */
export function keptElsewhere(s) {
  const { holder } = writing(s.id, s.profile)
  return barred(s) || (holder && holder !== 'here' ? 'Another window holds this conversation, so ending, stopping, starting over and deleting are done there.' : '')
}

/** The actions, made once for each part that offers them. @param {{ open: (to: At) => void, shows: () => string }} o open shows a conversation. shows is what the page shows, for standing. */
export function deeds({ open, shows }) {
  const rename = fenced((s, fences, /** @type {string} */ title) => SessionService.Rename({ id: s.id, profile: s.profile, title, ...fences }))
  const mark = fenced((s, fences, /** @type {{ pinned?: boolean, archived?: boolean, read?: boolean, unread?: boolean }} */ to) => SessionService.Mark({ id: s.id, profile: s.profile, ...to, ...fences }))
  const branch = fenced((s, fences) => SessionService.Branch({ id: s.id, profile: s.profile, source: SURFACE, ...fences }))
  const remove = fenced((s, fences, /** @type {boolean} */ clearBlockers) => SessionService.Delete({ id: s.id, profile: s.profile, keepPinned: true, clearBlockers, ...fences }))
  const erase = async (/** @type {Press} */ by, /** @type {Session} */ s, /** @type {boolean} */ clear) => {
    const { ids } = await remove(by, s, clear)
    changed(ids)
    for (const f of [...losing]) f(ids)
  }
  /** Says why a delete failed. @param {unknown} error @param {Session} s @returns {Outcome} */
  const kept = (error, s) => ({ ...broken(error), said: plainly(error, s) })
  return {
    /** Deletes one of several, once the person agreed to all of them. */
    removeOne: whole('Delete the conversation', async (by, /** @type {Session} */ s) => { try { await erase(by, s, false) } catch (error) { return kept(error, s) } return did() }),
    rename: whole('Rename the conversation', async (by, /** @type {Session} */ s, /** @type {string} */ title) => { await rename(by, s, title); changed([s.id]); return did() }),
    mark: whole('Change the conversation', async (by, /** @type {Session} */ s, /** @type {{ pinned?: boolean, archived?: boolean, read?: boolean, unread?: boolean }} */ to) => { await mark(by, s, to); changed([s.id]); return did() }),
    branch: whole('Branch the conversation', async (by, /** @type {Session} */ s) => {
      const still = standing(shows, by)
      const { session } = await branch(by, s)
      if (!session) return failed('The server did not say which conversation the branch is.')
      changed()
      if (!still()) return noted(`The branch “${named(session)}” is in the list of conversations${by.at === here.at ? '' : ` of the profile ${by.at.name}`}. This window shows something else by now.`)
      open({ id: session.id, profile: session.profile })
      return did(`This is the branch “${named(session)}”. The conversation it came from stays as it is.`)
    }),
    remove: whole('Delete the conversation', async (by, /** @type {Session} */ s) => {
      const size = s.messages ? ` It has ${s.messages.toLocaleString(here.language.peek() || undefined)} ${s.messages === 1 ? 'message' : 'messages'}.` : ''
      if (!(await ask({ title: `Delete “${named(s)}”?`, yes: 'Delete', danger: true, text: `The conversation goes for good, with everything it continued in and its subagents.${size} Its branches stay. Export it first to keep a copy.` }, by.since))) return did()
      const { since } = press()
      try { await erase(by, s, false) } catch (error) {
        if (!BLOCKS.includes(reasonOf(error))) return kept(error, s)
        if (!(await ask({ title: 'Clear what blocks it, then delete it?', yes: 'Clear and delete', danger: true, text: `${plainly(error, s)}\n\nIts queued messages can be taken out and its lost replies discarded first. A reply that runs has to end or be stopped.` }, since))) return did()
        try { await erase(by, s, true) } catch (again) { return kept(again, s) }
      }
      return did(`“${named(s)}” is deleted.`)
    }),
  }
}

/** Waits until this window no longer follows a conversation, which takes a moment after it went from the page. @param {At} s @returns {Promise<void>} */
export const unwatched = (s) => new Promise((resolve) => root((end) => {
  const done = () => { clearTimeout(timer); end(); resolve() }
  const timer = setTimeout(done, 6000)
  effect(() => { if (writing(s.id, s.profile).can === undefined) queueMicrotask(done) })
}))

/** What ends, stops or leaves a conversation. */
export function endings() {
  const said = (/** @type {string[]} */ all) => all.filter(Boolean).join('\n')
  return {
    // The conversation tells the panes that show it which one replaces it.
    renew: act('Start over', (/** @type {At} */ s) => AgentService.Renew({ sessionId: s.id, profile: s.profile }), (a) => { changed(); return did(said(a.messages)) },
      { confirm: () => ({ title: 'Start over?', yes: 'Start over', text: 'This conversation ends, and an empty one begins in the same folder with the settings of the profile. What was said here stays in the list.' }) }),
    end: act('End the conversation', (/** @type {At} */ s) => AgentService.End({ sessionId: s.id, profile: s.profile }), (a) => { changed(); return did('The conversation has ended. It stays in the list, and a message in it opens it again.', { detail: said(a.messages) }) },
      { confirm: () => ({ title: 'End this conversation?', yes: 'End it', danger: true, text: 'A reply that runs is stopped, and what is set to happen at the end of a conversation happens now. The conversation stays in the list, and a message opens it again.' }) }),
    shut: whole('Stop running the conversation', async (by, /** @type {At} */ s, /** @type {() => void} */ away) => {
      if (!(await ask({ title: 'Stop running it?', yes: 'Stop it', danger: true, text: 'The server cancels the reply that runs and takes the conversation out of its memory. It does not end: everything stays stored, and opening it runs it again.' }, by.since))) return did()
      // The server stops nothing a window still shows, so this one looks away first.
      away()
      await unwatched(s)
      for (let n = 0; ; n++) {
        try { await step(by, AgentService.Shut({ sessionId: s.id, profile: s.profile })); break } catch (error) { if (n === 10 || refused(error).code !== 'failed_precondition') throw error }
        await new Promise((resolve) => { setTimeout(resolve, 400) })
      }
      changed()
      return did('The server no longer runs this conversation. Everything said in it is stored.')
    }),
    leave: act('Leave the conversation', (/** @type {At} */ s) => AgentService.Leave({ sessionId: s.id, profile: s.profile, reason: 'client_close' }), (a) => {
      changed()
      return did(a.ended ? 'You left the conversation, and it has ended. A message opens it again.' : a.pending ? 'You left the conversation. It ends once its work is done.' : 'You left the conversation. It goes on, because something else still has it open.', { detail: said(a.messages) })
    }),
  }
}

/** Puts a text on the clipboard and says so. @param {string} text @param {string} what */
export async function copied(text, what) {
  try {
    await copy(text)
    tell({ tone: 'good', said: `${what} is on the clipboard.` })
  } catch {
    // The text is there to select.
    tell({ tone: 'warn', said: `The browser did not let the page copy ${what.charAt(0).toLowerCase()}${what.slice(1)}. Copy it from here.`, detail: text })
  }
}
