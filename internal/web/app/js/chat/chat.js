// What the parts of the conversation share: which conversation shows, what the server tells about it, the draft, the messages on their way, and
// how one part asks another for something. A part is a folder beside this file. It gets the Chat it draws, and knows this file and none of its
// siblings, apart from what panels.js and page.js put together:
//
//   log      the transcript, its live end, and the reader of a long result
//   compose  the message field, completion, attachments and the queue
//   asks     what waits for the person, and what to do about a failure
//   knobs    model, effort, speed, account and how it asks, and the settings behind them
//   chats    the conversations and what is done with one
//   agents   the subagents and the goal
//   ground   context, usage, history, checkpoints, folder, files and processes
//   speak    voice
//
// Everything with a value is live. Read chat.now.entries.value inside a function.

import { batch, computed, effect, onCleanup, signal, untrack } from '../core/signal.js'
import { choice, draft } from '../core/store.js'
import { ConfigService } from '../gen/config.js'
import { AgentService } from '../gen/plugins_agent.js'
import { WorkspaceService } from '../gen/plugins_workspace.js'
import { Refusal, Role, SessionService } from '../gen/sessions.js'
import { UiActionKind } from '../gen/slash.js'
import { Action, act } from '../link/act.js'
import { requestId, send as request } from '../link/call.js'
import { tell } from '../link/desk.js'
import { here } from '../link/here.js'
import { SURFACE } from '../link/host.js'
import { live } from '../link/live.js'
import { load } from '../link/load.js'
import { did, failed, note, words, worked } from '../link/outcome.js'
import { showing } from '../link/presence.js'
import { refused } from '../link/refusal.js'
import { follow, ongoing, writing } from '../link/sessions.js'
import { messageDraft, openTarget, perform } from '../shell/nav.js'
import { fold, unfold } from './pasted.js'
import { Transcript } from './transcript.js'

/** @typedef {import('./pasted.js').Fold} Fold */
/** @typedef {import('./transcript.js').Entry} Entry */
/** @template T @typedef {import('../core/signal.js').Signal<T>} Signal */
/** @template T @typedef {{ value: T }} Bound */
/** @typedef {ReturnType<typeof conversation>} Chat */

/**
 * What the message field has beside its text, which is messageDraft(session) of shell/nav.js with a label for each folded paste.
 * @typedef {object} More
 * @property {Fold[]} folds The pastes behind the labels.
 * @property {number} edits The message of the server (Prompt.id) the draft takes the place of, 0 for a new one.
 * @property {string} queued The queued message the draft takes the place of.
 * @property {string} why Why the message came back, in the server's words.
 * @property {string} key The request ID it was sent with, so sending the same text again is harmless.
 */
/** @type {More} */
const PLAIN = { folds: [], edits: 0, queued: '', why: '', key: '' }

/**
 * How a message reaches the agent. plain: as the busy handling says. redirect: the running model call starts over with it. steer: the agent reads
 * it at its next step. side: a side question. background: a task in a session of its own. rewrite: it takes the place of an earlier message, and
 * everything after that goes. requeue: it takes the place of a queued message.
 * @typedef {'plain' | 'redirect' | 'steer' | 'side' | 'background' | 'rewrite' | 'requeue'} Way
 */
/**
 * A message on its way to the server.
 * @typedef {object} Sending
 * @property {string} key Names it, and makes a repeat harmless.
 * @property {string} profile
 * @property {string} id The session, empty to start one.
 * @property {string} text What the server gets.
 * @property {string} shown What the person sees.
 * @property {Fold[]} folds
 * @property {Way} way
 * @property {number} edits
 * @property {string} queued
 * @property {string[] | null} staged The staged attachments that go along, all of them when it is null, none for an empty list.
 * @property {import('../gen/sessions.js').Media[]} media
 * @property {boolean} quiet A line another part sends. It is no part of the draft and never comes back to it.
 */
/** Where and how a new conversation starts. worktree is yes, no, or empty for what the settings say.
 * @typedef {{ directory: string, title: string, worktree: '' | 'yes' | 'no', name: string }} Start */
/** @typedef {{ scroll: (pages: number) => void, end: () => void, enter: () => void }} Log What the transcript lets the others do with it. */
/** @typedef {{ focus: () => void, insert: (text: string, options?: { apart?: boolean }) => void }} Field What the message field lets the others do with it. apart puts spaces between the text and the words
 *   around the caret where they are missing, for words that were spoken. */
