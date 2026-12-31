// A conversation as it is shown, built from the events of AgentService.Watch one at a time and in order, by the rules of section 2.3 of the
// client contract. It knows no page and no signal: apply takes an event, and the fields say what holds after it. Everything it hands out is
// replaced and never changed in place, so what compares by identity sees each change.

import { Role } from '../gen/sessions.js'

/** @typedef {import('../gen/plugins_agent.js').WatchResponse} Event */
/** @typedef {import('../gen/sessions.js').Message} Message */
/** @typedef {import('../gen/sessions.js').ToolCall} ToolCall */
/** @typedef {import('../gen/plugins_agent.js').Subagent} Subagent */
/** @typedef {import('../gen/plugins_agent.js').State} State */

/**
 * One item of the transcript: a message, a notice between the messages, or a message an extension shows.
 * @typedef {object} Entry
 * @property {string} key Names it for as long as the conversation is shown, across a stream that starts over too.
 * @property {Message | null} message
 * @property {string} notice The words of a notice, empty for everything else.
 * @property {import('../gen/plugins_agent.js').Notice | null} noted The typed notice, null for one an opening snapshot sent as words alone.
 * @property {import('../gen/plugins_agent.js').TurnStopped | null} stopped Set on the notice of a reply that was stopped.
 * @property {Posted | null} posted
 * @property {import('../gen/plugins_agent.js').TurnBoundary | null} turn The end of the turn a message of the person started.
 * @property {number} reply Numbers the replies: 1 from the first message of the person on, 0 before it.
 * @property {(Message | null)[]} results For each tool call of the message its result, null while it has none.
 * @property {boolean[]} stale For each tool call, whether a later call of the same reply replaced its result (ToolLabel.latestOnly).
 * @property {boolean} answered Set on a tool result that belongs to a call shown before it. Its call shows it.
 */
/** @typedef {{ extension: string, id: string, text: string, edited: boolean, at: Date | null }} Posted */
/** @typedef {{ entry: number, call: number }} CallAt */
/** @typedef {{ posted: Posted, after: number, skip: number }} Kept An extension's message a stream that started over took out, with its place. */

const ENDED = (/** @type {string} */ status) => status !== '' && status !== 'running' && status !== 'queued'
const STATUSES = new Set(['completed', 'error', 'failed', 'interrupted', 'queued', 'running', 'timeout', 'waiting_to_resume'])

export class Transcript {
  constructor() {
    /** @type {Entry[]} */
    this.entries = []
    /** The reply as far as it came. */
    this.text = ''
    this.reasoning = ''
    /** @type {State | null} */
    this.state = null
    this.title = ''
    this.busy = false
    /** Whether the stream follows a run of the server, rather than what is stored. */
    this.live = false
    /** Whether an opening snapshot ended since it started over. Until then what it has is incomplete. */
    this.settled = false
    /** The turn that runs, for a Stop that stops no other one. */
    this.turn = ''
    this.latency = 0
    this.rate = 0
    /** @type {ReadonlyMap<string, import('../gen/plugins_agent.js').Progress>} By tool call. */
    this.progress = new Map()
    this.activity = ''
    /** @type {import('../gen/plugins_agent.js').Queue | null} */
    this.queue = null
    /** @type {import('../gen/plugins_agent.js').Todos | null} */
    this.todos = null
    /** @type {import('../gen/plugins_agent.js').Staged[]} */
    this.attached = NONE
    /** @type {import('../gen/plugins_agent.js').AccountExhausted | null} */
    this.exhausted = null
    /** @type {import('../gen/plugins_agent.js').Failure | null} */
    this.failure = null
    /** @type {import('../gen/plugins_agent.js').SignIn | null} */
    this.signIn = null
    /** @type {import('../gen/plugins_agent.js').SessionControl | null} */
    this.control = null
    /** @type {import('../gen/plugins_agent.js').Mixture | null} */
    this.mixture = null
    /** @type {ReadonlyMap<string, import('../gen/plugins_agent.js').ToolRisk>} By tool call. */
    this.risks = new Map()
    /** @type {readonly Subagent[]} The whole fan-out of the reply, the shallowest first. */
    this.agents = NONE
    /** @type {readonly import('../gen/plugins_agent.js').SideResult[]} */
    this.sides = NONE
    /** Counts the notices, for their keys. */
    this.count = 0
    /** @type {Kept[]} */
    this.kept = []
    this.snapshot = false
    /** Set while the entries are built anew, when nobody holds the list yet, so it grows in place. */
    this.building = false
    this.sent = { activity: false, attached: false, limit: false }
  }

