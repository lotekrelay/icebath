// One sign-in as the server runs it: what it says, its link and its code, its question, and how it ended. The server does the work and keeps what it
// gets. This client opens links in this browser, passes on what the person answers, and never sees a credential.

import { effect, signal, untrack } from '../core/signal.js'
import { Failure, SignInService } from '../gen/signin.js'
import { act, task } from '../link/act.js'
import { here } from '../link/here.js'
import { did, failed } from '../link/outcome.js'

/** @typedef {{ kind: string, name: string, account?: string }} Subject */
/** @typedef {{ signIn: import('../gen/signin.js').SignIn, identity: string, added: boolean, again: boolean, tools: import('../gen/signin.js').Tool[], toolsError: string }} Signed How a sign-in that worked ended. */
/** @typedef {{ question: string, text: string }} Reply */
/**
 * @typedef {object} Attempt
 * @property {Subject} subject
 * @property {string} [profile] The profile it is for, the window's own when it is empty.
 * @property {string} method
 * @property {Record<string, string>} [settings]
 * @property {string} [title] What the new account is called.
 * @property {string} [into]
 * @property {string} [draft]
 * @property {Reply[]} [replay] Answers of the attempt before, given again to the same questions.
 */
/** @typedef {import('../gen/signin.js').Step} Step */
/**
 * @typedef {object} View What a sign-in shows now.
 * @property {string} id
 * @property {string[]} lines
 * @property {string} link
 * @property {string} code
 * @property {'' | 'opened' | 'blocked'} opened What became of a link the server asked to open.
 * @property {string} redirect Where the browser comes back to.
 * @property {boolean} pasted The address the browser ended on was taken.
 * @property {Step | null} ask The question that waits, or the last one while the server looks at its answer.
 * @property {boolean} answered
 * @property {number} began
 */

/** @returns {View} */
const blank = () => ({ id: '', lines: [], link: '', code: '', opened: '', redirect: '', pasted: false, ask: null, answered: false, began: Date.now() })

/** A line of the server without control characters. @param {string} line */
const plain = (line) => line.replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, '').replace(/[\x00-\x08\x0b-\x1f\x7f]/g, '')

/** Whether a link may be opened: a whole web address, exactly as it was sent. @param {string} link */
export function opens(link) {
  if (link !== link.trim()) return false
  try { const url = new URL(link); return /^https?:$/.test(url.protocol) && url.host !== '' } catch { return false }
}

/** Opens a link in a new tab of this browser. It returns false when the browser did not allow it. @param {string} link */
export function openTab(link) {
  if (!opens(link)) return false
  // A tab that is opened without its opener says nothing about whether it opened, so the tie is cut right after.
  const tab = window.open('about:blank', '_blank')
  if (!tab) return false
  tab.opener = null
  tab.location.replace(link)
  return true
}

/**
 * A sign-in that can be started, and started again. done runs once it worked.
 * @param {(signed: Signed) => void} [done]
 * @param {string} [owner] The profile of a sign-in that other work began, the window's own when it is empty.
 */
