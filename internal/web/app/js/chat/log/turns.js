// The transcript in turns: what the person asked, the work, and the answer, each as rows with a key that stays. It knows no page and draws
// nothing.

import { NoticeKind } from '../../gen/plugins_agent.js'
import { Role } from '../../gen/sessions.js'
import { ToolIcon, ToolViewKind } from '../../gen/tools.js'
import { money, short, span } from '../../ui/format.js'
import { labelOf } from './content.js'

/** @typedef {import('../transcript.js').Entry} Entry */
/** @typedef {import('../../gen/sessions.js').Message} Message */
/** @typedef {import('../../gen/plugins_agent.js').SideResult} SideResult */

/**
 * What one message of the person set off.
 * @typedef {object} Turn
 * @property {string} key
 * @property {Entry[]} entries
 * @property {number} answer The place of the entry with the answer, -1 while there is none.
 * @property {import('../../gen/plugins_agent.js').TurnBoundary | null} ended
 * @property {Message | null} asked The message of the person that began it.
 * @property {number} steps How many things it did besides answering.
 */
/** @typedef {'asked' | 'event' | 'heard' | 'steer' | 'card' | 'post' | 'notice' | 'summary' | 'thought' | 'said' | 'call' | 'reads' | 'side' | 'fold'} Kind */
/**
 * @typedef {object} Row
 * @property {string} key Keeps its elements. A draft has the key its message gets.
 * @property {string} id What is remembered of it, such as whether it is open.
 * @property {Kind} kind
 * @property {Entry | null} entry
 * @property {number} call The place of the call in the message.
 * @property {string} text
 * @property {boolean} live It is still written, or still runs.
 * @property {boolean} answer It is the answer of its turn.
 * @property {Row[]} rows What a run of reads holds.
 * @property {SideResult | null} side
 */

/** Whether a message is kept from the person. @param {Message} m */
export const hidden = (m) => m.removed || m.modelOnly || m.display === 'hidden'
/** Whether a message starts a turn: one the person wrote, or one icebath put in to have the agent go on. @param {Message | null} m */
export const begins = (m) => !!m && m.role === Role.USER && (m.display === '' || m.once !== '') && !m.observed && !m.summary && !hidden(m)
/** What a client shows of a message. @param {Message} m */
export const wordsOf = (m) => (m.display === 'extension_card' ? m.text : m.shown || m.text).trim()
/** What the model reasoned. @param {Message} m */
export const thoughtOf = (m) => (m.shownReasoning || m.reasoning).trim()

/** Splits the entries into turns. A turn that did not change is the one it was. @param {readonly Entry[]} entries @param {readonly Turn[]} was @returns {Turn[]} */
export function turnsOf(entries, was) {
  const old = new Map(was.map((t) => [t.key, t]))
  /** @type {Turn[]} */
  const all = []
  for (const e of entries) {
    if (!all.length || begins(e.message)) all.push({ key: begins(e.message) ? e.key : 'start', entries: [], answer: -1, ended: null, asked: begins(e.message) ? e.message : null, steps: 0 })
    all[all.length - 1].entries.push(e)
  }
  return all.map((t) => {
    const o = old.get(t.key)
    if (o && o.entries.length === t.entries.length && o.entries.every((e, i) => e === t.entries[i])) return o
    t.entries.forEach((e, i) => {
      if (e.turn) t.ended = e.turn
      const m = e.message
      if (!m || hidden(m)) return
      if (m.role === Role.TOOL && !e.answered) t.steps++
      if (m.role !== Role.ASSISTANT) return
      t.steps += m.toolCalls.length + (thoughtOf(m) ? 1 : 0)
      if (m.toolCalls.length) t.answer = -1
      // What came in beside the reply, such as the result of a background task, cost no model call of it.
      else if (m.text.trim() && !(t.answer >= 0 && !m.spent && t.entries[t.answer].message?.spent)) t.answer = i
    })
    return t
  })
}

const PASSING = /** @type {string[]} */ ([NoticeKind.QUEUED, NoticeKind.STOPPING, NoticeKind.STEERED, NoticeKind.REDIRECTED])
const QUIET = /** @type {string[]} */ ([ToolIcon.READ, ToolIcon.FIND, ToolIcon.SEARCH, ToolIcon.FETCH, ToolIcon.OUTPUT])

