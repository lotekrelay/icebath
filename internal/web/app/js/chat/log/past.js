// What the stream does not send: messages from before a summary, and the place a search or a link leads to. Earlier pages join the transcript at
// its top. A place far from the end shows by itself until the pages between it and the end are read or the person goes back to now.

import { computed, effect, onCleanup, signal, untrack } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { act } from '../../link/act.js'
import { load } from '../../link/load.js'
import { did, failed, note, worked } from '../../link/outcome.js'
import { Transcript } from '../transcript.js'
import { spotOf, stands } from './spot.js'

/** @typedef {import('../../gen/sessions.js').Message} Message */
/** @typedef {import('../transcript.js').Entry} Entry */

/** How many messages come at a time, how much of a long result comes with them, and how many a search for one looks through at a time. */
const PAGE = 120, CHARS = 4000, SEEK = 500, BEFORE = 40

/** What tells a message from another one, through every copy of it. @param {Message} m */
const nameOf = (m) => m.uid || String(m.id)

/** @param {readonly Message[]} messages @returns {Entry[]} */
function entriesOf(messages) {
  const t = new Transcript()
  t.building = true
  for (const message of messages) t.add({ message })
  return t.entries
}

/** @param {import('../chat.js').Chat} chat */
export function past(chat) {
  const live = chat.now.entries
  /** The messages before those of the stream. */
  const before = signal(/** @type {Message[]} */ ([]))
  /** Where the next earlier page ends: undefined before the first was read, empty when there is none. */
  let cursor = /** @type {string | undefined} */ (undefined)
  const done = signal(false)
  /** A stretch away from the end. from counts the messages before it. */
  const apart = signal(/** @type {{ messages: Message[], from: number, more: boolean } | null} */ (null))
  /** The message the person asked for. */
  const mark = signal({ id: 0, uid: '' })

  /** @typedef {import('./spot.js').Spot} Spot */
  const all = (/** @type {Spot} */ at) => ({ ...at, view: 'display', includeLineage: true, toolPreviewChars: CHARS })
  const own = () => new Set(live.peek().flatMap((e) => (e.message ? [nameOf(e.message)] : [])))
  const firstLive = computed(() => { const e = chat.now.settled.value ? live.value.find((x) => x.message?.id) : null; return e?.message ? nameOf(e.message) : '' })
  const first = load(() => (chat.id && firstLive.value ? SessionService.Page({ ...all({ id: chat.id, profile: chat.profile }), limit: 1 }) : null), { name: 'The beginning of the conversation' })
  // That the beginning could not be read leaves the way back open, and taking it says what is wrong.
  effect(() => { first.state })
  const has = computed(() => !done.value && !!firstLive.value && !apart.value && (first.value ? !!first.value.messages[0] && nameOf(first.value.messages[0]) !== firstLive.value : first.state === 'broken'))

  let added = 0
  const pages = act('Read the earlier messages', (/** @type {Spot} */ at) => SessionService.Page({ ...all(at), latest: true, limit: cursor === undefined ? Math.min(own().size + PAGE, 2000) : PAGE, ...(cursor ? { before: cursor } : {}) }), (a, at) => {
    if (!stands(chat, at)) return did()
    const known = own()
    for (const m of before.peek()) known.add(nameOf(m))
    const now = a.messages.filter((m) => !known.has(nameOf(m)))
    added = now.length
    cursor = a.hasMore ? a.nextCursor : ''
    if (!cursor) done.value = true
    if (now.length) before.value = [...now, ...before.peek()]
    return did()
  })
  /** Reads pages until one has something new. */
  async function older() {
    const at = spotOf(chat)
    for (;;) {
      const o = await pages.run(at)
      if (!worked(o) || !stands(chat, at) || added || !cursor) return
    }
  }

  /** What the search for a message looks through next. */
  let from = 0
  const jumps = act('Show the message', (/** @type {number} */ message, /** @type {Spot} */ at) => SessionService.Jump({ ...at, message, limit: PAGE, toolPreviewChars: CHARS }), (a, message, at) => {
    if (!stands(chat, at)) return did()
    if (!a.found) return note('')
    land(a.messages, a.offset, a.hasNewer, message)
    return did()
  })
  const seeks = act('Show the message', (/** @type {number} */ message, /** @type {Spot} */ at) => SessionService.Page({ ...all(at), offset: from, limit: SEEK }), (a, message, at) => {
    if (!stands(chat, at)) return did()
    const i = a.messages.findIndex((m) => m.id === message)
    if (i < 0) { from += a.messages.length; return a.hasMore && a.messages.length ? note('') : failed('This message is no longer part of the conversation.') }
    const start = Math.max(0, i - BEFORE)
    land(a.messages.slice(start), from + start, a.hasMore, message)
    return did()
  })
  /** Shows a stretch with a message in it, or only marks the message when the transcript has it under another number. @param {Message[]} messages @param {number} start @param {boolean} more @param {number} id */
  function land(messages, start, more, id) {
    const uid = messages.find((m) => m.id === id)?.uid ?? ''
    mark.value = { id, uid }
    if (uid && own().has(uid)) return
    apart.value = { messages, from: start, more }
    meet()
  }
  /** Joins a stretch that reaches the messages of the stream to them. */
  function meet() {
    const a = apart.peek(), known = own()
    if (!a?.messages.some((m) => known.has(nameOf(m)))) return
    before.value = a.messages.filter((m) => !known.has(nameOf(m)))
    cursor = undefined
    done.value = a.from === 0
    apart.value = null
  }
  const stretch = act('Read on', (/** @type {number} */ way, /** @type {Spot} */ at) => { const a = apart.peek(); return SessionService.Page({ ...all(at), ...(way < 0 ? { offset: Math.max(0, (a?.from ?? 0) - PAGE), limit: Math.min(PAGE, a?.from ?? 0) } : { offset: (a?.from ?? 0) + (a?.messages.length ?? 0), limit: PAGE }) }) }, (r, way, at) => {
    const a = apart.peek()
    if (!a || !stands(chat, at)) return did()
    apart.value = way < 0 ? { messages: [...r.messages, ...a.messages], from: Math.max(0, a.from - PAGE), more: a.more } : { ...a, messages: [...a.messages, ...r.messages], more: r.hasMore && r.messages.length > 0 }
    if (way > 0) meet()
    return did()
  })

  /** Finds a message by its ID, in the transcript or beyond it. @param {number} id */
  async function show(id) {
    const held = live.peek().find((e) => e.message?.id === id)?.message
    mark.value = { id, uid: held?.uid ?? '' }
    if (held || before.peek().some((m) => m.id === id)) { apart.value = null; return }
    from = 0
    const at = spotOf(chat)
    let o = await jumps.run(id, at)
    while (o.tone === 'note' && !o.said && !o.error && stands(chat, at) && mark.peek().id === id) o = await seeks.run(id, at)
  }
  function leave() { apart.value = null; mark.value = { id: 0, uid: '' } }

  let here = ''
  effect(() => {
    const now = `${chat.profile} ${chat.id}`
    untrack(() => { if (now === here) return; here = now; for (const a of [pages, jumps, seeks, stretch]) a.stop(); before.value = []; cursor = undefined; done.value = false; apart.value = null })
  })
  // The server takes a while to send all of a long conversation, and a moment for its newest messages, so those show until the rest is there.
  const late = signal(false)
  const opening = computed(() => !!chat.id && !chat.now.settled.value && !live.value.length)
  effect(() => {
    late.value = false
    if (!opening.value) return
    const timer = setTimeout(() => { late.value = true }, 250)
    onCleanup(() => clearTimeout(timer))
  })
  // A stretch that shows already joins what the stream sent.
  effect(() => { if (chat.now.settled.value && live.value.length && apart.peek()) untrack(meet) })
  // A message the address names is looked for once the stream sent what it has, or at once when that takes a while.
  effect(() => {
    const spot = chat.active() ? Number(chat.spot.value) || 0 : 0, ready = !!chat.id && (chat.now.settled.value || (late.value && opening.value))
    if (!ready) return
    untrack(() => { if (spot && mark.peek().id !== spot) show(spot); else if (!spot && chat.active() && mark.peek().id) leave() })
  })

  const newest = load((call) => {
    if (!late.value || !opening.value) return null
    const at = { id: chat.id, profile: chat.profile }
    return call(SessionService.Page({ ...all(at), latest: true, limit: PAGE })).then((a) => ({ at, messages: a.messages }))
  }, { name: 'The newest messages' })
  // The stream says what is wrong with the conversation, so this tells nothing of its own.
  effect(() => { newest.state })
  const glance = computed(() => { const n = newest.value; return opening.value && n?.messages.length && n.at.id === chat.id && n.at.profile === chat.profile ? entriesOf(n.messages) : null })

  const beforeEntries = computed(() => entriesOf(before.value)), apartEntries = computed(() => (apart.value ? entriesOf(apart.value.messages) : null))
  return {
    /** Everything to show, the earliest first. */
    entries: computed(() => apartEntries.value ?? glance.value ?? (beforeEntries.value.length ? [...beforeEntries.value, ...live.value] : live.value)),
    /** The newest messages show while the rest is on its way. */
    glancing: computed(() => !!glance.value),
    apart, mark, leave, older, has, pages, jumps, seeks, stretch,
    /** Reads on at one end of a stretch away from the end. @param {number} way */
    further: (way) => stretch.run(way, spotOf(chat)),
    looking: () => jumps.pending.value || seeks.pending.value,
    /** Whether a message is the one the person asked for. @param {Message | null | undefined} m */
    marks: (m) => { const { id: n, uid } = mark.value; return !!m && ((n > 0 && m.id === n) || (!!uid && m.uid === uid)) },
  }
}
