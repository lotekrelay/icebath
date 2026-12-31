// The microphone and the speaker of this browser. The browser asks the person before it opens the microphone, and shows that it is open.

/** The sample rate the server reads. */
export const RATE = 16_000

/** Why this browser gives no microphone, empty when it may. */
export const noMicrophone = () => (navigator.mediaDevices ? '' : 'A browser opens the microphone only over an encrypted connection or on the server\'s own computer. Open the web client over HTTPS to speak here.')

/**
 * Opens the microphone and calls heard with 16-bit mono samples at 16 kHz, about twenty times a second, until close is called.
 * @param {(samples: Int16Array) => void} heard
 * @returns {Promise<{ close: () => void }>}
 */
export async function microphone(heard) {
  if (noMicrophone()) throw new Error(noMicrophone())
  /** @type {MediaStream} */
  let stream
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true, autoGainControl: true } })
  } catch (error) {
    const name = error instanceof DOMException ? error.name : ''
    throw new Error(name === 'NotAllowedError' ? 'This browser does not let the web client use the microphone. Allow it in the settings of the site, then try again.' : name === 'NotFoundError' ? 'This computer has no microphone the browser can use.' : `The microphone did not open: ${error instanceof Error ? error.message : error}`)
  }
  const context = new AudioContext({ sampleRate: RATE })
  const close = () => { for (const track of stream.getTracks()) track.stop(); context.close().catch(() => {}) }
  try {
    await context.audioWorklet.addModule(new URL('./capture.js', import.meta.url))
    const node = new AudioWorkletNode(context, 'capture', { numberOfOutputs: 0 })
    node.port.onmessage = (e) => heard(new Int16Array(e.data))
    context.createMediaStreamSource(stream).connect(node)
    await context.resume()
  } catch (error) { close(); throw error }
  return { close }
}

/** Several parts of a recording as one. @param {Int16Array[]} parts */
export function joined(parts) {
  const all = new Int16Array(parts.reduce((n, p) => n + p.length, 0))
  parts.reduce((at, p) => { all.set(p, at); return at + p.length }, 0)
  return all
}

/** The bytes of samples as the server reads them, the low byte first. @param {Int16Array} samples */
export const pcm = (samples) => new Uint8Array(samples.buffer, samples.byteOffset, samples.byteLength)

/** A recording as a WAV file. @param {Int16Array} samples @param {number} [rate] */
export function wav(samples, rate = RATE) {
  const out = new Uint8Array(44 + samples.byteLength), view = new DataView(out.buffer)
  const text = (/** @type {number} */ at, /** @type {string} */ s) => { for (let i = 0; i < s.length; i++) out[at + i] = s.charCodeAt(i) }
  text(0, 'RIFF'); view.setUint32(4, 36 + samples.byteLength, true); text(8, 'WAVEfmt ')
  view.setUint32(16, 16, true); view.setUint16(20, 1, true); view.setUint16(22, 1, true); view.setUint32(24, rate, true)
  view.setUint32(28, rate * 2, true); view.setUint16(32, 2, true); view.setUint16(34, 16, true); text(36, 'data'); view.setUint32(40, samples.byteLength, true)
  out.set(pcm(samples), 44)
  return out
}

/** Plays a clip. ended tells whether it sounded to its end. @param {Uint8Array} data @param {string} format pcm, or the extension of a file. @param {number} rate */
export function play(data, format, rate) {
  const bytes = format === 'pcm' ? wav(new Int16Array(data.slice().buffer, 0, data.length >> 1), rate) : data
  const url = URL.createObjectURL(new Blob([/** @type {BlobPart} */ (bytes)], { type: format === 'pcm' ? 'audio/wav' : `audio/${format === 'mp3' ? 'mpeg' : format}` }))
  const audio = new Audio(url)
  /** @type {(whole: boolean) => void} */
  let done
  /** @type {Promise<boolean>} */
  const ended = new Promise((resolve) => { done = (whole) => { URL.revokeObjectURL(url); resolve(whole) } })
  audio.onended = () => done(true)
  audio.onerror = () => done(false)
  audio.play().catch(() => done(false))
  return { ended, stop: () => { audio.pause(); done(false) } }
}
