// How a conversation is told: its name, where it works, how long ago it was, and what it does now.

import { here } from '../../link/here.js'
import { titleOf } from '../../ui/request.js'
import { moment, number, when } from '../../ui/format.js'

/** @typedef {import('../../gen/sessions.js').Session} Session */
/** @typedef {import('../../gen/plugins_agent.js').LiveSession} LiveSession */

/** @param {string} text */
export const oneLine = (text) => text.replace(/\s+/g, ' ').trim()

/** What a conversation is called. @param {{ title: string, preview?: string, firstBranchMessage?: string }} s */
export const named = (s) => oneLine(s.title) || oneLine(s.firstBranchMessage ?? '') || oneLine(s.preview ?? '') || 'Untitled conversation'

/** The last name of a folder. @param {string} path */
export const lastOf = (path) => path.replace(/[/\\]+$/, '').split(/[/\\]/).pop() ?? ''

/** @param {number} n @param {string} one @param {string} [many] */
export const count = (n, one, many = `${one}s`) => `${number(n)} ${n === 1 ? one : many}`

const DAY = 86_400_000

/** How long ago something was, in as few letters as say it. @param {Date | null} at @param {number} now */
export function age(at, now) {
  if (!at) return ''
  const ms = Math.max(0, now - at.getTime())
  if (ms < 60_000) return 'now'
  if (ms < 3_600_000) return `${Math.floor(ms / 60_000)}m`
  if (ms < DAY) return `${Math.floor(ms / 3_600_000)}h`
  return ms < 30 * DAY ? `${Math.floor(ms / DAY)}d` : when(at)
}

/** The heading a time falls under. @param {Date | null} at @param {number} now */
export function period(at, now) {
  if (!at) return 'Earlier'
  const midnight = new Date(now).setHours(0, 0, 0, 0)
  const t = at.getTime()
  if (t >= midnight) return 'Today'
  // A day of a clock change has 23 or 25 hours, so the day before is found from its noon.
  if (t >= new Date(midnight - DAY / 2).setHours(0, 0, 0, 0)) return 'Yesterday'
  if (t >= midnight - 6 * DAY) return 'This week'
  if (t >= midnight - 29 * DAY) return 'This month'
  return at.toLocaleDateString(here.language.value || undefined, { month: 'long', year: 'numeric' })
}

/** What the server's words for what a conversation waits on mean to the person. */
const WAITS = /** @type {Record<string, string>} */ ({ approval: 'needs your approval', questions: 'asks you', account: 'an account ran out' })

/**
 * @typedef {object} Doing What a conversation does now, or how it ended.
 * @property {'need' | 'run' | 'fail' | 'warn' | 'on' | ''} mark
 * @property {string} word
 * @property {string} more What it does, in the server's words.
 */
/**
 * @param {Session} s @param {LiveSession | undefined} live @param {import('../../gen/plugins_agent.js').RosterSession | undefined} crew
 * @param {import('../../link/queue.js').Request | undefined} request @param {boolean} lost
 * @returns {Doing}
 */
export function doing(s, live, crew, request, lost) {
  if (live?.waiting || request) return { mark: 'need', word: WAITS[live?.waitingOn ?? ''] ?? 'needs you', more: request ? titleOf(request) : '' }
  if (live?.busy || (!live && s.turnRunning)) return { mark: 'run', word: 'working', more: oneLine(live?.activity || s.activity) }
  if (crew) return { mark: 'run', word: 'working', more: crewOf(crew) }
  if (lost) return { mark: 'warn', word: 'reply interrupted', more: 'A stop of the server interrupted a reply. Open it to go on with the reply or discard it.' }
  if (live?.failed || s.status === 'error') return { mark: 'fail', word: 'failed', more: '' }
  if (s.unread) return { mark: 'on', word: 'new', more: '' }
  return { mark: '', word: '', more: '' }
}

/** What goes on in a conversation whose reply has ended. @param {{ subagents: number, background: number }} c */
export const crewOf = (c) => [c.subagents ? count(c.subagents, 'subagent') : '', c.background ? count(c.background, 'command') : ''].filter(Boolean).join(' and ')

/** Where a conversation works or came from, in one or two words. @param {Session} s */
export const placeOf = (s) => {
  const from = s.source && s.sourceTitle && !CLIENTS.includes(s.source) ? s.sourceTitle : ''
  return from || lastOf(s.workspace || s.gitRoot || s.directory) || s.sourceTitle || 'no project'
}
/** The kinds of client a person types in. They say nothing about a conversation. */
const CLIENTS = ['tui', 'cli', 'webapp', 'desktop', 'local']

/** What a row says when the pointer rests on it. @param {Session} s */
export const fullOf = (s) => [named(s), s.directory, s.gitBranch, s.relationTitle, s.sourceTitle, moment(s.updated)].filter(Boolean).join('\n')

/** The snippet of a hit in parts, each with whether it matches. @param {string} snippet @returns {{ text: string, match: boolean }[]} */
export function marks(snippet) {
  const parts = oneLine(snippet).split(/(>>>|<<<)/)
  const out = []
  let match = false
  for (const p of parts) {
    if (p === '>>>') match = true
    else if (p === '<<<') match = false
    else if (p) out.push({ text: p, match })
  }
  // A long lead would push the match out of a narrow row.
  if (out.length > 1 && !out[0].match && out[0].text.length > 24) out[0].text = `...${out[0].text.slice(-20).replace(/^\S*\s/, '')}`
  return out
}

/** The name of this browser's time zone, for dates written without one. */
export const zone = () => Intl.DateTimeFormat().resolvedOptions().timeZone ?? ''
