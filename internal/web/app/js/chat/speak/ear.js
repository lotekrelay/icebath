// The microphone while something needs it. It opens and closes as that changes, so the browser's own sign that it is open never says more than
// what is true, and only one part of the client has it at a time.

import { signal } from '../../core/signal.js'
import { microphone } from '../../voice/sound.js'

/** How long it stays open after nothing needs it, for a stage that comes back at once. */
const LINGER = 300

/** Whether the microphone of this browser is open for the conversation. */
export const listening = signal(false)
/** How loud it is, from 0 to 1. */
export const loudness = signal(0)

/** @param {(samples: Int16Array) => void} heard @param {(why: string) => void} failed */
export function ear(heard, failed) {
  /** @type {{ close: () => void } | null} */
  let mic = null
  let wanted = false, opening = false
  /** @type {any} */
  let timer = 0
  const close = () => { mic?.close(); mic = null; listening.value = false; loudness.value = 0 }
  async function open() {
    if (mic || opening) return
    opening = true
    try {
      const got = await microphone((samples) => {
        if (!mic) return
        let sum = 0
        for (let i = 0; i < samples.length; i += 4) sum += samples[i] * samples[i]
        // What a voice does in a room lies in the lower part of the scale, so that part gets most of the room.
        loudness.value = Math.min(1, Math.sqrt(Math.sqrt(sum / (samples.length / 4)) / 9000))
        if (wanted) heard(samples)
      })
      if (wanted) { mic = got; listening.value = true } else got.close()
    } catch (error) { failed(error instanceof Error ? error.message : String(error)) } finally { opening = false }
  }
  return {
    /** @param {boolean} on */
    need(on) {
      clearTimeout(timer)
      wanted = on
      if (on) open()
      else timer = setTimeout(close, LINGER)
    },
    close() { clearTimeout(timer); wanted = false; close() },
  }
}
