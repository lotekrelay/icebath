// A spoken conversation with the agent (VoiceService.Duplex). The server does the work: it finds where speech begins and ends, writes it down, sends
// it, reads the reply aloud and hears the person talk over it. This side hears with the microphone when the stage needs it, plays, tells what
// sounded, and shows the stage the server says. There is one for the window, and it lasts whatever page shows.

import { batch, effect, root, signal, untrack } from '../../core/signal.js'
import { SessionService } from '../../gen/sessions.js'
import { ControlKind, Encoding, EndReason, Trigger, VoiceService, VoiceStage } from '../../gen/speech.js'
import { act, pipe } from '../../link/act.js'
import { here } from '../../link/here.js'
import { SURFACE } from '../../link/host.js'
import { did, worked } from '../../link/outcome.js'
import { RATE, pcm } from '../../voice/sound.js'
import { ear } from './ear.js'
import { player } from './player.js'

/** @typedef {import('../../gen/speech.js').VoiceReady} Ready */
/** @typedef {import('../../gen/speech.js').DuplexEvent} DuplexEvent */
/** @typedef {{ trigger: string, profile: string, session: string, continuous?: boolean, speak?: boolean, scope?: string, fresh?: boolean, begin?: boolean }} Way begin opens with
 *   what the person says next, without a press or a phrase. */

/** How long the server keeps a conversation whose stream closed. */
const KEEPS = 30_000
const FIRST_WAIT = 250, LONGEST_WAIT = 5000
/** How long the end waits for the server's word. */
const LAST = 2000

/** How it stands. All of it is live. */
export const talk = {
  /** Whether one runs, from the moment the person asked for it. */
  on: signal(false),
  stage: signal(/** @type {string} */ (VoiceStage.UNSPECIFIED)),
  ready: signal(/** @type {Ready | null} */ (null)),
  trigger: signal(''),
  profile: signal(''),
  /** The conversation it talks in, empty until the first words start one. */
  session: signal(''),
  /** The words being said, as far as the recognizer writes them. */
  partial: signal(''),
  /** What became of the words said last. */
  heard: signal(/** @type {import('../../gen/speech.js').Transcribed | null} */ (null)),
  /** The sentence that is read. */
  sentence: signal(''),
  notice: signal(''),
  /** The stream broke, and the conversation is being taken back. */
  broken: signal(false),
  /** How the last one ended, null while one runs and once the person knows. */
  ended: signal(/** @type {{ reason: string, text: string, plain: boolean, install: import('../../gen/speech.js').Install | null } | null} */ (null)),
}

/** What hears that the words started a conversation, or that a wake phrase moved to another one. @type {Set<(session: string, profile: string) => void>} */
const moves = new Set()
/** @param {(session: string, profile: string) => void} f @returns {() => void} */
export function onSession(f) { moves.add(f); return () => { moves.delete(f) } }

/** @type {{ stop: () => Promise<void>, control: (kind: string) => void, press: () => void, hush: () => void } | null} */
let run = null

/** Starts one, in place of one that runs. @param {Way} way */
export async function begin(way) {
  await end()
  run = root(() => conversation(way))
}
/** Ends it and waits for the server's word. */
export async function end() { const now = run; run = null; await now?.stop() }
/** The person talks now, over a reply too. */
export const press = () => { run?.press() }
/** What was said is over. */
export const release = () => { run?.control(ControlKind.END) }
/** Drops what is being said. */
export const cancel = () => { run?.control(ControlKind.CANCEL) }
/** Stops the voice without counting as talking over it. */
export const hush = () => { run?.hush() }
export const pause = () => { run?.control(ControlKind.PAUSE) }
export const resume = () => { run?.control(ControlKind.RESUME) }
/** Tells the server that the speaker plays something the conversation did not send. @param {boolean} on */
export const playing = (on) => { run?.control(on ? 'on' : 'off') }

/** Whether a line the person typed is a phrase that ends the conversation. The server ends it then. @param {string} text */
export async function stops(text) {
  const id = talk.ready.peek()?.conversation
  if (!run || !id) return false
  let stop = false
  const ask = act('Look for a stop phrase', () => VoiceService.StopPhrase({ conversation: id, text }), (a) => { stop = a.stopped || a.stop; return did() })
  root(() => effect(() => { ask.outcome.value }))
  return worked(await ask.run()) && stop
}

