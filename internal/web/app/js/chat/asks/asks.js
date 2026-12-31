// What waits for the person, at the end of the transcript, and what to do about a failure.
//
// The front request stands open, and is held by its name: one that arrives never takes its place. Nothing here takes the focus or a letter while
// the person types. Alt and a digit answer the front request, Alt+0 says no, and Alt+G goes into it. After an answer the focus is in the
// message field again, and an Enter meant for what was just settled does not send the draft.

import { choose, each, h, when } from '../../core/dom.js'
import { typesIn } from '../../core/focus.js'
import { useCommands } from '../../core/keys.js'
import { clock } from '../../core/settled.js'
import { computed, effect, onCleanup, signal } from '../../core/signal.js'
import { McpService } from '../../gen/plugins_mcp.js'
import { WriteBar } from '../../gen/sessions.js'
import { here, stayed } from '../../link/here.js'
import { live } from '../../link/live.js'
import { waiting } from '../../link/queue.js'
import { ongoing, writing } from '../../link/sessions.js'
import { openOutside } from '../../shell/nav.js'
import { span, when as clockTime } from '../../ui/format.js'
import { cmdline, inline, note, st } from '../../ui/parts.js'
import { aboutOf, meaningOf, requestCard, titleOf } from '../../ui/request.js'
import { reveal } from '../../ui/reveal.js'
import { connectionSignIns } from './connection.js'
import { trouble } from './trouble.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../link/queue.js').Request} Request */
/**
 * A request as the conversation shows it.
 * @typedef {object} Item
 * @property {string} id Names it. It stays the same while the conversation goes on in another session.
 * @property {Request} r
 * @property {boolean} here It belongs to this conversation, or to none, so it can stand open.
 * @property {boolean} held Another window holds its conversation, so the server takes no answer from this one.
 * @property {string} where The conversation it belongs to when that is another one.
 */

/** How long an Enter counts for what was settled last. */
const MEANT = 600
/** How long after a key the next one still belongs to the same text. */
const FLIGHT = 1000
/** The kinds the server takes from the window that may write in the conversation alone. */
const FENCED = ['approval', 'questions', 'account']

/** What waits: that of this conversation first, then what belongs to none, then that of the others. The account that ran out here is told with
 * the failure it caused. @param {Chat} chat @param {() => number} now @returns {Item[]} */
function gather(chat, now) {
  /** @type {Item[]} */
  const own = [], /** @type {Item[]} */ loose = [], /** @type {Item[]} */ others = []
  const running = ongoing.value?.sessions ?? []
  // What was kept for a window that left is anybody's once its time is over.
  const kept = (/** @type {{ bar: WriteBar, until: Date | null }} */ { bar, until }) => bar !== WriteBar.CLAIMED || !until || until.getTime() > now()
  for (const r of waiting.value) {
    const id = `${r.kind} ${'id' in r.item ? r.item.id : r.session}`, fenced = FENCED.includes(r.kind)
    const at = running.find((s) => s.sessionId === r.session)
    if (chat.id && r.session === chat.id) { if (r.kind !== 'account') own.push({ id, r, here: true, held: fenced && chat.mine() === false && kept(writing(chat.id, chat.profile)), where: '' }) }
    else if (!r.session) loose.push({ id, r, here: true, held: false, where: 'outside any conversation' })
    else others.push({ id, r, here: false, held: fenced && !!at && !at.mine && !at.shared && (!!at.holder || at.writeBar !== WriteBar.UNSPECIFIED) && kept({ bar: at.writeBar, until: at.claimedUntil }), where: r.title || 'another conversation' })
  }
  return [...own, ...loose, ...others]
}

/** The profile of a request when it is not the window's. @param {Request} r */
const foreign = (r) => (r.profile && r.profile !== here.profile.value ? `profile ${r.profile}` : '')