  /** The calls that wait for a result, by ID, the oldest first. @type {Map<string, CallAt[]>} */
  waiting = new Map()
  /** The newest successful call of a tool in a reply. @type {Map<string, CallAt>} */
  newest = new Map()
  /** The entries of a stored message. @type {Map<number, number[]>} */
  ids = new Map()
  /** The entry of an extension's message. @type {Map<string, number>} */
  posts = new Map()
  /** The keys that are taken. @type {Set<string>} */
  keys = new Set()
  /** The message of the person the last reply answers. */
  replyFrom = -1

  /** Forgets where everything is, for a list that is built anew. */
  index() {
    for (const all of [this.waiting, this.newest, this.ids, this.posts, this.keys]) all.clear()
    this.replyFrom = -1
  }

  /**
   * Takes one event. It returns the session to follow from here on when the event names another one, with renewed set when it is a new
   * conversation, and taken, the text of the first message of the person a rewind dropped.
   * @param {Event} e
   * @returns {{ session?: string, renewed?: boolean, taken?: string }}
   */
  apply(e) {
    /** @type {{ session?: string, renewed?: boolean, taken?: string }} */
    const did = {}
    if (e.cursor) { if (!e.cursor.resumed) this.startOver() }
    else if (e.snapshotEnd) this.settle(e.snapshotEnd)
    else if (e.message) {
      this.text = this.reasoning = ''
      if (this.progress.has(e.message.toolCallId)) this.progress = without(this.progress, e.message.toolCallId)
      if (this.snapshot) {
        const { after, skip } = this.tail()
        this.putBack((k) => k.after === after && k.skip > skip)
      }
      this.add({ message: e.message })
    }
    else if (e.noted) this.add({ notice: e.noted.text, noted: e.noted })
    else if (e.stopped) this.add({ notice: e.stopped.notice, stopped: e.stopped })
    else if (e.delta) {
      if (e.delta.restart) this.text = this.reasoning = ''
      this.text += e.delta.text
      this.reasoning += e.delta.reasoning
    }
    else if (e.progress) this.progress = new Map(this.progress).set(e.progress.toolCallId, e.progress)
    else if (e.state) {
      this.state = steady(this.state, e.state)
      if (!this.busy) { this.latency = this.state.latency || this.latency; this.rate = this.state.tokensPerSecond || this.rate }
    }
    else if (e.turnStarted) this.turn = e.turnStarted.turnId
    else if (e.turn) {
      if (e.turn.turnId === this.turn) this.turn = ''
      const at = this.turnOf(e.turn.userRow)
      if (at >= 0) this.change(at, { turn: e.turn })
    }
    else if (e.queue) this.queue = e.queue
    else if (e.changed) for (const at of this.ids.get(e.changed.id) ?? []) this.replace(at, e.changed)
    else if (e.rewind) did.taken = this.rewind(e.rewind.messages)
    else if (e.continued) did.session = e.continued
    else if (e.renewed) { did.session = e.renewed; did.renewed = true }
    else if (e.subagent) this.agents = fannedOut(this.agents, e.subagent)
    else if (e.exhausted) { this.exhausted = e.exhausted; this.sent.limit = true }
    else if (e.signIn) this.signIn = e.signIn
    else if (e.failure) this.failure = e.failure
    else if (e.control) this.control = e.control
    else if (e.attached) { this.attached = e.attached.staged; this.sent.attached = true }
    else if (e.toolRisk) this.risks = new Map(this.risks).set(e.toolRisk.toolCallId, e.toolRisk)
    else if (e.mixture) this.mixture = e.mixture
    else if (e.todos) { if (!this.todos || e.todos.revision >= this.todos.revision) this.todos = e.todos }
    else if (e.side) { const { side } = e; this.sides = [...this.sides.filter((s) => s.taskId !== side.taskId), side] }
    else if (e.extensionEvent) { const posted = postedOf(e.extensionEvent); if (posted) this.post(posted) }
    // These fields are plain values, so a set one is told by not being null.
    else if (e.notice !== null && e.notice !== undefined) this.add({ notice: e.notice })
    else if (e.title !== null && e.title !== undefined) this.title = e.title
    else if (e.activity !== null && e.activity !== undefined) { this.activity = e.activity; this.sent.activity = true }
    else if (e.busy !== null && e.busy !== undefined) {
      if (e.busy && !this.busy) this.failure = this.signIn = this.exhausted = null
      this.working(e.busy)
    }
    if (this.snapshot && this.kept.length) {
      const { after, skip } = this.tail()
      this.putBack((k) => k.after === after && k.skip === skip)
    }
    return did
  }