/** The command a notice answers. An opening snapshot keeps no kind, and the answer to a command starts with it. @param {Entry} e */
export const commandOf = (e) => (e.noted ? e.noted.command : /^`(\/[^`\n]+)`\s*(?:\n|$)/.exec(e.notice.trim())?.[1] ?? '')

/** The result of a call of an entry. @param {Row} r */
export const resultOf = (r) => (r.entry?.message?.role === Role.TOOL ? r.entry.message : r.entry?.results[r.call] ?? null)
/** The call of a row, null for a result whose call is not in the transcript. @param {Row} r */
export const callOf = (r) => (r.entry?.message?.role === Role.TOOL ? null : r.entry?.message?.toolCalls[r.call] ?? null)

/**
 * What the rows of a turn are made with.
 * @typedef {object} With
 * @property {boolean} open The work shows.
 * @property {boolean} running
 * @property {(entry: Entry) => string} keyOf The key of what an entry shows, which it may have from the draft before it.
 * @property {string} draft The key of the reply that is written, empty when there is none.
 * @property {boolean} writes It has text.
 * @property {boolean} thinks It has reasoning.
 * @property {readonly SideResult[]} sides The answers from beside the conversation that came in this turn.
 * @property {(e: Entry) => boolean} told Whether something else shows what a notice tells already.
 * @property {(r: Row) => boolean} loud Whether a call has something to say that no fold may hide, such as a finding or subagents at work.
 * @property {number} marked The stored message the person asked to see.
 */

/** @param {SideResult} side @param {string} text */
const repeats = (side, text) => !!side.text.trim() && text.includes(side.text.trim()) && text.includes(side.question.trim())

/** The rows of a turn: what asked for it, and all that came of it. @param {Turn} t @param {With} w @returns {{ asked: Row[], reply: Row[] }} */
export function rowsOf(t, w) {
  const [asked, work, kept, after] = /** @type {Row[][]} */ ([[], [], [], []])
  const said = new Set()
  /** @param {Kind} kind @param {Entry | null} entry @param {string} part @param {Partial<Row>} [more] @returns {Row} */
  const row = (kind, entry, part, more) => ({ key: (entry ? w.keyOf(entry) : '') + part, id: (entry?.key ?? '') + part, kind, entry, call: 0, text: '', live: false, answer: false, rows: [], side: null, ...more })
  const sideOf = (/** @type {string} */ text) => { const side = w.sides.find((s) => repeats(s, text)) ?? null; if (side) said.add(side); return side }
  t.entries.forEach((e, i) => {
    const m = e.message
    if (e.posted) return void after.push(row('post', e, ''))
    if (!m) {
      const side = sideOf(e.notice)
      if (side) return void after.push(row('side', e, '', { side, text: side.text }))
      const passing = PASSING.includes(e.noted?.kind ?? '')
      const steered = e.noted?.steered.trim()
      if (steered && t.entries.slice(i).some((x) => x.message?.display === 'steer' && x.message.text.trim() === steered)) return
      const text = e.notice.trim()
      if (!text || w.told(e)) return
      const r = row('notice', e, '', { text })
      if (t.answer >= 0 && i > t.answer) after.push(r)
      else { work.push(r); if (!passing) kept.push(r) }
      return
    }
    if (hidden(m)) return
    if (m.summary) return void after.push(row('summary', e, '', { text: m.text.trim() }))
    if (m.role === Role.USER) {
      const text = wordsOf(m)
      if (m.display === 'steer') { const r = row('steer', e, '', { text }); work.push(r); kept.push(r) }
      else if (m.display === 'extension_card') after.push(row('card', e, '', { text }))
      else if (m.observed) after.push(row('heard', e, '', { text }))
      else if (m.once) asked.push(row('event', e, '', { text }))
      else if (m.display) after.push(row('event', e, '', { text }))
      else asked.push(row('asked', e, '', { text }))
      return
    }
    if (m.role === Role.TOOL) {
      if (e.answered) return
      const r = row('call', e, '/c')
      work.push(r)
      if (m.failed || w.loud(r)) kept.push(r)
      return
    }
    if (m.role !== Role.ASSISTANT) return
    if (thoughtOf(m)) work.push(row('thought', e, '/r', { text: thoughtOf(m) }))
    m.commentary.forEach((text, k) => work.push(row('said', e, `/m${k}`, { text })))
    const text = m.text.trim()
    if (text || m.media.length) {
      const side = i !== t.answer && t.answer >= 0 && i > t.answer ? sideOf(text) : null
      if (t.answer >= 0 && i > t.answer) after.push(side ? row('side', e, '/t', { side, text: side.text }) : row('said', e, '/t', { text }))
      else if (i === t.answer) after.push(row('said', e, '/t', { text, answer: true }))
      else work.push(row('said', e, '/t', { text }))
    }
    m.toolCalls.forEach((call, k) => {
      const result = e.results[k], r = row('call', e, `/c${k}`, { call: k, live: !result && w.running })
      const here = w.marked > 0 && result?.id === w.marked
      // Only the newest of results that replace each other is current.
      if (e.stale[k] && result && !result.failed && !here) return
      work.push(r)
      if (result?.failed || here || w.loud(r)) kept.push(r)
    })
  })
  if (w.draft && w.thinks) work.push({ ...row('thought', null, ''), key: `${w.draft}/r`, id: `${w.draft}/r`, live: true })
  if (w.draft && w.writes) work.push({ ...row('said', null, ''), key: `${w.draft}/t`, id: `${w.draft}/t`, live: true })
  const late = w.sides.filter((s) => !said.has(s)).map((side) => ({ ...row('side', null, ''), key: `side ${side.taskId}`, id: `side ${side.taskId}`, side, text: side.text }))
  if (w.running) return { asked, reply: [...grouped(work, w), ...after, ...late] }
  const fold = t.steps ? [{ ...row('fold', null, ''), key: 'fold', id: 'fold', text: t.ended?.summary || counted(t) || 'Work' }] : []
  return { asked, reply: [...fold, ...(w.open || !t.steps ? grouped(work, w) : kept), ...after, ...late] }
}

/** Puts quiet reads that follow each other into one row, with what the model reasoned between them. @param {Row[]} rows @param {With} w @returns {Row[]} */
function grouped(rows, w) {
  /** @type {Row[]} */
  const out = []
  const quiet = (/** @type {Row} */ r) => {
    const call = r.kind === 'call' ? callOf(r) : null, result = resultOf(r)
    return !!call && !!result && !result.failed && !result.injections.length && !w.loud(r) && result.id !== w.marked && call.labels.length > 0 && call.labels.every((l) => QUIET.includes(l.icon) && l.viewKind !== ToolViewKind.MEDIA_IMAGE && l.viewKind !== ToolViewKind.MEDIA_VIDEO)
  }
  for (let i = 0; i < rows.length;) {
    if (!quiet(rows[i])) { out.push(rows[i++]); continue }
    let end = i + 1, n = 1
    for (let k = i + 1; k < rows.length; k++) {
      if (quiet(rows[k])) { n++; end = k + 1 } else if (rows[k].kind !== 'thought' || rows[k].live) break
    }
    if (n < 2) out.push(rows[i])
    else out.push({ ...rows[i], key: `${rows[i].key}/run`, id: `${rows[i].id}/run`, kind: 'reads', rows: rows.slice(i, end), text: named(rows.slice(i, end)) })
    i = end
  }
  return out
}

/** What a run of reads was, in the words of the server. @param {Row[]} rows */
function named(rows) {
  /** @type {Map<string, number>} */
  const counts = new Map()
  for (const r of rows) for (const l of callOf(r)?.labels ?? []) counts.set(l.text || l.app, (counts.get(l.text || l.app) ?? 0) + 1)
  return [...counts].map(([name, n]) => (n > 1 ? `${name} ×${n}` : name)).join(', ')
}

/** Sums a turn up from what it holds, for one the server did not sum up. @param {Turn} t */
export function counted(t) {
  /** @type {Map<string, number>} */
  const names = new Map()
  let from = 0, to = 0, tokens = 0, cost = 0, thought = false
  for (const { message: m } of t.entries) {
    if (!m) continue
    if (m.time) { to = m.time.getTime(); from ||= to }
    thought ||= !!m.reasoning
    if (m.spent) { tokens += m.spent.input + m.spent.output; cost += m.spent.billed ? m.spent.actualCost : m.spent.estimatedCost }
    for (const call of m.toolCalls) { const l = labelOf(call), name = l?.app || l?.text || call.name; names.set(name, (names.get(name) ?? 0) + 1) }
  }
  return [to - from >= 1000 ? span(to - from) : '', ...[...names].map(([name, n]) => (n > 1 ? `${name} ×${n}` : name)), !names.size && thought ? 'Reasoning' : '', tokens ? `${short(tokens)} tokens` : '', cost >= 0.005 ? money(cost) : ''].filter(Boolean).join(' · ')
}
