// Why the last reply failed, told once, with everything the server offers to do about it.

import { choose, each, h } from '../../core/dom.js'
import { choice } from '../../core/store.js'
import { clock } from '../../core/settled.js'
import { computed, effect, signal, untrack } from '../../core/signal.js'
import { AgentService, NoticeKind, RemedyKind } from '../../gen/plugins_agent.js'
import { ProviderService } from '../../gen/provider.js'
import { act } from '../../link/act.js'
import { want } from '../../link/desk.js'
import { here } from '../../link/here.js'
import { did, partly, worked } from '../../link/outcome.js'
import { moment, span, when as time } from '../../ui/format.js'
import { button, inline, outcome, st } from '../../ui/parts.js'
import { gate, named } from '../../ui/request.js'
import { reveal } from '../../ui/reveal.js'

/** @typedef {import('../chat.js').Chat} Chat */
/** @typedef {import('../../gen/plugins_agent.js').Remedy} Remedy */
/** @typedef {{ from: object, words: string, remedies: Remedy[] }} Trouble from is the server's message, the same one until the next reply starts. */

/** When the last message of a session goes out again, in Unix milliseconds. The server keeps the wait through a restart and tells it only in the answer
 * that starts it, so this browser remembers it. */
const waits = choice('chat waits', /** @type {Record<string, number>} */ ({}))
/** How long after its time a wait that nobody ended is forgotten. */
const OVER = 60_000
/** The kinds that wait for a time to come. @type {string[]} */
const LATER = [RemedyKind.WAIT_RESET, RemedyKind.RETRY_AT]
/** The kinds the page of the providers is for. @type {string[]} */
const PAGES = [RemedyKind.CHANGE_KEY, RemedyKind.ADD_CREDIT, RemedyKind.CHECK_ENDPOINT, RemedyKind.OPEN_PROVIDERS, RemedyKind.CONNECT_PROVIDER]

/** What went wrong. An account that ran out and a refused sign-in say more than the failure they cause. @param {Chat} chat @returns {Trouble | null} */
function happened({ now }) {
  const out = now.exhausted.value ?? now.signIn.value
  if (out) return { from: out, words: out.words, remedies: out.remedies }
  const failure = now.failure.value
  return failure ? { from: failure, words: failure.message, remedies: failure.remedies } : null
}

/** What the notice of the failed reply says, one paragraph each. The last one is what the provider itself said. The transcript leaves the notice out while
 * this shows. @param {Chat} chat @returns {string[]} */
function told({ now }) {
  const all = now.entries.value, last = all.at(-1)?.reply
  const e = all.findLast((x) => x.reply === last && x.noted?.kind === NoticeKind.FAILED)
  return (e?.notice ?? '').split(/\n\s*\n/).map((p) => p.trim()).filter(Boolean)
}

/** @param {Chat} chat @param {() => boolean} under Whether a request waits here. It comes first and has the keys. @returns {import('../../core/dom.js').Child} */
export function trouble(chat, under) {
  const hidden = signal(/** @type {object | null} */ (null)), minute = clock(10_000)
  const armed = computed(() => { const at = waits.value[chat.id] ?? 0; return at + OVER > minute.value ? at : 0 })
  const arm = (/** @type {string} */ session, /** @type {number} */ at) => {
    const next = Object.fromEntries(Object.entries(waits.peek()).filter(([id, t]) => id !== session && t + OVER > Date.now()))
    waits.value = at ? { ...next, [session]: at } : next
  }
  // A reply that runs is what the message waited for.
  effect(() => { if (chat.now.busy.value && armed.value) untrack(() => arm(chat.id, 0)) })
  const none = {}
  const is = computed(() => {
    const t = happened(chat)
    if (t) return t.from === hidden.value ? null : t
    // The server tells why a reply failed only to the windows that saw it, and a wait outlives that.
    return armed.value && !chat.now.busy.value ? /** @type {Trouble} */ ({ from: none, words: 'The last reply failed.', remedies: [] }) : null
  }, (a, b) => a?.from === b?.from)
  return choose(() => (is.value ? (under() ? 'short' : 'whole') : ''), (how) => {
    if (!how) return null
    if (how === 'short') return h('p.trouble-line', st('fail', 'Failed', { bare: true }), h('span', () => reveal(is.value?.words ?? '')))
    return choose(() => is.value?.from, () => {
      const t = is.peek()
      return t ? whole(chat, t, { armed: () => armed.value, arm, dismiss: () => { hidden.value = t.from; if (t.from === none) arm(chat.id, 0); chat.field.focus() } }) : null
    })
  })
}