  /** Drops what an opening snapshot sends again. No snapshot sends the messages extensions showed, so they are kept with their places. */
  startOver() {
    this.kept = [...this.placed(), ...this.kept]
    this.entries = []
    this.index()
    this.count = 0
    this.text = this.reasoning = ''
    this.queue = this.todos = this.mixture = null
    this.agents = NONE
    this.risks = new Map()
    this.settled = false
    this.snapshot = this.building = true
    this.sent = { activity: false, attached: false, limit: false }
  }

  /** @param {import('../gen/plugins_agent.js').SnapshotEnd} end */
  settle(end) {
    this.live = end.live
    this.settled = true
    this.working(end.busy)
    if (this.snapshot) {
      if (!this.sent.activity) this.activity = ''
      if (!this.sent.attached) this.attached = NONE
      if (!this.sent.limit) this.exhausted = null
    }
    this.snapshot = false
    this.putBack(() => true)
    this.building = false
  }

  /** A reply that ended leaves no text, progress, activity, mixture step or turn behind. @param {boolean} busy */
  working(busy) {
    this.busy = busy
    if (busy) return
    this.text = this.reasoning = this.activity = this.turn = ''
    this.progress = new Map()
    this.mixture = null
  }

  /** @param {Partial<Entry>} part */
  add(part) {
    const at = this.entries.length
    /** @type {Entry} */
    const e = { key: '', message: null, notice: '', noted: null, stopped: null, posted: null, turn: null, results: NONE, stale: NONE, answered: false, reply: this.entries[at - 1]?.reply ?? 0, ...part }
    const m = e.message
    if (m?.role === Role.USER) { e.reply++; this.replyFrom = at }
    e.key = this.name(e)
    if (m?.toolCalls.length) {
      e.results = m.toolCalls.map(() => null)
      e.stale = m.toolCalls.map(() => false)
      m.toolCalls.forEach((call, k) => { this.waiting.set(call.id, [...(this.waiting.get(call.id) ?? []), { entry: at, call: k }]) })
    }
    if (m?.id) this.ids.set(m.id, [...(this.ids.get(m.id) ?? []), at])
    /** @type {CallAt | undefined} */
    let first
    if (m?.role === Role.TOOL) {
      const [oldest, ...rest] = this.waiting.get(m.toolCallId) ?? []
      if (oldest) {
        first = oldest
        if (rest.length) this.waiting.set(m.toolCallId, rest)
        else this.waiting.delete(m.toolCallId)
        e.answered = true
      }
    }
    if (this.building) this.entries.push(e)
    else this.entries = [...this.entries, e]
    if (first && m) {
      const { call } = first
      this.change(first.entry, { results: this.entries[first.entry].results.map((r, k) => (k === call ? m : r)) })
      if (!m.failed) this.lead(first)
    }
  }

  /** A key no other entry has. A stored message keeps its own through every start-over. @param {Entry} e */
  name(e) {
    const base = e.message ? `m ${e.message.uid || e.message.id || `new ${this.count++}`}` : e.posted ? `x ${e.posted.extension} ${e.posted.id || this.count++}` : `n ${this.count++}`
    let key = base
    for (let n = 2; this.keys.has(key); n++) key = `${base} ${n}`
    this.keys.add(key)
    return key
  }