/** @typedef {{ item: string, profile: string, message?: number }} To */

/** The conversation this browser showed last, for the page when it is opened for something of a conversation without saying which. */
export const lastShown = choice('chat last', { profile: '', id: '' })

/** The settings that hold for a conversation which says nothing itself. */
const BEHIND = ['agent.busy_input_mode', 'agent.provider', 'agent.model', 'agent.chat_model', 'agent.reasoning_effort', 'agent.reasoning_overrides', 'agent.service_tier', 'agent.moa.active_preset', 'approvals.mode']

/** The server's names for what a panel shows. @type {Record<string, [panel: string, about?: string]>} */
const PANELS = {
  agents: ['agents'], goals: ['goal'], queue: ['queue'], rollback: ['history', 'checkpoints'], history: ['history'], context: ['context'], usage: ['usage'], size: ['context', 'prompt'],
  processes: ['processes'], 'agent.aliases': ['settings', 'shortcuts'], 'agent.quick-commands': ['settings', 'shortcuts'], 'agent.personalities': ['settings', 'shortcuts'],
}
/** The server's names for a control. */
const CONTROLS = ['model', 'reasoning', 'personality']

/**
 * Follows one conversation for as long as the component lives.
 * @param {object} o
 * @param {Bound<string>} o.id The session, empty for a new conversation. Writing it shows another one without a step in the history.
 * @param {Bound<string>} o.profile Its profile, empty for the window's.
 * @param {() => boolean} o.shown Whether it is on screen.
 * @param {() => boolean} o.active Whether it is on screen and the one the keys and the panels are for.
 * @param {{ value: string }} o.panel The open panel, empty for none, and only for the active conversation.
 * @param {{ value: string }} o.about What the panel was opened for.
 * @param {{ value: string }} o.spot The stored message the person asked to see, empty for the newest line. It is for the active conversation.
 * @param {(panel: string, about: string) => void} o.show
 * @param {() => void} o.hide
 * @param {(to: { id: string, profile: string, message?: number }) => void} o.open Shows another conversation in this one's place, with a step in the history.
 * @param {(to: { id: string, profile: string }) => void} o.beside Shows one beside this one.
 */