/** @param {Chat} chat @param {Trouble} t @param {{ armed: () => number, arm: (session: string, at: number) => void, dismiss: () => void }} o */
function whole(chat, t, { armed, arm, dismiss }) {
  const now = clock(), { perform, actions } = remedies(chat, t, arm)
  // It stands behind the gate of the requests: one card on the page has the keys, and nothing is pressed that came or moved just now.
  const still = gate({ shown: chat.active })
  const mine = () => chat.mine() !== false
  const cancel = act('Do not wait', (/** @type {string} */ sessionId, /** @type {string} */ profile) => AgentService.WaitAccount({ sessionId, profile, cancel: true }), (_, sessionId) => { arm(sessionId, 0); return did() })
  const busy = () => [...actions, cancel].some((a) => a.pending.value)
  /** @returns {{ title: string, about: string, at: number, run: () => void }[]} */
  const all = () => (mine() ? [
    ...t.remedies.filter((m) => !armed() || !LATER.includes(m.kind)).map((m) => ({ title: m.label, about: m.about, at: m.at?.getTime() ?? 0, run: () => perform(m) })),
    ...(armed() ? [{ title: 'Do not wait', about: 'Your message stays unsent until you send it again.', at: 0, run: () => { cancel.run(chat.id, chat.profile) } }] : []),
  ] : [])
  const press = (/** @type {() => void} */ run) => (/** @type {Event | undefined} */ e = undefined) => { if (!untrack(busy) && still.takes(e)) run() }
  const keyOf = (/** @type {number} */ i) => (i < 9 ? `Alt+${i + 1}` : undefined)
  still.commands(() => [...all().map((m, i) => ({ title: m.title, key: keyOf(i), group: 'The failure', run: press(m.run) })), { title: 'Dismiss', key: 'Alt+0', group: 'The failure', run: press(dismiss) }])
  // The digits mean something else once a remedy came or went.
  let were = untrack(() => all().map((m) => m.title).join('\n'))
  effect(() => { const now = all().map((m) => m.title).join('\n'); if (now !== were) { were = now; untrack(() => still.moved()) } })
  const el = h('section.trouble', { role: 'alert', 'aria-label': 'The reply failed' }, h('i.cut'), h('div.grow',
    h('p.prose', st('fail', 'Failed', { bare: true }), ' ', reveal(t.words)),
    () => { const all = told(chat), said = all.at(-1); return said && said !== t.words ? h('p.help.pre', inline(reveal(said))) : null },
    () => { const all = told(chat).slice(0, -1); return all.length ? h('details', h('summary', 'More about it'), all.map((p) => h('p.help.pre', inline(reveal(p))))) : null },
    () => (armed() ? h('p.help', st('run', 'Waiting', { bare: true }), ' ', h('span', { title: moment(new Date(armed())) }, `Your last message goes out again at ${time(new Date(armed()))}`), h('span.num', () => (armed() > now.value ? `, in ${span(armed() - now.value)}.` : '.'))) : null),
    () => (mine() ? null : h('p.help', 'Another window has this conversation open, so this is settled there.')),
    h('div.remedies', each(all, (m, i) => `${i} ${m.title}`, (m, i) => h('div.remedy', button({ title: m.peek().title, run: press(() => m.peek().run()) }, { label: named(m.peek().title, untrack(() => keyOf(i.value)), still.keys), disabled: still.fresh }),
      h('span.help', () => m.value.about, () => (m.value.at > now.value ? h('span.num', ` In ${span(m.value.at - now.value)}.`) : null))))),
    [...actions, cancel].map((a) => outcome(a)),
    h('div.row', () => (busy() ? st('run', 'Working') : null), h('span.grow'), button({ title: 'Dismiss', run: press(dismiss) }, { small: true, kind: 'ghost', label: named('Dismiss', 'Alt+0', still.keys), disabled: still.fresh })),
    h('p.help', { role: 'status' }, () => (still.missed() ? 'That moved just before you pressed it, so nothing was done. Press it again.' : ''))))
  still.stands(el)
  return el
}

