// The wake word heard through this browser: the page sends what the microphone hears, the server listens for the phrase in it, and what the
// client does then is set with onWake. It lasts until the person stops it or the window closes, whatever page shows.

import { root, signal } from '../core/signal.js'
import { SpeechService } from '../gen/speech.js'
import { act, task } from '../link/act.js'
import { actIn, actingIn, here } from '../link/here.js'
import { SURFACE } from '../link/host.js'
import { did, failed } from '../link/outcome.js'
import { joined, microphone, pcm, RATE } from './sound.js'

/** @typedef {import('../gen/speech.js').Arming} Arming */
/** @typedef {import('../gen/speech.js').Woken} Woken */

/** At most this much goes in one part, and the newest is kept when the server is slower. */
const LONGEST = RATE * 2
const TAKEN = 'Another window listens for the wake word now.'

/** What listens now, null when nothing does. @type {import('../core/signal.js').Signal<Arming | null>} */
export const armed = signal(/** @type {any} */ (null))
/** What was heard last. @type {import('../core/signal.js').Signal<{ woken: Woken, at: Date } | null>} */
export const heard = signal(/** @type {any} */ (null))
/** Why the microphone of this browser did not open. */
export const trouble = signal('')

/** @type {(woken: Woken) => void | Promise<void>} */
let hear = () => {}
/** Sets what a wake word does, in place of what was set before. The listener rests until it is done, such as for as long as a spoken conversation lasts. @param {(woken: Woken) => void | Promise<void>} f */
export function onWake(f) { hear = f }

const make = () => {
  /** @type {{ close: () => void } | null} */
  let mic = null
  /** @type {Int16Array[]} */
  let parts = []
  let sending = false, resting = false
  /** The profile the listener was started in, which it stays with. */
  let home = here.at
  const feed = act('Send the sound', (/** @type {string} */ holder, /** @type {Uint8Array} */ sound) => SpeechService.FeedWake({ holder, pcm: sound, sampleRate: RATE }), (a) => (a.ok || a.reason === 'empty' ? did() : failed(TAKEN)))
  const again = act('Listen again', (/** @type {string} */ holder) => SpeechService.ResumeWake({ holder }), (a) => (a.ok ? did() : failed('The listener is gone. Start it again.')))
  const quiet = act('Stop listening', (/** @type {string} */ holder) => SpeechService.Disarm({ holder }), () => did())

  /** Sends what was heard since the last part, one part at a time. @param {string} holder */
  const pump = async (holder) => {
    if (sending || resting || !parts.length) return
    sending = true
    const all = joined(parts)
    parts = []
    const o = await actIn({ at: home, since: 0 }, () => feed.run(holder, pcm(all.length > LONGEST ? all.slice(-LONGEST) : all)))
    sending = false
    if (armed.peek()?.holder !== holder) return
    if (o.tone === 'bad') close()
    else pump(holder)
  }
  /** Closes the microphone and forgets the listener. */
  const close = () => {
    mic?.close()
    mic = null
    parts = []
    armed.value = null
    listen.stop()
  }

  /** @param {Arming} now */
  const begin = async (now) => {
    trouble.value = ''
    resting = false
    home = actingIn()
    armed.value = now
    if (now.capture !== 'client') return
    try {
      const open = await microphone((samples) => { if (!resting) { parts.push(samples); pump(now.holder) } })
      if (armed.peek()?.holder === now.holder) mic = open
      else open.close()
    } catch (error) {
      trouble.value = error instanceof Error ? error.message : String(error)
      end()
    }
  }
  /** @param {Woken} woken */
  const woke = async (woken) => {
    const now = armed.peek()
    if (!now) return
    resting = true
    parts = []
    heard.value = { woken, at: new Date() }
    await hear(woken)
    if (armed.peek() !== now) return
    if ((await actIn({ at: home, since: 0 }, () => again.run(now.holder))).tone === 'bad') close()
    else resting = false
  }

  /** Listens until it is stopped. turnOn also turns the wake word on in the settings when it is off. */
  const listen = task('Listen for the wake word', (/** @type {boolean} */ turnOn) => SpeechService.Arm({ surface: SURFACE, clientCapture: true, persist: turnOn }), {
    background: true,
    outcome: (m) => {
      if (m.started && !m.started.started) {
        const { hint, readiness } = m.started, fix = readiness?.fix ?? ''
        return failed(hint || readiness?.cause || 'The server cannot listen for the wake word.', { next: hint.includes(fix) ? '' : fix })
      }
      if (m.started) begin(m.started)
      if (m.detected) woke(m.detected)
      if (!m.stopped) return null
      const { reason } = m.stopped
      mic?.close()
      mic = null
      armed.value = null
      return reason === 'stopped' ? did() : failed(reason === 'replaced' ? TAKEN : 'The microphone stopped and did not come back.')
    },
  })
  /** Stops listening. */
  const end = async () => { const now = armed.peek(); if (now) await actIn({ at: home, since: 0 }, () => quiet.run(now.holder)); close() }
  /** Lets the microphone go for a while and keeps the listener, or takes it up again. @param {boolean} on */
  const pause = (on) => {
    resting = on
    parts = []
    const holder = armed.peek()?.holder ?? ''
    return on ? SpeechService.PauseWake({ holder }) : SpeechService.ResumeWake({ holder })
  }
  return { listen, end, pause }
}

/** @type {ReturnType<typeof make> | null} */
let one = null
/** The one listener of this window. */
export const wake = () => (one ??= root(make))
