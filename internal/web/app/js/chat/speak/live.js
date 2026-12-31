// The live voice: one model that hears and speaks at once over WebRTC, straight between this browser and its service, and hands everything that is
// work to the agent. The server opens it (SpeechService.Converse), so the browser never sees a key. What the service and the browser tell each other
// goes over the data channel "oai-events", by the events of the service's guide for client delegation:
//
//   from the service  session.started, session.input_transcript.delta, session.output_transcript.delta, session.delegation.created, error, session.closed
//   from here         session.thinking.append (known without being said), session.commentary.append (said in the voice's own words), session.close
//
// A delegation says that there is work and not what it is, so the words said last go to the agent, with what was said around them.

import { batch, effect, root, signal, untrack } from '../../core/signal.js'
import { Role } from '../../gen/sessions.js'
import { AgentService } from '../../gen/plugins_agent.js'
import { SpeechService } from '../../gen/speech.js'
import { act } from '../../link/act.js'
import { stayed } from '../../link/here.js'
import { did, failed, words, worked } from '../../link/outcome.js'
import { noMicrophone } from '../../voice/sound.js'
import { spoken } from './words.js'

/** The surface of what a live voice hands to the agent. */
const LIVE = 'voice-live'
/** The most the service takes in one part, well under its limit of 500 tokens. */
const PART = 1500
/** The most of the talk around a request that the agent gets. */
const AROUND = 6000

/** How it stands. */
export const lively = {
  on: signal(false), started: signal(false),
  /** What each side said last. */
  person: signal(''), voice: signal(''),
  /** What the agent works on for it. */
  work: signal(''), muted: signal(false),
  /** Why it ended, empty when the person ended it. */
  failed: signal(''), service: signal(''),
}

/** @type {{ close: () => void, mute: (on: boolean) => void } | null} */
let run = null
export const endLive = () => { run?.close() }
/** @param {boolean} on */
export const mute = (on) => { run?.mute(on) }

/** @param {import('../chat.js').Chat} chat */
export async function beginLive(chat) {
  run?.close()
  run = root(() => session(chat))
}

