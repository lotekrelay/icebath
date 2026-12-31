// Runs beside the page in the browser's audio thread, not as a module of the client: it turns what the microphone hears into 16-bit samples
// and hands them over every twentieth of a second.
const { AudioWorkletProcessor, registerProcessor, sampleRate } = /** @type {any} */ (globalThis)

class Capture extends AudioWorkletProcessor {
  constructor() {
    super()
    this.part = new Int16Array(Math.round(sampleRate / 20))
    this.at = 0
  }

  /** @param {Float32Array[][]} inputs */
  process(inputs) {
    const heard = inputs[0]?.[0]
    if (!heard) return true
    for (const v of heard) {
      this.part[this.at++] = Math.max(-1, Math.min(1, v)) * 32767
      if (this.at < this.part.length) continue
      const { port } = /** @type {any} */ (this)
      port.postMessage(this.part.buffer, [this.part.buffer])
      this.part = new Int16Array(Math.round(sampleRate / 20))
      this.at = 0
    }
    return true
  }
}
registerProcessor('capture', Capture)
