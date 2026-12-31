// What was decided: every risky command the agent wanted to run, with the note the server keeps beside its result.

import { h, when } from '../core/dom.js'
import { settled } from '../core/settled.js'
import { signal } from '../core/signal.js'
import { SessionService } from '../gen/sessions.js'
import { live, signals } from '../link/live.js'
import { load } from '../link/load.js'
import { waiting } from '../link/queue.js'
import { openChat } from '../shell/nav.js'
import { segments } from '../ui/fields.js'
import { moment, when as short } from '../ui/format.js'
import { table } from '../ui/list.js'
import { dialog } from '../ui/overlay.js'
import { button, cmdline, code, empty, kv, show, st } from '../ui/parts.js'

/** @typedef {import('../gen/sessions.js').Hit} Hit */

/**
 * What the results of commands are searched for. The server keeps no list of decisions: its approval gate writes one into the result of the command it is
 * about, as the field approval when the command ran and as an error that begins with BLOCKED when it did not. Whether a result that was found has one is
 * read from the result, so an output that merely has the word in it is left out.
 */
const WORDS = { allowed: 'approval', refused: 'BLOCKED' }
const PAGE = 50
/** How far before a result the message is looked for that asked for it. One message can ask for several at once. */
const AROUND = 40

/** @typedef {{ kind: 'allowed' | 'refused', hit: Hit, command: string, asked: string, note: string }} Decision command is what was to run, asked the arguments of a tool that runs none. */

/** @param {import('../shell/registry.js').Visit} visit */
export function record(visit) {
  const which = visit.param('decided', 'all'), most = signal(PAGE)
  const changes = signal(0), quiet = settled(() => changes.value, 600)
  /** What was read of each result, null for one without a decision. None of it ever changes. @type {Map<number, Decision | null>} */
  const known = new Map()
  live(() => SessionService.Watch({}), signals({ opened: (m) => m.opened, on: () => changes.update((n) => n + 1), name: 'Changes to the conversations' }))
  const list = load(async (call) => {
    quiet.value; waiting.value
    const now = which.value, limit = most.value
    const ask = async (/** @type {'allowed' | 'refused'} */ kind) => (now === 'all' || now === kind ? (await call(SessionService.Search({ query: WORDS[kind], roles: ['tool'], sort: 'newest', limit }))).hits : [])
    const [allowed, refused] = await Promise.all([ask('allowed'), ask('refused')])
    const all = [...new Map([...allowed, ...refused].map((hit) => [hit.id, hit])).values()].sort((a, b) => (b.time?.getTime() ?? 0) - (a.time?.getTime() ?? 0))
    const missing = all.filter((hit) => !known.has(hit.id))
    for (let i = 0; i < missing.length; i += 8) await Promise.all(missing.slice(i, i + 8).map(async (hit) => {
      // What was asked for stands in the message before its result.
      const { messages } = await call(SessionService.Page({ id: hit.sessionId, view: 'all', after: Math.max(0, hit.id - AROUND), limit: AROUND }))
      const result = messages.find((m) => m.id === hit.id), decided = decisionIn(result?.text ?? '')
      const asked = messages.flatMap((m) => m.toolCalls).find((c) => c.id === result?.toolCallId || (!!c.uid && c.uid === result?.toolCallUid))?.arguments ?? ''
      known.set(hit.id, decided && { ...decided, hit, command: commandOf(asked), asked })
    }))
    return { all: all.flatMap((hit) => { const d = known.get(hit.id); return d && (now === 'all' || d.kind === now) ? [d] : [] }), more: allowed.length >= limit || refused.length >= limit }
  }, { name: 'The record' })
  return h('div.record',
    h('div.set-h', segments({ label: 'Which decisions', value: which, options: [{ value: 'all', title: 'All' }, { value: 'allowed', title: 'Allowed' }, { value: 'refused', title: 'Refused' }] })),
    show(list, (now) => [table({
      label: 'What was decided', items: () => now().all, key: (d) => String(d.hit.id), open: one,
      columns: [
        { title: 'When', width: '104px', cell: (d) => h('span', { title: () => moment(d().hit.time) }, () => short(d().hit.time)) },
        { title: 'Decision', width: '112px', cell: (d) => () => (d().kind === 'allowed' ? st('done', 'Allowed') : st('fail', 'Refused')) },
        { title: 'What it was', class: 'name', width: '34%', cell: (d) => h('div.clamped', h('span.clamp', () => d().command || d().asked || d().hit.toolTitle)) },
        { title: 'What the server noted', class: 'desc', wide: true, cell: (d) => h('div.clamped', h('span.clamp', () => d().note)) },
        { title: 'Conversation', wide: true, width: '190px', cell: (d) => () => d().hit.title || 'Without a title' },
      ],
      empty: () => empty('Nothing was decided yet', 'Once the agent asked for your word, what you answered is listed here.'),
    }), when(() => now().more, () => h('div.pad', button({ title: 'Show more', run: () => { most.update((n) => n + PAGE) } })))], { what: 'The record' }))
}

/** One decision with all of what it was about. @param {Decision} d */
function one({ kind, hit, command, asked, note }) {
  dialog(kind === 'allowed' ? 'Allowed' : 'Refused', (close) => h('div.confirm',
    command ? h('div.whole', { tabindex: 0, role: 'group', 'aria-label': 'The command' }, cmdline(command)) : asked ? code(asked, { label: 'What it was asked to do' }) : null, h('p.prose', note),
    kv([['When', moment(hit.time)], ['Tool', hit.toolTitle || hit.toolName], ['Conversation', hit.title]]),
    h('div.row.acts', button({ title: 'Close', run: close }, { focus: true }), button({ title: 'Go to the conversation', run: () => { close(); openChat({ session: hit.sessionId }) } }, { kind: 'ghost' }))), { wide: true })
}

/** What the gate wrote into a result, null when it decided nothing about it. @param {string} text @returns {{ kind: 'allowed' | 'refused', note: string } | null} */
function decisionIn(text) {
  /** @type {any} */
  let r = null
  try { r = JSON.parse(text) } catch { /* A refusal can be the whole text. */ }
  const refusal = String(r?.error ?? (r === null ? text : ''))
  if (refusal.startsWith('BLOCKED')) return { kind: 'refused', note: refusal }
  return r?.approval ? { kind: 'allowed', note: String(r.approval) } : null
}

/** @param {string} args */
function commandOf(args) { try { return String(JSON.parse(args).command ?? '') } catch { return '' } }