/** @param {import('../chat.js').Chat} chat */
function session(chat) {
  const peer = new RTCPeerConnection()
  const events = peer.createDataChannel('oai-events')
  const speaker = new Audio()
  speaker.autoplay = true
  /** @type {MediaStream | null} */
  let mic = null
  let over = false
  /** The conversation it was begun in. All that is said there goes there, and it ends when the page shows another one. */
  let home = chat.id
  const { profile } = chat
  /** The talk so far, one entry for each time somebody spoke. @type {{ who: 'user' | 'assistant', text: string }[]} */
  let said = []
  /** @type {any} */
  let closing = 0
  batch(() => { lively.on.value = true; lively.started.value = false; lively.person.value = lively.voice.value = lively.work.value = lively.failed.value = ''; lively.muted.value = false })

  const open = act('Start the live voice', (/** @type {string} */ sdp) => SpeechService.Converse({ profile, sdp, history: past() }), (a) => { answer = a.sdp; lively.service.value = a.model || a.service; return a.sdp ? did() : failed('The live voice service gave no answer.') })
  let answer = ''
  effect(() => { open.outcome.value })
  const ask = act('Hand it to the agent', (/** @type {string} */ text, /** @type {string} */ around) => AgentService.Send({ sessionId: chat.became(home), profile, text, surface: LIVE, voice: true, voiceContext: around, ...(chat.became(home) ? {} : { start: { directory: chat.start.peek().directory } }) }), (a) => {
    if (!chat.became(home) && a.sessionId) { home = a.sessionId; if (!chat.id && stayed()) chat.open({ id: a.sessionId, profile: a.profile }) }
    return did()
  })
  effect(() => { ask.outcome.value })
  effect(() => { if (chat.id !== chat.became(home) || chat.profile !== profile) queueMicrotask(endLive) })

  /** What was written in the conversation before, so the voice knows what it is about. */
  function past() {
    return untrack(() => chat.now.entries.value).filter((e) => e.message && (e.message.role === Role.USER || (e.message.role === Role.ASSISTANT && e.message.text))).slice(-12)
      .map((e) => ({ role: e.message?.role === Role.USER ? 'user' : 'assistant', text: spoken(e.message?.text ?? '').slice(0, 1000) })).filter((s) => s.text)
  }
  /** @param {any} event */
  const tell = (event) => { if (events.readyState === 'open') events.send(JSON.stringify({ event_id: crypto.randomUUID(), ...event })) }
  /** @param {'user' | 'assistant'} who @param {string} delta */
  function hears(who, delta) {
    const last = said.at(-1)
    if (last?.who === who) last.text += delta
    else { said.push({ who, text: delta }); said = said.slice(-40) }
    const now = said.at(-1)?.text.trim() ?? ''
    if (who === 'user') lively.person.value = now
    else lively.voice.value = now
  }

  /** The service hands work over. @param {string} id */
  async function delegated(id) {
    const last = said.findLastIndex((s) => s.who === 'user')
    const text = said[last]?.text.trim()
    if (!text) return tell({ type: 'session.commentary.append', delegation_id: id, content: 'What was said did not arrive. Ask for it again.' })
    let around = said.slice(0, last).map((s) => `${s.who === 'user' ? 'User' : 'Voice'}: ${s.text.trim()}`).join('\n')
    if (around.length > AROUND) around = around.slice(-AROUND)
    lively.work.value = text
    const from = chat.now.entries.peek().length
    const o = await ask.run(text, around)
    if (over) return
    if (!worked(o)) { lively.work.value = ''; return tell({ type: 'session.commentary.append', delegation_id: id, content: `It did not work: ${words(o)}`.slice(0, PART) }) }
    follow(id, from)
  }
  /** Tells the voice what the agent does, and says its answer once the reply ended. @param {string} id @param {number} from */
  function follow(id, from) {
    root((dispose) => {
      let busy = false, told = ''
      effect(() => {
        const running = chat.now.busy.value, activity = chat.now.activity.value, failure = chat.now.failure.value
        const waits = chat.session.value?.approvals.value.length || chat.session.value?.questions.value
        untrack(() => {
          if (over) return dispose()
          if (running) busy = true
          const news = waits ? 'The agent waits for the person to answer a request on the screen.' : activity
          if (news && news !== told) { told = news; tell({ type: waits ? 'session.commentary.append' : 'session.thinking.append', delegation_id: id, content: news.slice(0, PART) }) }
          if (running || !busy) return
          const reply = chat.now.entries.peek().slice(from).findLast((e) => e.message?.role === Role.ASSISTANT && e.message.text)
          const text = failure ? `It did not work: ${failure.message}` : spoken(reply?.message?.text ?? '') || 'It is done, and there is nothing to say about it.'
          for (let at = 0; at < text.length; at += PART) tell({ type: 'session.commentary.append', delegation_id: id, content: text.slice(at, at + PART) })
          lively.work.value = ''
          dispose()
        })
      })
    })
  }

  events.onmessage = (e) => {
    /** @type {any} */
    let m
    try { m = JSON.parse(e.data) } catch { return }
    switch (m.type) {
      case 'session.started': lively.started.value = true; break
      case 'session.input_transcript.delta': hears('user', m.delta ?? ''); break
      case 'session.output_transcript.delta': hears('assistant', m.delta ?? ''); break
      case 'session.delegation.created': if (m.delegation?.target !== 'responses') delegated(m.delegation?.id ?? ''); break
      case 'error': lively.failed.value = m.error?.message ?? m.message ?? ''; break
      case 'session.closed': finish(m.reason === 'close_requested' ? '' : closed(m.reason)); break
    }
  }
  /** @param {string} reason */
  const closed = (reason) => /** @type {Record<string, string>} */ ({ expired: 'The live voice reached the longest time its service gives one.', content: 'The live voice service ended it because of what was said.', remote_hangup: 'The live voice service hung up.' })[reason] ?? 'The connection to the live voice service was lost.'
  peer.ontrack = (e) => { speaker.srcObject = e.streams[0] ?? new MediaStream([e.track]); speaker.play().catch(() => {}) }
  peer.onconnectionstatechange = () => { if (peer.connectionState === 'failed') finish(closed('')) }

  /** @param {string} why */
  function finish(why) {
    if (over) return
    over = true
    clearTimeout(closing)
    for (const track of mic?.getTracks() ?? []) track.stop()
    speaker.srcObject = null
    peer.close()
    batch(() => { lively.on.value = false; lively.started.value = false; lively.work.value = ''; lively.failed.value = why })
    if (run === self) run = null
  }
  const gathered = () => new Promise((/** @type {(v?: any) => void} */ done) => {
    if (peer.iceGatheringState === 'complete') return done()
    const look = () => { if (peer.iceGatheringState === 'complete') done() }
    peer.addEventListener('icegatheringstatechange', look)
    // A network without an answer gives no word that it is over. What was found by then is enough or nothing is.
    setTimeout(done, 5000)
  })
  async function connect() {
    if (noMicrophone()) return finish(noMicrophone())
    try { mic = await navigator.mediaDevices.getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } }) } catch { return finish('This browser does not let the web client use the microphone. Allow it in the settings of the site, then try again.') }
    if (over) { for (const track of mic.getTracks()) track.stop(); return }
    for (const track of mic.getTracks()) peer.addTrack(track, mic)
    await peer.setLocalDescription(await peer.createOffer())
    await gathered()
    const o = await open.run(peer.localDescription?.sdp ?? '')
    if (over) return
    if (!worked(o)) return finish(words(o))
    await peer.setRemoteDescription({ type: 'answer', sdp: answer })
  }
  const self = {
    /** @param {boolean} on */
    mute(on) { for (const track of mic?.getTracks() ?? []) track.enabled = !on; lively.muted.value = on },
    close() {
      if (over || closing) return
      // The service says how it ended before the connection goes.
      if (events.readyState === 'open') { tell({ type: 'session.close' }); closing = setTimeout(() => finish(''), 3000) } else finish('')
    },
  }
  connect().catch((error) => finish(error instanceof Error ? error.message : String(error)))
  return self
}