export function conversation({ id, profile, shown, active, panel, about, spot, show, hide, open, beside }) {
  let t = new Transcript()
  const now = {
    entries: signal(t.entries), text: signal(''), reasoning: signal(''), state: signal(t.state), title: signal(''), busy: signal(false), live: signal(false), settled: signal(false), turn: signal(''),
    latency: signal(0), rate: signal(0), progress: signal(t.progress), activity: signal(''), queue: signal(t.queue), todos: signal(t.todos), attached: signal(t.attached), exhausted: signal(t.exhausted),
    failure: signal(t.failure), signIn: signal(t.signIn), control: signal(t.control), mixture: signal(t.mixture), risks: signal(t.risks), agents: signal(t.agents), sides: signal(t.sides),
  }
  const publish = () => batch(() => { for (const k of /** @type {(keyof typeof now)[]} */ (Object.keys(now))) /** @type {any} */ (now[k]).value = t[k] })

  /** The followed session, null for a new conversation. @type {Signal<import('../link/sessions.js').Session | null>} */
  const session = signal(/** @type {any} */ (null))
  /** The text a rewind took back, for the field to offer. */
  const taken = signal('')
  /** The session the conversation goes on in, so what shows stays until that one is there. */
  let going = ''
  const place = computed(() => ({ id: id.value, profile: profile.value || here.profile.value }), (a, b) => a.id === b.id && a.profile === b.profile)
  effect(() => {
    const at = place.value
    untrack(() => {
      if (going !== at.id || !at.id) { t = new Transcript(); taken.value = ''; publish() }
      going = ''
      const s = at.id ? follow(at.profile, at.id) : null
      session.value = s
      if (at.id) lastShown.value = at
      s?.listen({
        event(e) {
          const { session: next, renewed, taken: text } = t.apply(e)
          batch(() => { if (text) taken.value = text; if (t.settled) publish() })
          if (next) goOn(at.id, next, !!renewed)
        },
      })
    })
  })
  // A message that is sent again was not taken back, so it is not offered.
  effect(() => { const text = taken.value; if (text && now.entries.value.findLast((e) => e.message?.role === Role.USER)?.message?.text === text) taken.value = '' })
  // The server hears that the person sees it only while they do.
  effect(() => { const at = place.value.id; if (at && shown()) untrack(() => showing(at)) })

  /** The conversation goes on in another session. The draft and what was written for it go along. @param {string} from @param {string} to @param {boolean} renewed */
  function goOn(from, to, renewed) {
    if (from === to || id.value !== from) return
    batch(() => {
      if (!renewed) going = to
      if (!messageDraft(to).peek()) { messageDraft(to).value = messageDraft(from).peek(); moreDraft(to).value = moreDraft(from).peek() }
      messageDraft(from).value = ''
      moreDraft(from).value = PLAIN
      moved(from, to)
      id.value = to
    })
  }

  // What holds for the next message, read again when the server says any of it changed.
  const defaults = live(() => ConfigService.Watch({ profile: place.value.profile, keys: BEHIND }), { start: () => 0, take: (n) => n + 1, resting: true, name: 'The settings of the conversation' })
  const signs = computed(() => { const s = now.state.value; return s ? [s.provider, s.model, s.modelOnce, s.reasoningEffort, s.speed, s.busyInputMode, s.mixture, s.account].join('\n') : '' })
  const knobs = load(() => { signs.value; defaults.value; const at = place.value; return AgentService.Chat({ sessionId: at.id, profile: at.profile }) }, { topics: ['readiness'], name: 'The settings of the conversation' })

  const start = draft('new conversation', /** @type {Start} */ ({ directory: '', title: '', worktree: '', name: '' }))
  const text = { get value() { return messageDraft(id.value).value }, set value(v) { messageDraft(untrack(() => id.value)).value = v } }
  const more = { get value() { return moreDraft(id.value).value }, set value(v) { moreDraft(untrack(() => id.value)).value = v } }

  /** @type {Log} */
  let log = { scroll() {}, end() {}, enter() {} }
  /** @type {Field} */
  let field = { focus() {}, insert(added) { text.value += added } }
  /** Asks whether a message is for something else than the agent, such as a phrase that ends voice. @type {((text: string) => Promise<boolean>) | null} */
  let intercept = null

  // ---- sending ----

  /** The messages on their way, the oldest first. Reading the page again brings them back into the field. @type {Signal<Sending[]>} */
  const out = signal(/** @type {Sending[]} */ ([]))
  /** @type {Map<string, string>} Sessions that go on under another ID. */
  const replaced = new Map()
  /** @param {string} from @param {string} to */
  function moved(from, to) {
    replaced.set(from, to)
    out.update((all) => all.map((s) => (s.id === from ? { ...s, id: to } : s)))
  }
  const at = (/** @type {Sending} */ s) => ({ sessionId: s.id, profile: s.profile, text: s.text, requestId: s.key })
  const started = () => { const s = start.peek(); return { directory: s.directory, title: s.title, worktreeName: s.name, ...(s.worktree ? { worktree: s.worktree === 'yes' } : {}) } }
  /** The conversation a first message was just taken for, until its stream says how it stands. */
  const answering = signal('')
  /** Whether a reply runs. Before the stream has said so, the list of what runs on the server does. */
  const busy = () => {
    if (now.settled.value) return now.busy.value
    const at = id.value
    return !!at && (answering.value === at || !!ongoing.value?.sessions.find((s) => s.sessionId === at)?.busy)
  }
  /** What a sent message leads to: the session it is in, and what a command asks of the client. @param {Sending} s @param {string} to @param {string} its @param {import('../gen/slash.js').UiAction | null} action */
  function landed(s, to, its, action) {
    // The server answers a message for the model before the stream says that a reply runs, and a person can want to stop it by then.
    if (!s.id && to && !isCommand(s.text)) answering.value = to
    if (!s.id && to) {
      out.update((all) => all.map((x) => (x.id || x.profile !== s.profile ? x : { ...x, id: to, profile: its })))
      // Who went to another conversation or to another profile meanwhile stays there.
      if (!id.value && place.peek().profile === s.profile) arrive(to, its)
    } else if (to && s.id !== to) goOn(s.id, to, true)
    if (action && place.peek().id === to && !(action.kind === UiActionKind.OPEN_VIEW && view(action.target, action.argument))) perform(action)
    return did()
  }
  /** The session the new conversation got, until another new one is opened. */
  let begunAs = ''
  effect(() => { if (!place.value.id) begunAs = '' })
  /** The session a conversation goes on in, for work that began before a summary moved it or before its first message. @param {string} from */
  const became = (from) => (from ? replaced.get(from) ?? from : begunAs)
  /** The new conversation has its session now. What was typed meanwhile goes along. @param {string} to @param {string} its */
  function arrive(to, its) {
    batch(() => {
      messageDraft(to).value = messageDraft('').peek()
      moreDraft(to).value = moreDraft('').peek()
      messageDraft('').value = ''
      moreDraft('').value = PLAIN
      start.value = { directory: '', title: '', worktree: '', name: '' }
      begunAs = to
      if (its && its !== here.profile.peek()) profile.value = its
      id.value = to
    })
  }
  const ways = {
    plain: act('Send the message', (/** @type {Sending} */ s) => AgentService.Send({
      ...at(s), shown: s.shown === s.text ? '' : s.shown, surface: SURFACE, media: s.media, ...(s.staged ? (s.staged.length ? { staged: s.staged } : { keepStaged: true }) : {}), ...(s.id ? {} : { start: started() }),
    }), (a, s) => landed(s, a.sessionId, a.profile, a.uiAction)),
    // Unlike Send it names the session /new started, so what is written next goes there.
    command: act('Run the command', (/** @type {Sending} */ s) => AgentService.Command({ sessionId: s.id, profile: s.profile, line: s.text, surface: SURFACE, notify: true, requestId: s.key }), (a, s) => landed(s, a.renewed || s.id, s.profile, a.uiAction)),
    redirect: act('Correct the reply', (/** @type {Sending} */ s) => AgentService.Redirect(at(s)), (a) => (a.status === 'rejected' ? failed('rejected') : did())),
    steer: act('Steer the reply', (/** @type {Sending} */ s) => AgentService.Steer(at(s)), (a) => (a.queued ? did() : failed(a.reason))),
    side: act('Ask a side question', (/** @type {Sending} */ s) => AgentService.Btw(at(s)), () => did()),
    background: act('Start the background work', (/** @type {Sending} */ s) => AgentService.Background(at(s)), () => did()),
    rewrite: act('Send the message again', (/** @type {Sending} */ s) => AgentService.Edit({ ...at(s), messageId: s.edits }), (a) => {
      if (a.undoHint?.text) tell({ title: 'Files changed since then', said: a.undoHint.text, detail: 'The history panel of this conversation shows them and brings them back.' })
      return did()
    }),
    requeue: act('Change the queued message', (/** @type {Sending} */ s) => AgentService.EditQueued({ sessionId: s.id, profile: s.profile, id: s.queued, text: s.text }), () => did()),
  }
  // A message that did not go comes back into the field with its reason, so nothing tells it a second time.
  for (const way of Object.values(ways)) effect(() => { way.outcome.value })

  /** @param {Sending} s */
  async function deliver(s) {
    if (s.way === 'redirect') {
      const o = await ways.redirect.run(s)
      // The reply ended meanwhile, so the correction is a message like any other.
      if (o.said !== 'rejected') return o
      return ways.plain.run({ ...s, way: 'plain' })
    }
    if (s.way !== 'plain') return ways[s.way].run(s)
    if (!s.quiet && intercept && await intercept(s.text)) return did()
    return s.id && isCommand(s.text) && !s.media.length ? ways.command.run(s) : ways.plain.run(s)
  }
  let sending = false
  /** Sends one after the other, so several written before the session exists all go to the one the first starts. */
  async function pump() {
    if (sending) return
    sending = true
    try {
      for (let s; (s = out.peek()[0]);) {
        const o = await deliver(s)
        const { key } = s
        const last = out.peek().find((x) => x.key === key) ?? s
        drop(key)
        if (!worked(o)) back(last, o.error?.stopped ? 'It was not sent.' : words(o) || 'It was not sent.')
      }
    } finally { sending = false }
  }
  /** @param {string} key */
  const drop = (key) => out.update((all) => all.filter((s) => s.key !== key))

  /** Puts a message that did not go in front of what was written since. @param {Sending} s @param {string} why */
  function back(s, why) {
    if (s.quiet) return void tell({ tone: 'bad', title: s.text, said: why })
    batch(() => {
      const words = messageDraft(s.id), rest = moreDraft(s.id), since = words.peek()
      words.value = since.trim() ? `${s.shown}\n\n${since}` : s.shown
      rest.value = { folds: [...s.folds, ...rest.peek().folds], edits: since.trim() ? 0 : s.edits, queued: since.trim() ? '' : s.queued, why, key: since.trim() ? '' : s.key }
    })
  }

  /**
   * Puts a message on its way.
   * @param {Partial<Sending> & { text: string }} s
   */
  function send(s) {
    const from = place.peek()
    /** @type {Sending} */
    const whole = { key: crypto.randomUUID(), shown: s.text, folds: [], way: 'plain', edits: 0, queued: '', staged: null, media: [], quiet: false, profile: from.profile, id: replaced.get(from.id) ?? from.id, ...s }
    out.update((all) => [...all, whole])
    pump()
  }
  /** Sends a line of another part, such as "/retry", and leaves the draft alone. @param {string} line */
  const say = (line) => send({ text: line, quiet: true })

  /** Sends what is in the field and empties it. @param {Way} [way] @param {Partial<Sending>} [also] */
  function sendDraft(way, also = {}) {
    const shown = text.value, { folds, edits, queued, key } = more.value
    if (!shown.trim() && !also.media?.length && !also.staged?.length) return
    batch(() => {
      text.value = ''
      more.value = PLAIN
      send({ text: unfold(shown, folds), shown, folds, edits, queued, way: way ?? (edits ? 'rewrite' : queued ? 'requeue' : 'plain'), ...(key ? { key } : {}), ...also })
    })
  }

  /** @type {((id: string) => void)[]} */
  let then = []
  const begins = new Action('Start the conversation', async () => {
    const { profile: its } = place.peek(), s = started()
    // A stored conversation needs a folder, and without a chosen one it is the folder the server starts in.
    const directory = s.directory.trim() || (await request(WorkspaceService.Where({ scope: { profile: its, sessionId: '', folder: '' } }))).folder
    const a = await request(SessionService.Create({ ...s, directory, profile: its, source: SURFACE, requestId: requestId() }))
    if (!a.session) return failed('The server did not say which conversation it started.')
    made = a.session.id
    // The person went somewhere else meanwhile, so what they look at stays, and what waited for the conversation is not done.
    if (place.peek().id || place.peek().profile !== its) return note('The conversation was started. This window shows another one by now.')
    arrive(made, a.session.profile)
    return did()
  })
  /** The conversation begins started last. */
  let made = ''
  /** Runs f with the session, and starts one first when there is none, for work that needs one before the first message. @param {(id: string) => void} f */
  async function begin(f) {
    const has = place.peek().id
    if (has) return f(has)
    then.push(f)
    if (begins.pending.peek()) return
    const o = await begins.run()
    const all = then
    then = []
    if (worked(o) && place.peek().id === made) for (const g of all) g(made)
  }

  const stops = act('Stop the reply', () => AgentService.Stop({ sessionId: place.peek().id, profile: place.peek().profile, turnId: now.turn.peek() }), () => did())

  // Under a request ID a branch is made once, however often its request is sent. The server takes none for a conversation that was not begun under one,
  // such as an imported one, so those go without.
  const branches = new Action('Branch the conversation', async (/** @type {[{ before?: number, title?: string, draft?: string }]} */ [b]) => {
    const { id: from, profile: its } = place.peek()
    const branch = (/** @type {string} */ once) => request(SessionService.Branch({ id: from, profile: its, title: b.title ?? '', before: b.before ?? 0, source: SURFACE, requestId: once }))
    const a = await branch(requestId()).catch((error) => { if (refused(error).detail(Refusal)?.reason === 'runtime_coordination_required') return branch(''); throw error })
    if (!a.session) return failed('The server did not say which conversation the branch is.')
    if (b.draft) messageDraft(a.session.id).value = b.draft
    if (place.peek().id !== from) return note('The branch is in the list of conversations. This window shows another one by now.')
    open({ id: a.session.id, profile: a.session.profile })
    return did()
  })

  /** The control a command asked for: model, reasoning or personality. n counts the times. */
  const want = signal({ control: '', n: 0 })
  const resolves = act('Open the conversation', (/** @type {string} */ ref) => SessionService.Resolve({ ref, profile: place.peek().profile, tip: true }), (a) => {
    if (a.session) open({ id: a.session.id, profile: a.session.profile })
    return did()
  })
  effect(() => { resolves.outcome.value })

  /** Shows what the server calls target when it is something of this conversation. @param {string} target @param {string} [argument] */
  function view(target, argument = '') {
    const name = target.replace(/^\//, '').replace(/_/g, '-')
    if (CONTROLS.includes(name)) { want.update((w) => ({ control: name, n: w.n + 1 })); return true }
    if (name === 'resume' || name === 'search') {
      const [, search] = /(?:^|\s)(?:search|find)\s+(.+)$/i.exec(argument) ?? []
      if (name === 'search' || search || !argument || argument === 'all') show('chats', search ?? (name === 'search' ? argument : ''))
      // What is no conversation is something to look for.
      else resolves.run(argument).then((o) => { if (o.error?.code === 'not_found') show('chats', argument); else if (!worked(o)) tell({ tone: 'bad', said: words(o) }) })
      return true
    }
    const found = PANELS[name]
    if (!found) return false
    show(found[0], found[0] === 'history' && argument && name === 'history' ? `message ${argument}` : argument || found[1] || '')
    return true
  }

  const chat = {
    /** The session, empty for a new conversation. */
    get id() { return place.value.id },
    /** Its profile. */
    get profile() { return place.value.profile },
    now, session, knobs, start, taken, out, want,
    /** The text in the field, and what goes with it. */
    text, more,
    panel, about, spot, shown, active,
    get log() { return log }, set log(v) { log = v },
    get field() { return field }, set field(v) { field = v },
    get intercept() { return intercept }, set intercept(v) { intercept = v },
    /** The actions, for their buttons and how they went. */
    stops, branches, begins,
    show, hide, open, beside, send, say, sendDraft, drop, begin, became, view,
    /** Opens a view of the server, here when it is something of this conversation. @param {string} target @param {string} [argument] */
    go: (target, argument = '') => view(target, argument) || openTarget(target, argument),
    stop: () => { stops.run() },
    busy,
    /** Whether this window may write in it: undefined until the server said. */
    mine: () => writing(place.value.id, place.value.profile).can,
    /** Whether it lives as long as another window says, so it is not ended, closed, renewed or deleted here. */
    guest: () => { const { holder } = writing(place.value.id, place.value.profile); return holder === 'launcher' || holder === 'other' },
    /** What happens to a message sent while a reply runs: queue, steer or interrupt. */
    handling: () => now.state.value?.busyInputMode || knobs.value?.busy || 'queue',
    /** Puts text into the field in place of the draft, and the focus with it. For what the person asked for alone. @param {string} words @param {Partial<More>} [with_] */
    write(words, with_ = {}) { batch(() => { text.value = words; more.value = { ...PLAIN, ...with_ } }); field.focus() },
    /** Gives up the change of an earlier or a queued message. */
    giveUp() { batch(() => { text.value = ''; more.value = PLAIN }) },
    /** Folds a paste and returns its label. @param {string} pasted */
    fold(pasted) { const f = fold(pasted, more.value.folds); more.value = { ...more.value, folds: [...more.value.folds, f] }; return f.label },
    /** What Enter does with the draft now. */
    enterDoes() {
      const m = more.value, words = text.value
      if (knobs.value && !knobs.value.ready) return 'connects a model'
      if (m.queued) return 'saves the change'
      if (m.edits) return 'sends it again from there'
      if (isCommand(words)) return 'runs the command'
      if (!busy()) return 'sends'
      return { steer: 'steers the reply', interrupt: 'stops the reply and sends' }[chat.handling()] ?? 'queues it'
    },
  }
  // What was on its way when the page went is not lost: it is in the field again, under the ID it was sent with.
  const unsent = draft('unsent', /** @type {Sending[]} */ ([]))
  for (const s of unsent.peek()) back(s, 'The page was closed before the server took this message. Sending it again is safe: it is taken once.')
  unsent.value = []
  effect(() => { const all = out.value.filter((s) => !s.quiet && !s.media.length); if (all.length || unsent.peek().length) unsent.value = all })
  onCleanup(() => { going = '' })
  return chat
}

/** Whether a text is a command line, and not a message that begins with a path such as /etc/hosts. @param {string} text */
export const isCommand = (text) => /^\/[\w-]+(?=\s|$)/.test(text)

/** What a draft has beside its text. @param {string} session @returns {Signal<More>} */
export const moreDraft = (session) => draft(`message more ${session}`, PLAIN)