/** Why it ended, in a sentence, and whether that is all there is to it. @param {string} reason @param {string} said @param {string} error @param {import('../../gen/speech.js').Install | null} install */
export function ending(reason, said, error, install) {
  switch (reason) {
    case EndReason.STOPPED: if (!error) return { text: 'It was stopped from another window or by the server.', plain: true }; break
    case EndReason.STOP_PHRASE: return { text: `It heard the stop phrase “${said}”.`, plain: true }
    case EndReason.SILENT: return { text: 'Nothing was said for a while.', plain: true }
    case EndReason.REPLACED: return { text: 'Another window took the conversation over.', plain: true }
    case EndReason.REFUSED: return { text: `Voice ended, because it needs ${install?.program || 'a program'}, which was not installed. ${install?.about ?? ''}`.trim(), plain: false }
  }
  return { text: error || 'Voice ended, and the server did not say why.', plain: false }
}

/** @param {Way} way */
function conversation(way) {
  /** @type {{ send: (part: any) => void, close: () => void } | null} */
  let line = null
  let over = false, stopping = false
  /** The conversation the server knows, to take it back after a break. */
  let known = ''
  /** From a press or a wake phrase on it listens, until the server says the next stage. */
  let open = !!way.begin
  /** What the person asked for while the stream was down. @type {any[]} */
  let owed = way.begin ? [{ control: { kind: ControlKind.BEGIN } }] : []
  /** @type {import('../../gen/speech.js').Install | null} */
  let install = null
  let broke = 0, wait = FIRST_WAIT
  /** @type {any} */
  let timer = 0
  /** @type {() => void} */
  let gone = () => {}
  /** @type {Map<number, string>} */
  const sentences = new Map()

  batch(() => {
    talk.on.value = true
    talk.stage.value = VoiceStage.UNSPECIFIED
    talk.ready.value = null
    talk.trigger.value = way.trigger
    talk.profile.value = way.profile
    talk.session.value = way.session
    talk.partial.value = talk.sentence.value = talk.notice.value = ''
    talk.heard.value = null
    talk.broken.value = false
    talk.ended.value = null
  })

  const speaker = player((sentence, ms, done) => {
    if (sentences.has(sentence)) talk.sentence.value = sentences.get(sentence) ?? ''
    line?.send({ played: { sentence, ms, done } })
    if (done) sentences.delete(sentence)
  })
  const mic = ear((samples) => { line?.send({ audio: pcm(samples) }) }, (why) => finish(EndReason.FAILED, '', why))

  /** Whether the server wants to hear now. */
  function needed() {
    const ready = talk.ready.value
    if (over || talk.broken.value || !ready) return false
    if (open) return true
    switch (talk.stage.value) {
      case VoiceStage.LISTENING: case VoiceStage.HEARING: return true
      case VoiceStage.THINKING: case VoiceStage.SPEAKING: return ready.barging?.enabled === true
      case VoiceStage.WAITING_WAKE: return ready.trigger === Trigger.WAKE_SERVER && ready.wakeCapture === 'client'
    }
    return false
  }
  const opened = signal(0)
  const look = () => opened.update((n) => n + 1)
  effect(() => { opened.value; const on = needed(); untrack(() => mic.need(on)) })

  const quiet = () => { speaker.stop(); sentences.clear(); talk.sentence.value = '' }

  /** @param {any} part */
  const send = (part) => { if (line && !talk.broken.peek()) line.send(part); else owed.push(part) }

  function connect() {
    if (over) return
    // Without the server there is nothing to open. The window finds it again by itself.
    if (here.phase.peek() !== 'on') { timer = setTimeout(connect, FIRST_WAIT); return }
    const back = known && broke && Date.now() - broke < KEEPS ? known : ''
    const mine = pipe(VoiceService.Duplex({}), { message: (m) => { if (line === mine) event(m) }, end: (error) => { if (line === mine) ended(error, back) } })
    line = mine
    mine.send({ start: {
      profile: way.profile, sessionId: talk.session.peek(), surface: SURFACE, trigger: /** @type {any} */ (way.trigger), reportsPlayback: true, input: { encoding: Encoding.PCM_S16LE, sampleRate: RATE, channels: 1 },
      output: [{ encoding: Encoding.PCM_S16LE }], resume: back, speakScope: way.scope ?? '',
      ...(way.continuous === undefined ? {} : { continuous: way.continuous }), ...(way.speak === undefined ? {} : { speak: way.speak }), ...(way.fresh === undefined ? {} : { fresh: way.fresh }),
    } })
  }

  /** @param {DuplexEvent} e */
  function event(e) {
    if (e.ready) {
      const { ready } = e
      known = ready.conversation
      batch(() => { talk.ready.value = ready; talk.broken.value = false; if (ready.sessionId) talk.session.value = ready.sessionId; if (ready.profile) talk.profile.value = ready.profile })
      broke = 0
      wait = FIRST_WAIT
      const parts = owed
      owed = []
      for (const part of parts) line?.send(part)
    }
    else if (e.state) {
      const { stage } = e.state
      open = false
      batch(() => {
        talk.stage.value = stage
        if (stage === VoiceStage.LISTENING || stage === VoiceStage.HEARING) { if (stage === VoiceStage.LISTENING) talk.partial.value = '' ; talk.heard.value = null }
        if (stage !== VoiceStage.SPEAKING) talk.sentence.value = ''
      })
      look()
    }
    else if (e.partial !== null) talk.partial.value = e.partial
    else if (e.transcribed) { const said = e.transcribed; batch(() => { talk.heard.value = said; talk.partial.value = '' }) }
    else if (e.submitted) {
      const { sessionId, newSession } = e.submitted
      const other = newSession || sessionId !== talk.session.peek()
      talk.session.value = sessionId
      if (other) for (const f of moves) f(sessionId, talk.profile.peek())
    }
    else if (e.sentence) { sentences.set(e.sentence.index, e.sentence.text); speaker.sentence(e.sentence.index) }
    else if (e.audio) {
      const { format, sentence, data, last } = e.audio
      if (format) speaker.format(format.sampleRate, format.channels)
      speaker.samples(sentence, data, last)
    }
    else if (e.cut) quiet()
    else if (e.woke) { open = true; if (e.woke.profile) talk.profile.value = e.woke.profile; look() }
    else if (e.install) install = e.install
    else if (e.notice !== null) talk.notice.value = e.notice
    else if (e.ended) finish(e.ended.reason, e.ended.said, e.ended.error)
  }

  /** The stream closed without the server's last word. @param {import('../../link/refusal.js').Refusal | null} error @param {string} back What it wanted to take back. */
  async function ended(error, back) {
    line = null
    if (over) return
    quiet()
    if (stopping) return finish(EndReason.STOPPED, '', '')
    // The server forgot the conversation, so the next stream starts one that goes on in the same session.
    if (back && error?.code === 'failed_precondition') { known = ''; talk.ready.value = null; if (!(await there())) talk.session.value = ''; return connect() }
    // It was refused before it began, which another try does not change.
    if (error && !error.lost && !talk.ready.peek()) return finish(EndReason.UNAVAILABLE, '', error.message)
    broke ||= Date.now()
    open = false
    talk.broken.value = true
    if (Date.now() - broke > KEEPS) known = ''
    timer = setTimeout(connect, wait)
    wait = Math.min(wait * 2, LONGEST_WAIT)
  }
  /** Whether the session is on the server this window reaches now. */
  async function there() {
    const id = talk.session.peek()
    if (!id) return false
    let found = false
    const look = act('Find the conversation', () => SessionService.Get({ id, profile: way.profile }), (a) => { found = !!a.session; return did() })
    root(() => effect(() => { look.outcome.value }))
    await look.run()
    return found
  }

  /** @param {string} reason @param {string} said @param {string} error */
  function finish(reason, said, error) {
    if (over) return
    over = true
    clearTimeout(timer)
    quiet()
    speaker.close()
    mic.close()
    const asked = stopping, last = line
    line = null
    // A conversation that ends here for a reason of this side would wait for its window otherwise.
    if (reason === EndReason.FAILED && last && !talk.broken.peek()) { last.send({ control: { kind: ControlKind.STOP } }); setTimeout(() => last.close(), LAST) }
    else last?.close()
    batch(() => {
      talk.on.value = false
      talk.stage.value = VoiceStage.UNSPECIFIED
      talk.partial.value = ''
      talk.broken.value = false
      // What the person ended needs no word.
      talk.ended.value = asked && !error ? null : { reason, install, ...ending(reason, said, error, install) }
    })
    if (run === self) run = null
    gone()
  }

  const self = {
    /** @param {string} kind */
    control(kind) {
      if (kind === 'on' || kind === 'off') return send({ control: { kind: ControlKind.PLAYING, on: kind === 'on' } })
      if (kind === ControlKind.PAUSE) quiet()
      send({ control: { kind } })
    },
    press() { quiet(); open = true; send({ control: { kind: ControlKind.BEGIN } }); look() },
    hush() { quiet(); send({ control: { kind: ControlKind.HUSH } }) },
    stop() {
      if (over) return Promise.resolve()
      stopping = true
      const done = new Promise((/** @type {(v?: any) => void} */ resolve) => { gone = resolve })
      quiet()
      if (!line || talk.broken.peek()) finish(EndReason.STOPPED, '', '')
      else { line.send({ control: { kind: ControlKind.STOP } }); setTimeout(() => finish(EndReason.STOPPED, '', ''), LAST) }
      return done
    },
  }
  connect()
  return self
}
