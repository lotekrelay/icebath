// What the list of conversations is made of: the stored ones, what runs and waits, and what a search found.

import { settled } from '../../core/settled.js'
import { computed, signal } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { here } from '../../link/here.js'
import { load } from '../../link/load.js'
import { waiting } from '../../link/queue.js'
import { ongoing } from '../../link/sessions.js'
import { fresh, rosters } from './store.js'
import { doing, period } from './words.js'

/** @typedef {import('../../gen/sessions.js').Session} Session */
/** @typedef {import('../../gen/sessions.js').Hit} Hit */
/** @typedef {{ key: string, group: string, s: Session, what: import('./words.js').Doing, hit: Hit | null, hits: number, foreign: boolean }} Row hits counts the other messages of it a search found. foreign: it is
 *   in another profile. */

/** How many conversations are read at a time. */
const PAGE = 200
/** How many messages a search shows. */
const HITS = 60
/** How many conversations are asked for an interrupted reply. */
const ASKED = 12
/** The source of what a schedule started. */
const JOBS = ['cron']

/** A conversation that runs, as the list shows a stored one. @param {import('../../gen/plugins_agent.js').LiveSession} l @returns {Session} */
const stored = (l) => ({ .../** @type {Session} */ (SessionService.Resolve({}).method.output.decode({ session: {} }).session), id: l.sessionId, title: l.title, preview: l.preview, directory: l.directory, workspace: l.workspace, profile: l.profile,
  created: l.started, updated: l.lastActive ?? l.started, relation: l.relation, parentId: l.parentId, gitBranch: l.gitBranch, pinned: l.pinned })

/**
 * @param {object} o
 * @param {() => string} o.query
 * @param {() => import('../../gen/sessions.js').Filter | null} [o.filter] What the person set of the server's conditions.
 * @param {() => { children: boolean, jobs: boolean }} [o.extra]
 * @param {() => boolean} [o.alone] Only those that go on without a window.
 * @param {() => number} o.now The present time.
 * @param {number} [o.page] How many are read at a time.
 */