  /** @param {number} at @param {Partial<Entry>} part */
  change(at, part) {
    if (!this.building) this.entries = this.entries.slice()
    this.entries[at] = { ...this.entries[at], ...part }
  }

  /** Puts the edited form of a message where the message is, and beside its call when it is a result. @param {number} at @param {Message} m */
  replace(at, m) {
    const was = this.entries[at].message
    this.entries = this.entries.map((e, i) => (i === at ? { ...e, message: m } : was && e.results.includes(was) ? { ...e, results: e.results.map((r) => (r === was ? m : r)) } : e))
  }

  /** Notes the newest successful call of its tool in its reply. The one before it is stale when each result of the tool replaces the last.
   * @param {CallAt} at */
  lead(at) {
    const e = this.entries[at.entry], call = /** @type {Message} */ (e.message).toolCalls[at.call]
    const key = `${e.reply} ${toolOf(call)}`
    const was = this.newest.get(key)
    const older = was && (was.entry > at.entry || (was.entry === at.entry && was.call > at.call))
    if (!older) this.newest.set(key, at)
    if (!was || !call.labels.some((l) => l.latestOnly)) return
    const old = older ? at : was
    this.change(old.entry, { stale: this.entries[old.entry].stale.map((s, k) => s || k === old.call) })
  }

  /** @param {number} row */
  turnOf(row) {
    const mine = (/** @type {number} */ at) => this.entries[at]?.message?.role === Role.USER
    return row ? (this.ids.get(row) ?? []).find(mine) ?? -1 : mine(this.replyFrom) ? this.replyFrom : -1
  }

  /** Keeps the notices and the first messages. @param {number} left @returns {string} */
  rewind(left) {
    let taken = ''
    const stay = this.entries.filter((e) => {
      if (!e.message || left-- > 0) return true
      if (!taken && e.message.role === Role.USER) taken = e.message.text
      return false
    })
    this.entries = []
    this.building = true
    this.index()
    // Every notice keeps its key, so what the person opened stays open.
    for (const { message, notice, noted, stopped, posted, turn, key } of stay) {
      if (posted) this.shows(posted)
      else this.add({ message, notice, noted, stopped, turn })
      const at = this.entries.length - 1
      if (!message && !this.keys.has(key)) { this.keys.delete(this.entries[at].key); this.keys.add(key); this.change(at, { key }) }
    }
    this.building = false
    return taken
  }

  /** @returns {Kept[]} */
  placed() {
    /** @type {Kept[]} */
    const out = []
    let after = 0, skip = 0
    for (const e of this.entries) {
      if (e.posted) out.push({ posted: e.posted, after, skip })
      else if (e.message?.id) { after = e.message.id; skip = 0 }
      else skip++
    }
    return out
  }

  /** The place of the next entry: after which stored message, and how many entries without one follow it. */
  tail() {
    let skip = 0
    for (let i = this.entries.length - 1; i >= 0; i--) {
      const e = this.entries[i]
      if (e.posted) continue
      if (e.message?.id) return { after: e.message.id, skip }
      skip++
    }
    return { after: 0, skip }
  }

  /** @param {(k: Kept) => boolean} back */
  putBack(back) {
    const all = this.kept
    if (!all.length) return
    this.kept = all.filter((k) => !back(k))
    for (const k of all) if (!this.kept.includes(k)) this.shows(k.posted)
  }

  /** @param {Posted} posted */
  post(posted) {
    if (posted.id) {
      const at = this.posts.get(`${posted.extension} ${posted.id}`)
      if (at !== undefined) return this.change(at, { posted })
      const same = this.kept.findIndex((k) => k.posted.extension === posted.extension && k.posted.id === posted.id)
      if (same >= 0) { this.kept = this.kept.map((k, i) => (i === same ? { ...k, posted } : k)); return }
    }
    this.shows(posted)
  }

  /** @param {Posted} posted */
  shows(posted) {
    if (posted.id) this.posts.set(`${posted.extension} ${posted.id}`, this.entries.length)
    this.add({ posted })
  }
}