/** What each remedy does. @param {Chat} chat @param {Trouble} t @param {(session: string, at: number) => void} arm */
function remedies(chat, t, arm) {
  /** @typedef {{ sessionId: string, profile: string }} At The conversation a remedy was pressed in. Everything it takes goes there, whatever shows meanwhile. */
  const wait = act('Send the message again', (/** @type {At} */ at, /** @type {string} */ provider, /** @type {boolean} */ now) => AgentService.WaitAccount({ ...at, provider, now }), (a, at) => {
    if (a.state === 'armed') { arm(at.sessionId, a.retryAt?.getTime() ?? 0); return did() }
    return a.state === 'idle' ? partly('The server does not know when the account resets, so nothing waits. Send the message again yourself.') : did()
  })
  const set = act('Change the account', (/** @type {At} */ at, /** @type {{ provider: string, account?: string, onExhausted?: string }} */ to) => AgentService.SetAccount({ ...at, ...to, retry: true }), (a) => (a.warning ? partly(a.said, { detail: a.warning }) : did(a.said)))
  const always = act('Always rotate the accounts', (/** @type {At} */ at, /** @type {string} */ provider) => ProviderService.SetOnExhausted({ profile: at.profile, provider, policy: 'rotate' }), () => did())

  /** Signs in and sends the message again. The sheet signs in to the window's profile, so another one takes the server's own command.
   * @param {At} at @param {Remedy} m */
  async function signIn(at, m) {
    if (chat.profile !== here.profile.peek()) return chat.say(m.line || `/providers ${m.provider}`)
    const settled = await want('signin', t.words, { provider: m.provider, account: m.account, profile: at.profile })
    // A new account is one to switch to, and the server offers that. A sign-in that works again takes the message again.
    if (settled && m.kind === RemedyKind.SIGN_IN) wait.run(at, m.provider, true)
  }
  /** @param {Remedy} m */
  function perform(m) {
    const its = chat.profile === here.profile.peek(), at = { sessionId: chat.id, profile: chat.profile }
    switch (m.kind) {
      case RemedyKind.WAIT_RESET: return void wait.run(at, m.provider, false)
      case RemedyKind.RETRY_AT: return void wait.run(at, m.provider, !!m.at && m.at.getTime() <= Date.now())
      case RemedyKind.RETRY_NOW: return void wait.run(at, m.provider, true)
      case RemedyKind.SWITCH_ACCOUNT: return void set.run(at, { provider: m.provider, account: m.account })
      case RemedyKind.ROTATE_SESSION: return void set.run(at, { provider: m.provider, onExhausted: 'rotate' })
      case RemedyKind.ROTATE_ALWAYS: return void always.run(at, m.provider).then((o) => { if (worked(o)) wait.run(at, m.provider, true) })
      case RemedyKind.SIGN_IN: case RemedyKind.ADD_ACCOUNT: return void signIn(at, m)
      case RemedyKind.PICK_MODEL: return void chat.view('model')
      case RemedyKind.CHOOSE_EFFORT: return void chat.view('reasoning')
      case RemedyKind.RUN_DOCTOR: if (its && chat.go('doctor')) return
    }
    // A page shows the window's profile, so for another one the command says it here.
    if (its && PAGES.includes(m.kind) && chat.go('providers', m.provider)) return
    chat.say(m.line || `/providers ${m.provider}`.trim())
  }
  return { perform, actions: [wait, set, always] }
}