/** What waits for the person and what to do about a failure, at the end of the transcript. @param {Chat} chat @returns {import('../../core/dom.js').Child} */
export function asks(chat) {
  const second = clock(), all = computed(() => gather(chat, () => second.value)), picked = signal('')
  const front = computed(() => all.value.find((i) => i.here && i.id === picked.value) ?? all.value.find((i) => i.here) ?? null)
  effect(() => { picked.value = front.value?.id ?? '' })
  const rest = computed(() => all.value.filter((i) => i.id !== front.value?.id))

  // The server puts a connection request in front of the person only in a conversation whose own prompts a window follows, and else hands the
  // agent links. What the stream says is in the list of everything that waits already.
  const prompts = live(() => (chat.id ? McpService.Watch({ session: chat.id, profile: chat.profile }) : null), { start: () => 0, take: (n) => n + 1, resting: true, name: 'The connection requests of the conversation' })

  /** @type {HTMLElement} */
  let el
  let inside = false, fell = -Infinity, flight = false
  /** The last key that was pressed in here, or in the field the focus went back to. */
  let key = { at: -Infinity, name: '' }
  /** @type {Element | null} */
  let landed = null
  /** The focus after what stood in front went or changed: out of it and back into the field, also when the request goes on under the same name. What
   * the person was about to press or to type was for what was there before. */
  function follow() {
    if (!inside) return
    const now = performance.now(), typing = typesIn(document.activeElement) && key.name !== 'Enter' && now - key.at < FLIGHT
    queueMicrotask(() => {
      if (el.contains(document.activeElement)) return
      inside = false
      const at = document.activeElement
      if (at && at !== document.body && at.isConnected) return
      chat.field.focus()
      fell = now
      flight = typing
      landed = document.activeElement
    })
  }
  /** Goes to what takes text in the front request, or opens it. It never presses an answer. */
  function into() {
    const card = /** @type {HTMLElement | null} */ (el.querySelector('.ask'))
    if (!card) return
    const at = [...card.querySelectorAll('[data-into]')].find((x) => x.checkVisibility())
    if (at instanceof HTMLButtonElement) { at.focus(); at.click(); return }
    const to = /** @type {HTMLElement | null | undefined} */ (at?.querySelector('input,textarea') ?? card.querySelector('.opts [tabindex="0"]') ?? card.querySelector('.acts button:not([disabled])'))
    to?.focus()
  }
  // The rest of a word or a password that was on its way into a request does not land in the draft, and an Enter meant for the request sends nothing.
  const early = (/** @type {KeyboardEvent} */ e) => {
    if (!landed || e.target !== landed || e.ctrlKey || e.altKey || e.metaKey) return
    const now = performance.now(), goes = flight ? now - key.at < FLIGHT : e.key === 'Enter' && now - fell < MEANT
    key = { at: now, name: e.key }
    if (goes) { e.preventDefault(); e.stopImmediatePropagation() } else landed = null
  }
  addEventListener('keydown', early, true)
  onCleanup(() => removeEventListener('keydown', early, true))

  useCommands(() => [{ title: 'Go into the request', key: 'Alt+G', group: 'The open request', run: () => {
    if (front.value) into()
    else /** @type {HTMLElement | null} */ (el.querySelector('.others button'))?.focus()
  }, when: () => all.value.length > 0 }], { shown: chat.active })

  // A command of a request can be answered once another conversation shows, and then it leads nowhere.
  const ways = (/** @type {Request} */ r) => ({ open: openOutside, page: (/** @type {string} */ target, /** @type {string} */ argument) => { if (stayed() && (!r.session || r.session === chat.id)) chat.go(target, argument) }, shown: chat.active, reads: 'Alt+G' })
  const card = choose(() => { const f = front.value; return f ? `${f.held} ${meaningOf(f.r)}` : '' }, (key) => {
    const f = front.peek()
    follow()
    if (!key || !f) return null
    const r = { ...f.r, title: [f.where, foreign(f.r)].filter(Boolean).join(', ') }
    return f.held ? heldCard(chat, r) : [requestCard(r, ways(r)), r.kind === 'connection' ? connectionSignIns(() => { const now = front.value?.r; return now?.kind === 'connection' ? now : r }) : null]
  })
  el = h('section.asks', { 'aria-label': 'Waiting for you', onfocusin: () => { inside = true }, onkeydown: (/** @type {KeyboardEvent} */ e) => { key = { at: performance.now(), name: e.key } },
    onfocusout: (/** @type {FocusEvent} */ e) => { if (e.relatedTarget && !el.contains(/** @type {Node} */ (e.relatedTarget))) inside = false } },
  () => (prompts.state === 'ended' && prompts.error ? h('p.trouble-line', st('fail', 'Failed', { bare: true }), h('span', `This window cannot ask you about servers the agent wants to connect. ${prompts.error.message}`)) : null),
  trouble(chat, () => !!front.value), card, when(() => rest.value.length > 0, () => h('div.others',
    h('div.muted', st('need', () => { const n = rest.value.length; return front.value ? `${n} more waiting` : `${n} waiting in other conversations` })),
    each(rest, (i) => i.id, (i) => line(chat, i, () => { picked.value = i.peek().id })))))
  return el
}