/** @type {any} One empty list for everything that has none, so nothing seems to change. */
const NONE = Object.freeze([])

/** @template V @param {ReadonlyMap<string, V>} map @param {string} key */
function without(map, key) { const next = new Map(map); next.delete(key); return next }

/** The name of the tool a call ran. A bridged call carries it in its first label. @param {ToolCall} call */
export const toolOf = (call) => call.labels.find((l) => l.name)?.name || call.name

/** @param {import('../gen/plugins_agent.js').ExtensionEvent} e @returns {Posted | null} */
function postedOf(e) {
  const name = e.name.trim()
  if (e.event !== 'message' && !name.endsWith('.message')) return null
  const p = /** @type {Record<string, any>} */ (e.payload ?? {})
  const text = typeof p.text === 'string' ? p.text : '', edited = p.edited === true
  if (!text.trim() && !edited) return null
  return { extension: e.extension.trim() || name.replace(/\.message$/, ''), id: typeof p.id === 'string' ? p.id.trim() : '', text, edited, at: e.at }
}

/** The new state with what it leaves out, which a state made from a stored session does. @param {State | null} old @param {State} now @returns {State} */
export function steady(old, now) {
  if (!old) return now
  const s = { ...now }
  if (old.started && (!s.started || old.started < s.started)) s.started = old.started
  s.cost = Math.max(s.cost, old.cost)
  s.compressions = Math.max(s.compressions, old.compressions)
  if (!s.project && !s.directory) {
    s.project = old.project
    s.directory = old.directory
    s.goal ??= old.goal
    s.cacheHit ||= old.cacheHit
    s.owner ??= old.owner
    s.relation ||= old.relation
    s.parentId ||= old.parentId
    s.conversationId ||= old.conversationId
  }
  if (!s.contextMax) { s.contextMax = old.contextMax; s.contextMarker = old.contextMarker }
  if (!s.model) { s.model = old.model; s.provider = old.provider; s.providerTitle = old.providerTitle }
  if (!s.account && s.provider === old.provider) s.account = old.account
  s.profile ||= old.profile
  return s
}

/** The fields of a subagent an event may leave out, which then keep what they had. */
const PARTS = /** @type {const} */ (['delegationId', 'parentId', 'sessionId', 'goal', 'model', 'role', 'transcript', 'failureReason', 'failureWords', 'kind', 'tool', 'preview', 'text', 'depth', 'taskIndex', 'taskCount',
  'toolCount', 'apiCalls', 'inputTokens', 'outputTokens', 'reasoningTokens', 'durationSeconds', 'cost', 'started'])

/** @param {readonly Subagent[]} agents @param {Subagent} e @returns {readonly Subagent[]} */
export function fannedOut(agents, e) {
  const id = e.id || `${e.delegationId}:${e.taskIndex}`
  const at = agents.findIndex((a) => a.id === id)
  const starts = e.kind === 'spawn_requested' || e.kind === 'start'
  if (at < 0 && !starts) return agents
  const base = at >= 0 ? agents[at] : /** @type {Subagent} */ ({ ...e, status: 'running', taskCount: e.taskCount || 1, summary: '', started: e.started ?? new Date() })
  /** @type {any} */
  const next = { ...base, id }
  for (const k of PARTS) if (e[k]) next[k] = e[k]
  for (const k of /** @type {const} */ (['filesRead', 'filesWritten', 'outputTail'])) if (e[k].length) next[k] = e[k]
  const over = at >= 0 && ENDED(base.status)
  if (e.kind === 'complete') {
    const status = e.status.toLowerCase()
    next.status = STATUSES.has(status) ? status : 'completed'
    next.summary = e.summary || e.text || base.summary
  } else if (!over) {
    if (e.kind === 'spawn_requested') next.status = 'queued'
    else if (['start', 'thinking', 'progress', 'tool'].includes(e.kind)) next.status = 'running'
  }
  if (at >= 0) return agents.map((a, i) => (i === at ? next : a))
  return [...agents, next].sort((a, b) => a.depth - b.depth || a.taskIndex - b.taskIndex)
}
