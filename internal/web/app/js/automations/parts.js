// What the pages of Automations share: the parts over a list, times, the mark for a state, and the way to a conversation.

import { h } from '../core/dom.js'
import { arrive } from '../core/focus.js'
import { clock } from '../core/settled.js'
import { here, stayed } from '../link/here.js'
import { tell } from '../link/desk.js'
import { openChat } from '../shell/nav.js'
import { choice } from '../core/store.js'
import { tabs, toggle } from '../ui/fields.js'
import { ago } from '../ui/format.js'
import { dialog } from '../ui/overlay.js'
import { button } from '../ui/parts.js'

/** @typedef {import('../core/dom.js').Child} Child */
/** @typedef {import('../ui/parts.js').Mark} Mark */
/** @typedef {import('../shell/registry.js').Visit} Visit */

/**
 * The parts of a page over the whole of it, each with room for a list and its detail. The settings links of the shell lead to ?tab=settings.
 * @param {string} label @param {Visit} visit @param {() => { value: string, title: string, count?: () => Child, view: () => Child }[]} options
 */
export const views = (label, visit, options) => h('div.views', tabs({ label, value: visit.param('tab', options()[0].value), options }))

/** The marks of the states the server names, for runs, jobs, deliveries, attempts and events. The word beside the mark is the server's own.
 * @type {Record<string, Mark>} */
const marks = {
  waiting: 'off', queued: 'off', claimed: 'off', held: 'warn', running: 'run', sending: 'run', left: 'warn', active: 'ok', scheduled: 'ok', paused: 'warn',
  done: 'done', completed: 'done', delivered: 'done', accepted: 'done', ok: 'done', received: 'on', coalesced: 'on', silent: 'done', local: 'done', no_change: 'done',
  failed: 'fail', error: 'fail', refused: 'fail', unknown: 'warn', missed: 'warn', interrupted: 'warn', cut: 'warn', stopped: 'off', cancelled: 'off', ignored: 'off', duplicate: 'off', discarded: 'warn', busy: 'off',
  detected: 'warn', alerted: 'fail', resolved: 'done', closed: 'off', 'partly delivered': 'warn', 'given up': 'fail', withheld: 'off',
}
/** @param {string} state @returns {Mark} */
export const markOf = (state) => marks[state] ?? 'off'
/** A state as the server spells it, without the underscores of a code. @param {string} state */
export const wordOf = (state) => state.replace(/_/g, ' ')

/** How far away a time is, moving on by itself. @param {() => Date | null | undefined} at */
export function away(at) {
  const now = clock(15_000)
  return () => ago(at(), now.value)
}

/** A whole time with how far away it is. It is in the time zone of this browser. @param {() => Date | null | undefined} at @param {string} [none] */
export function time(at, none = '') {
  const far = away(at)
  return () => (at() ? h('span', { title: at()?.toISOString() }, runTime(/** @type {Date} */ (at())), h('span.muted', ` ${far()}`)) : none)
}

/** The name of the person's time zone, such as Europe/Berlin. */
export const ownZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone

/** A run time in full: the day of the week, the date and the time, in the time zone of this browser. @param {Date} at */
export const runTime = (at) => at.toLocaleString(here.language.value || undefined, { weekday: 'short', day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit', ...(at.getFullYear() === new Date().getFullYear() ? {} : { year: 'numeric' }) })

/** Opens a conversation. A client without the conversation page says where it is instead. @param {string} session */
export function toConversation(session) {
  if (!openChat({ session, profile: here.profile.peek() })) tell({ tone: 'warn', said: 'This client has no page for conversations.', detail: `Its ID is ${session}.` })
}

/** @param {() => string} session */
export const conversationButton = (session) => () => (session() ? button({ title: 'Open the conversation', key: 'o', run: () => toConversation(session()) }) : null)

/** A switch on a line of its own, with what it does under its name. @param {string} title @param {Child} about @param {() => boolean} on @param {(on: boolean) => void} run @param {() => boolean} [disabled] */
export const switchLine = (title, about, on, run, disabled) => h('div.row.apart.switchline', h('div', h('b', title), h('div.help', about)), toggle({ label: title, bare: true, on, run, disabled }))

/** Whole numbers of seconds as a person types them, such as 90, 30m or 2h. Null when it is none. @param {string} text */
export function secondsOf(text) {
  const t = text.trim().toLowerCase()
  if (!t) return 0
  let total = 0, rest = t
  const each = { d: 86400, h: 3600, m: 60, s: 1 }
  if (/^\d+$/.test(t)) return Number(t)
  for (let found; (found = /^\s*(\d+(?:\.\d+)?)\s*([dhms])[a-z]*/.exec(rest)); rest = rest.slice(found[0].length)) total += Number(found[1]) * each[/** @type {'d' | 'h' | 'm' | 's'} */ (found[2])]
  return rest.trim() || !total ? null : Math.round(total)
}

/** Seconds as secondsOf reads them. @param {number} n */
export function typedSeconds(n) {
  if (!n) return ''
  let left = n, out = ''
  for (const [unit, size] of /** @type {[string, number][]} */ ([['d', 86400], ['h', 3600], ['m', 60], ['s', 1]])) if (left >= size) { out += `${Math.floor(left / size)}${unit}`; left %= size }
  return out
}

/** The lines of a text, without the empty ones. @param {string} text */
export const linesOf = (text) => text.split('\n').map((l) => l.trim()).filter(Boolean)

/** What a slash command names after its verb, such as the job in "show digest". @param {string} argument */
export function named(argument) {
  const words = argument.trim().split(/\s+/).filter((w) => w && !w.startsWith('@') && !w.startsWith('--'))
  return words.length > 1 ? words.slice(1).join(' ') : ['list', 'status', 'help', 'show'].includes(words[0] ?? '') ? '' : words[0] ?? ''
}

/** Opens something that was just made. It does not when the window moved to another profile meanwhile, which does not have it. @param {Visit} visit @param {string} item */
export const openMade = (visit, item) => { if (stayed()) visit.go(item, {}) }

/** How this person likes a filter to stand, kept in this browser. @param {string} name @param {string} initial */
export const liked = (name, initial) => choice(`automations.${name}`, initial)

/** A dialog that reads something before it can show its form: the focus lands on the form's field once it is there, unless the person did something else.
 * @param {string} title @param {(close: () => void) => any} view @param {{ wide?: boolean }} [options] */
export function readingDialog(title, view, options) {
  dialog(title, view, options)
  arrive(() => [...document.querySelectorAll('[role=dialog]')].at(-1) ?? null)
}