export function flow(done = () => {}, owner = '') {
  const view = signal(blank())
  /** How the last attempt failed. @type {import('../core/signal.js').Signal<string>} */
  const failure = signal('')
  /** Whether steps of a sign-in that other work began are shown, which ends with its last step. */
  const followed = signal(false)
  /** @type {Attempt | null} */
  let last = null
  /** @type {Signed | null} */
  let signed = null
  /** @type {Reply[]} */
  let given = []
  /** @type {Reply[]} */
  let replay = []
  let profile = ''
  const change = (/** @type {Partial<View>} */ part) => { view.value = { ...view.peek(), ...part } }

  const run = task('Sign in', (/** @type {Attempt} */ a) => SignInService.Start({
    profile, subject: { kind: a.subject.kind, name: a.subject.name, account: a.subject.account ?? '' }, method: a.method, settings: a.settings ?? {}, title: a.title ?? '', into: a.into ?? '', draft: a.draft ?? '',
  }), { progress: (_, m) => { hear(m); return undefined }, outcome: (m) => (m.done ? ended(m) : null) })
  /** accepted is about a return a client relayed, which this one never does. @param {import('../gen/signin.js').AnswerResponse} a */
  const taken = (a) => { a.accepted; return did() }
  const answering = act('Answer the sign-in', (/** @type {number} */ question, /** @type {string} */ text) => SignInService.Answer({ profile, id: view.peek().id, question, text }), taken)
  const pasting = act('Send the address', (/** @type {string} */ pasted) => SignInService.Answer({ profile, id: view.peek().id, pasted }), taken)
  const cancelling = act('Cancel the sign-in', () => SignInService.Cancel({ profile, id: view.peek().id }), () => did())
  // The sheet shows how each of them went, so none of them is told a second time.
  effect(() => { run.outcome.value; answering.outcome.value; pasting.outcome.value; cancelling.outcome.value })

  /** @param {Step} m */
  function ended(m) {
    failure.value = m.failure
    if (m.signIn && m.failure === Failure.UNSPECIFIED) {
      signed = { signIn: m.signIn, identity: m.identity, added: m.added, again: m.again, tools: m.tools, toolsError: m.toolsError }
      return did()
    }
    const reason = m.error.replace(/\.$/, '')
    const lines = m.advice.flatMap((a) => a.split('\n')).map(plain).filter((l) => l.trim() && !(reason && l.includes(reason)))
    const said = m.error || lines.shift() || ''
    return failed(plain(said), { next: lines.join('\n') })
  }

  /** Takes in one step. @param {Step} m */
  function hear(m) {
    if (m.keepalive) return
    const now = view.peek()
    /** @type {Partial<View>} */
    const next = {}
    if (m.id) next.id = m.id
    if (m.say.length) next.lines = [...now.lines, ...m.say.map(plain)]
    if (m.redirect && m.redirect !== now.redirect) { next.redirect = m.redirect; next.pasted = false; pasting.clear() }
    if (m.link && m.link !== now.link) { next.link = m.link; next.code = m.code; next.opened = '' } else if (m.code) next.code = m.code
    if (m.open && m.link) next.opened = openTab(m.link) ? 'opened' : 'blocked'
    if (m.ask) { next.ask = m; next.answered = false; answering.clear() }
    if (m.done) { followed.value = false; if (untrack(() => !run.pending.value)) { const o = ended(m); if (signed) done(signed); else run.outcome.value = o } }
    change(next)
    if (!m.ask) return
    if (replay[0]?.question === m.ask) { const { text } = /** @type {Reply} */ (replay.shift()); queueMicrotask(() => answer(text)) } else replay = []
  }

  /** @param {Attempt} a */
  async function start(a) {
    if (run.running) return
    last = a
    signed = null
    given = []
    replay = [...(a.replay ?? [])]
    // Every later call names the same profile, wherever the window goes meanwhile.
    profile = a.profile || owner || here.profile.peek()
    failure.value = ''
    // The question of an attempt that is tried again stays in view until this attempt has something else to show.
    const ask = replay.length ? view.peek().ask : null
    view.value = { ...blank(), ask, answered: !!ask }
    await run.run(a)
    if (signed) done(signed)
  }

  /** @param {string} text */
  async function answer(text) {
    const { ask, answered } = view.peek()
    if (!ask) return
    if (!going() && last) return start({ ...last, replay: [...given.slice(0, -1), { question: ask.ask, text }] })
    if (answered || answering.running) return
    given.push({ question: ask.ask, text })
    change({ answered: true })
    const o = await answering.run(ask.question, text)
    // An answer that came after the end is dropped, and the last step says how the sign-in went.
    if (o.tone !== 'bad' || o.error?.code === 'not_found') return
    given.pop()
    change({ answered: false })
  }

  /** @param {string} address */
  async function paste(address) {
    if (!address.trim() || pasting.running) return
    if ((await pasting.run(address)).tone !== 'bad') change({ pasted: true })
  }

  const going = () => untrack(() => run.pending.value || followed.value)

  return {
    view, failure, run, answering, pasting, cancelling, start, answer, paste,
    /** Whether the sign-in runs. */
    going: () => run.pending.value || followed.value,
    /** Why the answer that was given did not do, empty while nothing is wrong with it. */
    refused: () => {
      const o = answering.outcome.value
      if (o?.tone === 'bad' && o.error?.code !== 'not_found') return o
      const end = run.outcome.value
      return !run.pending.value && end?.tone === 'bad' && view.value.ask && given.length && failure.value !== Failure.REPLACED && failure.value !== Failure.CANCELLED ? end : null
    },
    /** Tries the same way again from its start. */
    again: () => { if (last) start({ ...last, replay: [] }) },
    /** Asks the server to end it. A sign-in that already got its credential keeps it, and says so. */
    async cancel() {
      if (!going()) return
      if (!view.peek().id || (await cancelling.run()).tone === 'bad') run.stop()
    },
    /** Shows a step of a sign-in that other work began. @param {Step} step */
    follow(step) {
      if (!followed.peek() && !step.done) { profile = owner || here.profile.peek(); failure.value = ''; run.outcome.value = null; view.value = blank(); followed.value = true }
      hear(step)
    },
    /** The work that began the sign-in is over, which its own answer says. */
    unfollow() { followed.value = false; view.value = blank() },
    /** Forgets everything, the answers first. */
    reset() { last = null; given = []; replay = []; failure.value = ''; run.clear(); answering.clear(); pasting.clear(); view.value = blank() },
  }
}