/** A request that is not the open one. @param {Chat} chat @param {{ readonly value: Item, peek(): Item }} i @param {() => void} open */
function line(chat, i, open) {
  const now = clock(), own = i.peek().here
  const go = () => { const { r } = i.peek(); chat.open({ id: r.session, profile: r.profile }) }
  return h('button.waits', { type: 'button', onclick: () => (own ? open() : go()) },
    h('span.where', h('span.clip', () => i.value.where), h('span', () => foreign(i.value.r))),
    h('b.clip', () => reveal(titleOf(i.value.r))), h('span.what.clip', () => reveal(aboutOf(i.value.r))),
    h('span.num.muted', () => (i.value.held ? 'answered elsewhere' : i.value.r.deadline ? span(Math.max(0, i.value.r.deadline - now.value)) : '')), h('span.to', own ? 'Open' : 'Go there'))
}

/** Why a request is not answered in this window, and what helps. @param {Chat} chat */
function whyHeld(chat) {
  const { bar, until } = writing(chat.id, chat.profile)
  if (bar === WriteBar.CLAIMED) return `The window that had this conversation left, and it is kept for that window${until ? ` until ${clockTime(until)}` : ' for a moment'}. Then you can answer here.`
  if (bar === WriteBar.SERVER) return 'This conversation belongs to no window, such as one of a chat app, a schedule or another agent, so it is answered there. Branch it to go on with a copy of it here.'
  if (bar === WriteBar.PROCESS) return 'Another icebath process runs this conversation, so it is answered there. Branch it to go on with a copy of it here.'
  return 'Another window has this conversation open, so it is answered there. Branch it to go on with a copy of it here.'
}

/** A request this window may not answer: everything it says, and why. @param {Chat} chat @param {Request} r */
function heldCard(chat, r) {
  return h('section.ask', { role: 'group', 'aria-label': titleOf(r) },
    h('header', h('i.cut'), h('h2', reveal(titleOf(r))), r.title ? h('span.muted.clip', r.title) : null),
    r.kind === 'approval' ? [r.item.command ? cmdline(reveal(r.item.command)) : null, r.item.reason ? h('p.why', inline(reveal(r.item.reason))) : null, r.item.edits.map((e) => h('p.why', e.before === null ? 'Creates ' : e.after === null ? 'Deletes ' : 'Changes ', h('code', reveal(e.path))))]
      : r.kind === 'questions' ? r.item.questions.map((q) => h('p.why', inline(reveal(q.text)))) : h('p.why', reveal(aboutOf(r))),
    note('warn', h('span', () => whyHeld(chat))))
}