export function roll({ query, filter = () => null, extra = () => ({ children: false, jobs: false }), alone = () => false, now, page = PAGE }) {
  const most = signal(page)
  const asked = settled(() => query().trim(), 200)
  /** What every reading of the list asks for. */
  const with_ = () => {
    const { children, jobs } = extra()
    return { ...(filter() ?? {}), tree: true, picker: true, status: true, includeChildren: children, ...(jobs ? {} : { excludeSources: JOBS }) }
  }
  /** @type {import('../../link/load.js').Source<import('../../gen/sessions.js').ListResponse>} */
  const list = fresh(load(() => SessionService.List({ filter: { ...with_(), limit: most.value, keepPins: !filter() } }), { name: 'The conversations' }))
  /** @type {import('../../link/load.js').Source<import('../../gen/sessions.js').ListResponse>} */
  const titles = fresh(load(() => (asked.value ? SessionService.List({ filter: { ...with_(), search: asked.value, limit: PAGE } }) : null), { name: 'The search in the titles' }))
  const texts = load(() => (asked.value ? SessionService.Search({ query: asked.value, limit: HITS, ...(extra().jobs ? {} : { excludeSources: JOBS }) }) : null), { name: 'The search in the conversations' })
  const roster = rosters()

  const lives = computed(() => new Map((ongoing.value?.sessions ?? []).map((l) => [l.sessionId, l])))
  const crews = computed(() => new Map((roster.value?.sessions ?? []).map((r) => [r.sessionId, r])))
  const requests = computed(() => { /** @type {Map<string, import('../../link/queue.js').Request>} */ const m = new Map(); for (const r of waiting.value) if (r.session && !m.has(r.session)) m.set(r.session, r); return m })
  // The list says that a reply was cut short, and only the session itself whether a stop of the server lost it.
  const cut = computed(() => (list.value?.sessions ?? []).filter((s) => s.status === 'interrupted' && !s.turnRunning && !lives.value.get(s.id)?.busy).slice(0, ASKED).map((s) => s.id), (a, b) => a.join() === b.join())
  const lost = fresh(load(async (call) => {
    const ids = cut.value
    const all = await Promise.allSettled(ids.map((id) => call(SessionService.Lost({ session: id }))))
    return new Set(ids.filter((_, i) => { const a = all[i]; return a.status === 'fulfilled' && a.value.admissions.length > 0 }))
  }, { name: 'The interrupted replies' }))

  /** @param {Session} s @param {string} group @param {Hit | null} [hit] @returns {Row} */
  const row = (s, group, hit = null) => ({
    key: hit ? `said ${s.id}` : s.id, group, s, hit, hits: 0, foreign: !!s.profile && s.profile !== here.profile.value,
    what: doing(s, lives.value.get(s.id), crews.value.get(s.id), requests.value.get(s.id), !!lost.value?.has(s.id)),
  })
  /** Works or waits, and no window has it open. @param {string} id */
  const goesAlone = (id) => { const l = lives.value.get(id); return l ? (l.busy || l.waiting || crews.value.has(id)) && !l.holder && !l.watchers : crews.value.has(id) }
  const without = computed(() => new Set([...lives.value.values()].filter((l) => !l.subagentId && goesAlone(l.sessionId)).map((l) => l.sessionId).concat([...crews.value.keys()].filter(goesAlone))))

  const everyone = computed(() => {
    const all = [...(list.value?.sessions ?? [])]
    const held = new Set(all.map((s) => s.id))
    // What runs shows even when the store has nothing of it yet, it is older than what was read, or it is in another profile.
    if (!filter()) for (const l of lives.value.values()) if (!held.has(l.sessionId) && !l.subagentId && (l.busy || l.waiting || without.value.has(l.sessionId))) all.push(stored(l))
    return all
  })
  const rows = computed(() => {
    const q = asked.value
    if (q) {
      const words = q.toLowerCase().split(/\s+/)
      const known = new Map(everyone.value.map((s) => [s.id, s]))
      for (const s of titles.value?.sessions ?? []) known.set(s.id, s)
      const out = (titles.value?.sessions ?? []).map((s) => row(s, 'Conversations'))
      // What runs in another profile is found by its title too.
      for (const l of lives.value.values()) if (l.profile !== here.profile.value && !l.subagentId && words.every((w) => l.title.toLowerCase().includes(w))) out.push(row(stored(l), 'Conversations'))
      /** @type {Map<string, Row>} */
      const said = new Map()
      for (const hit of texts.value?.hits ?? []) {
        const has = said.get(hit.sessionId)
        if (has) { has.hits++; continue }
        const s = known.get(hit.sessionId) ?? { ...stored(/** @type {any} */ ({ sessionId: hit.sessionId, title: hit.title, preview: '', directory: '', workspace: '', profile: texts.value?.profile ?? '', started: hit.sessionStarted, lastActive: hit.time, relation: '', parentId: '', gitBranch: '', pinned: false })), source: hit.source }
        const one = row(s, 'Said in a conversation', hit)
        said.set(hit.sessionId, one)
        out.push(one)
      }
      return out
    }
    const at = now()
    const all = alone() ? everyone.value.filter((s) => without.value.has(s.id)) : everyone.value
    return [...all].sort((a, b) => Number(b.pinned) - Number(a.pinned) || (b.updated?.getTime() ?? 0) - (a.updated?.getTime() ?? 0)).map((s) => row(s, s.pinned ? 'Pinned' : period(s.updated, at)))
  })
  return {
    list, titles, texts, roster, rows,
    /** Whether a search is asked for and not answered yet. */
    searching: () => query().trim() !== (asked.value ?? '') || (!!asked.value && (titles.state === 'loading' || texts.state === 'loading' || titles.busy || texts.busy)),
    searched: () => !!asked.value,
    /** How many go on without a window. */
    without: () => without.value.size,
    /** Whether the server has more than was read. */
    more: () => !asked.value && !alone() && !!list.value?.more,
    /** Reads more. */
    grow: () => { const has = list.peek(); if (has?.more) most.value = Math.max(most.peek(), has.sessions.length + page) },
  }
}
