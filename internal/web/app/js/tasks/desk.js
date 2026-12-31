// What the pages know of one board: the boards, the cards with their live changes, the workers, and why a card is blocked.

import { settled } from '../core/settled.js'
import { computed, root, signal } from '../core/signal.js'
import { KanbanService } from '../gen/plugins_kanban.js'
import { live, load, ongoing } from '../link/link.js'
import { objectOf } from './parts.js'

/** @typedef {import('../gen/plugins_kanban.js').Row} Row */
/** @typedef {import('../gen/plugins_kanban.js').Event} Event */
/** @typedef {{ turn: number, cursor: number, history: string, list: Event[] }} Heard */
/** @typedef {ReturnType<typeof openDesk>} BoardDesk */

/** Every board with its counts, followed for as long as the window lasts: the place counts its cards at the top of every page. */
export const boards = root(() => live(() => KanbanService.WatchBoards({ archived: true }), { resting: true, name: 'The boards' }))

/** What waits for a person on the board in use, else what is worked on there. */
export function waitingCards() {
  const now = boards.value?.boards.find((b) => b.slug === boards.value?.current)
  if (!now) return null
  return now.counts.blocked ? { n: now.counts.blocked, need: true } : { n: now.counts.running ?? 0 }
}

/** The words an event carries, from the fields the board writes them in. @param {Event} e */
export function wordsOf(e) {
  const p = objectOf(e.payload) ?? {}
  const text = ['reason', 'summary', 'error', 'note', 'message', 'text', 'result'].map((k) => p[k]).find((v) => typeof v === 'string' && v && !/^[a-z]+(_[a-z]+)+$/.test(v))
  return typeof text === 'string' ? text : ''
}

/** @param {{ asked: { value: string }, archived: () => boolean, query: () => Record<string, any> }} o asked is the board the address names, empty for the one in use. query narrows and
 *   sorts the cards on the server. */
export function openDesk({ asked, archived, query }) {
  const slug = computed(() => asked.value || boards.value?.current || '')
  const board = () => boards.value?.boards.find((b) => b.slug === slug.value)
  const heard = live(() => (slug.value ? KanbanService.WatchEvents({ board: slug.value, recent: true }) : null), {
    /** @returns {Heard} */
    start: () => ({ turn: 0, cursor: 0, history: '', list: [] }),
    take: (held, m) => {
      // After a gap, and in another history of the board, the events from before say nothing about what is there now.
      const other = m.missed || (held.history !== '' && m.history !== held.history)
      if (!other && held.turn && !m.events.length) return m.cursor === held.cursor ? held : { ...held, cursor: Math.max(held.cursor, m.cursor) }
      const last = other ? 0 : held.list.at(-1)?.id ?? 0
      return { turn: held.turn + 1, cursor: other ? m.cursor : Math.max(held.cursor, m.cursor), history: m.history, list: [...(other ? [] : held.list), ...m.events.filter((e) => e.id > last)].slice(-400) }
    },
    resume: (held) => (held?.turn ? { after: held.cursor, history: held.history, resume: true, recent: false } : null),
    final: ['invalid_argument'],
    name: 'The changes on the board',
  })
  const own = signal(0)
  /** Moves on with every change of the board. Several at once count as one. */
  const turn = settled(() => `${heard.value?.turn ?? 0} ${own.value}`, 120)
  const tasks = load(() => { turn.value; return slug.value ? KanbanService.Tasks({ board: slug.value, archived: archived(), ...query() }) : null }, { name: 'The cards' })
  const workers = load(() => { turn.value; return slug.value ? KanbanService.Workers({ board: slug.value }) : null }, { name: 'The workers' })
  const kinds = load(() => KanbanService.EventKinds({}), { name: 'The kinds of events' })
  const workflow = load(() => KanbanService.Workflow({}), { name: 'How cards move' })
  const blocked = computed(() => (tasks.value?.tasks ?? []).filter((t) => t.status === 'blocked').map((t) => t.id).join(' '))
  /** Why each blocked card is blocked, in the words of who blocked it. */
  const reasons = load((call) => {
    turn.value
    const at = slug.value, ids = blocked.value.split(' ').filter(Boolean)
    if (!ids.length) return null
    return Promise.all(ids.map(async (id) => {
      const { events } = await call(KanbanService.Events({ board: at, task: id, kinds: ['blocked'], limit: 5 }))
      return /** @type {[string, Event | undefined]} */ ([id, events.findLast((e) => wordsOf(e)) ?? events.at(-1)])
    })).then((all) => new Map(all))
  }, { name: 'Why cards are blocked' })
  return {
    slug, board, heard, turn, tasks, workers, kinds, reasons,
    /** Reads the board again after a change made here. */
    touch: () => { own.update((n) => n + 1) },
    /** The counts of a board by the names of its columns, in their order. @param {Record<string, number>} counts @returns {[string, string][]} */
    tally: (counts) => {
      const keys = (workflow.value?.columns ?? []).map((c) => c.key), at = (/** @type {string} */ k) => (keys.includes(k) ? keys.indexOf(k) : keys.length)
      return Object.entries(counts).filter(([, n]) => n).sort(([a], [b]) => at(a) - at(b)).map(([k, n]) => [workflow.value?.columns.find((c) => c.key === k)?.label ?? k[0]?.toUpperCase() + k.slice(1), String(n)])
    },
    /** @param {string} id */
    task: (id) => tasks.value?.tasks.find((t) => t.id === id),
    assignees: () => tasks.value?.assignees ?? [],
    /** What a column is called. @param {string} status */
    label: (status) => tasks.value?.columns.find((c) => c.key === status)?.label ?? status[0]?.toUpperCase() + status.slice(1),
    /** Why a card in one column cannot go to another: which columns lead there. @param {string} from @param {string} to */
    shut: (from, to) => {
      const name = (/** @type {string} */ key) => tasks.value?.columns.find((c) => c.key === key)?.label ?? key
      const ways = [...new Set((workflow.value?.moves ?? []).filter((m) => m.to === to).flatMap((m) => m.sources))].map(name)
      if (!workflow.value) return `A card in ${name(from)} cannot go to ${name(to)}.`
      return ways.length ? `A card in ${name(from)} cannot go there now. These columns lead there: ${ways.join(', ')}.` : `Nobody puts a card in ${name(to)} by hand. The board does it.`
    },
    /** @param {string} id */
    worker: (id) => workers.value?.workers.find((w) => w.run?.task === id),
    /** What the worker of a card does at this moment. @param {string} id */
    doing: (id) => { const session = workers.value?.workers.find((w) => w.run?.task === id)?.run?.session; return session ? ongoing.value?.sessions.find((s) => s.sessionId === session)?.activity ?? '' : '' },
    /** @param {string} id */
    reason: (id) => { const e = reasons.value?.get(id); return e ? wordsOf(e) : '' },
    /** What an event is called. @param {string} kind */
    titleOf: (kind) => kinds.value?.kinds.find((k) => k.kind === kind)?.title ?? kind.replace(/_/g, ' '),
  }
}
